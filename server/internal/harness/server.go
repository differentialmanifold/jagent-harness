package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

type Server struct {
	bodyLimit  int64
	cors       map[string]bool
	compaction contextPolicy
	mcp        map[string]cachedMCP
	runnerMux  *http.ServeMux
	db         *sql.DB
	model      model.Client
	mux        *http.ServeMux
	ctx        context.Context
	mu         sync.Mutex
	waiting    map[string]chan struct{}
	lookups    map[string]*lookup
	running    map[string]context.CancelFunc
	wg         sync.WaitGroup
	Source     Source
}
type Source struct {
	Archive                   []byte
	Version, Revision, Digest string
}

func New(ctx context.Context, db *sql.DB, provider model.Client, source Source) (*Server, error) {
	policy, err := contextSettings()
	if err != nil {
		return nil, err
	}
	limit, err := bodyLimit(os.Getenv("JAGENT_MAX_CHAT_REQUEST_BODY_SIZE"))
	if err != nil {
		return nil, err
	}
	origins := map[string]bool{}
	for name, fallback := range map[string]string{"JAGENT_CORS_ORIGIN": "http://localhost:5175", "JAGENT_CORS_ORIGIN_127": "http://127.0.0.1:5175"} {
		origin := os.Getenv(name)
		if origin == "" {
			origin = fallback
		}
		origins[origin] = true
	}
	s := &Server{bodyLimit: limit, cors: origins, compaction: policy, ctx: ctx, db: db, model: provider, Source: source, mux: http.NewServeMux(), runnerMux: http.NewServeMux(), waiting: map[string]chan struct{}{}, lookups: map[string]*lookup{}, running: map[string]context.CancelFunc{}}
	// Direct requests lost their worker. Claimed Runner jobs retain their owner and journal.
	if err := s.interruptAbandoned(ctx); err != nil {
		return nil, err
	}
	s.mcp = make(map[string]cachedMCP)
	s.toolRoutes()
	s.mcpRoutes()
	s.modelRoutes()
	s.knowledgeRoutes()
	s.agentKnowledgeRoutes()
	s.personalRoutes()
	s.accessRoutes()
	s.runnerRoutes()
	s.projectRoutes()
	s.runRoutes()
	s.route("GET /health", public, func(c *request) (any, error) {
		return obj{"status": "ok", "model": provider.Config.Model, "provider": "openai-compatible", "store": "sql"}, nil
	})
	s.route("GET /source/manifest", business, func(c *request) (any, error) {
		return obj{"version": source.Version, "revision": source.Revision, "sha256": source.Digest}, nil
	})
	s.route("GET /source/archive", business, func(c *request) (any, error) {
		c.w.Header().Set("Content-Type", "application/zip")
		_, err := c.w.Write(source.Archive)
		return served, err
	})
	if err := s.startFeishu(); err != nil {
		return nil, err
	}
	if err := s.startPersonal(); err != nil {
		return nil, err
	}
	if err = s.restartContextWaits(ctx); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *Server) Wait() { s.wg.Wait() }
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); s.cors[origin] {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Add("Vary", "Origin")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", r.Header.Get("Access-Control-Request-Headers"))
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	if _, pattern := s.mux.Handler(r); pattern == "" {
		s.runnerMux.ServeHTTP(w, r)
		return
	}
	s.mux.ServeHTTP(w, r)
}

type obj = map[string]any
type access int

const (
	public access = iota
	business
	account
	browserOnly
	bearerOnly
)

type request struct {
	*http.Request
	w              http.ResponseWriter
	user           store.User
	cookie, bearer string
}

func (c *request) id() string { return c.user.ID }
func (c *request) body(v any) error {
	decoder := json.NewDecoder(c.Body)
	if err := decoder.Decode(v); err != nil {
		return badBody(err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return badBody(err)
	}
	return nil
}
func badBody(err error) error {
	var max *http.MaxBytesError
	if errors.As(err, &max) {
		return fail(413, "REQUEST_TOO_LARGE", "Request body exceeds limit")
	}
	return invalid("Expected one JSON request body")
}

type problem struct {
	Status  int    `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (p *problem) Error() string                  { return p.Message }
func fail(status int, code, message string) error { return &problem{status, code, message} }
func invalid(msg string) error                    { return fail(400, "INVALID_REQUEST", msg) }
func denied() error                               { return fail(401, "UNAUTHORIZED", "A valid credential is required") }
func problemFor(err error) *problem {
	var p *problem
	if errors.As(err, &p) {
		return p
	}
	if errors.Is(err, sql.ErrNoRows) {
		return &problem{404, "NOT_FOUND", "Resource not found"}
	}
	log.Printf("request failed: %v", err)
	return &problem{500, "INTERNAL_ERROR", "Internal server error"}
}

var served = new(struct{})

func (s *Server) route(pattern string, mode access, fn func(*request) (any, error)) {
	method, path, _ := strings.Cut(pattern, " ")
	mux := s.mux
	if strings.HasPrefix(path, "/runners/{id}") {
		mux = s.runnerMux
	}
	mux.HandleFunc(method+" /api/v1"+path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if path != "/runners/{id}/runs/{run}/outputs/{digest}" {
			r.Body = http.MaxBytesReader(w, r.Body, s.bodyLimit)
		}
		c := &request{Request: r, w: w}
		err := s.authorize(c, mode)
		var out any
		if err == nil {
			out, err = fn(c)
		}
		if out == served {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			p := problemFor(err)
			w.WriteHeader(p.Status)
			out = p
		}
		json.NewEncoder(w).Encode(out)
	})
}

// requestScheme reports the URL scheme the browser used to reach the Harness.
// When TLS terminates at a reverse proxy, the backend receives plain HTTP, so
// r.TLS is nil even though the browser used HTTPS. Proxies report the original
// scheme in X-Forwarded-Proto (or X-Forwarded-Ssl); honor those when present,
// otherwise fall back to the connection itself. Only http/https are accepted.
func requestScheme(r *http.Request) string {
	if r == nil {
		return "http"
	}
	if proto := forwardedScheme(r.Header); proto != "" {
		return proto
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func forwardedScheme(h http.Header) string {
	if v := firstHeaderToken(h, "X-Forwarded-Proto"); v != "" {
		switch strings.ToLower(v) {
		case "http", "https":
			return strings.ToLower(v)
		}
		return "" // malformed value: ignore, do not guess
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("X-Forwarded-Ssl"))) {
	case "on", "1", "https":
		return "https"
	}
	return ""
}

func firstHeaderToken(h http.Header, key string) string {
	v := h.Get(key)
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

func (s *Server) authorize(c *request, mode access) error {
	if k, err := c.Cookie("jagent_session"); err == nil {
		c.cookie = k.Value
	}
	c.bearer, _ = strings.CutPrefix(c.Header.Get("Authorization"), "Bearer ")
	mutation := c.Method != "GET" && c.Method != "HEAD" && c.Method != "OPTIONS"
	if mutation && (mode == public || c.cookie != "" && c.bearer == "") {
		scheme := requestScheme(c.Request)
		origin := c.Header.Get("Origin")
		if c.Header.Get("Sec-Fetch-Site") == "cross-site" || origin != "" && !strings.EqualFold(origin, scheme+"://"+c.Host) {
			return fail(403, "CSRF", "Cross-origin access is not allowed")
		}
	}
	if mode == public {
		return nil
	}
	var err error
	switch {
	case mode == browserOnly && c.cookie != "":
		c.user, err = store.ByCookie(c.Context(), s.db, c.cookie)
	case mode == browserOnly:
		return denied()
	case c.bearer != "":
		c.user, err = store.ByToken(c.Context(), s.db, c.bearer)
	case mode != bearerOnly && c.cookie != "":
		c.user, err = store.ByCookie(c.Context(), s.db, c.cookie)
	default:
		return denied()
	}
	if errors.Is(err, sql.ErrNoRows) {
		return denied()
	}
	if err != nil {
		return err
	}
	if c.bearer != "" && (c.URL.Path == "/api/v1/personal/agents" || strings.HasPrefix(c.URL.Path, "/api/v1/personal/agents/")) && c.PathValue("agent") != mainbot {
		return fail(403, "MAINBOT_ONLY", "Send the request to mainbot")
	}
	if mode == business && c.bearer == "" {
		online, err := s.mainbotOnline(c.Context(), c.id())
		if err != nil {
			return err
		}
		if !online {
			return fail(503, "MAINBOT_OFFLINE", "Start the Runner bound to mainbot")
		}
	}
	return nil
}
func (s *Server) mainbotOnline(ctx context.Context, user string) (bool, error) {
	var online bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM harness_mainbot m JOIN harness_runners r ON r.owner=m.owner AND r.id=m.runner_id WHERE m.owner=$1 AND r.last_seen>$2)`, user, time.Now().Add(-65*time.Second).UnixMilli()).Scan(&online)
	return online, err
}

func (s *Server) signal(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch := s.waiting[key]; ch != nil {
		close(ch)
		delete(s.waiting, key)
	}
}
func (s *Server) listen(key string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting[key] == nil {
		s.waiting[key] = make(chan struct{})
	}
	return s.waiting[key]
}
func key(user, kind, id string) string { return user + "\x00" + kind + "\x00" + id }
func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("encode %s: %v", reflect.TypeOf(v), err))
	}
	return string(b)
}
func now() int64            { return time.Now().UnixMilli() }
func stamp(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano) }

func bodyLimit(raw string) (int64, error) {
	if raw == "" {
		return 32 << 20, nil
	}
	value := strings.ToUpper(strings.TrimSpace(raw))
	factor := int64(1)
	for _, unit := range []struct {
		name  string
		scale int64
	}{{"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}, {"B", 1}} {
		if strings.HasSuffix(value, unit.name) {
			value = strings.TrimSpace(strings.TrimSuffix(value, unit.name))
			factor = unit.scale
			break
		}
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n <= 0 || n > (1<<62)/factor {
		return 0, errors.New("invalid JAGENT_MAX_CHAT_REQUEST_BODY_SIZE")
	}
	return n * factor, nil
}

func nullableString(v string) any {
	if v == "" {
		return nil
	}
	return v
}
