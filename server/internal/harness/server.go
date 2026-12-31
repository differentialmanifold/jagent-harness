package harness

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

type rowScanner interface{ Scan(...any) error }

type reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type Server struct {
	worker              string
	feishu              *feishuService
	adminHash           string
	registrationEnabled bool
	passwords           passwordGuard
	bodyLimit           int64
	cors                map[string]bool
	compaction          contextPolicy
	mcp                 map[string]cachedMCP

	maxConcurrentRuns int64
	activeRuns        atomic.Int64

	db      *sql.DB
	model   model.Client
	mux     *http.ServeMux
	ctx     context.Context
	mu      sync.Mutex
	waiting map[string]subscribers
	running map[string]context.CancelFunc
	wg      sync.WaitGroup
	Source  Source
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
	maxRuns := int64(128)
	if value := os.Getenv("JAGENT_MAX_CONCURRENT_RUNS"); value != "" {
		maxRuns, err = strconv.ParseInt(value, 10, 64)
		if err != nil || maxRuns < 1 {
			return nil, errors.New("JAGENT_MAX_CONCURRENT_RUNS must be a positive integer")
		}
	}
	registration := true
	if value := os.Getenv("JAGENT_REGISTRATION_ENABLED"); value != "" {
		registration, err = strconv.ParseBool(value)
		if err != nil {
			return nil, fmt.Errorf("JAGENT_REGISTRATION_ENABLED: %w", err)
		}
	}
	origins := map[string]bool{}
	for name, fallback := range map[string]string{"JAGENT_CORS_ORIGIN": "http://localhost:5175", "JAGENT_CORS_ORIGIN_127": "http://127.0.0.1:5175"} {
		origin := os.Getenv(name)
		if origin == "" {
			origin = fallback
		}
		origins[origin] = true
	}
	ctx, stop := context.WithCancel(ctx)
	s := &Server{
		worker: store.Secret("instance_"), maxConcurrentRuns: maxRuns,
		registrationEnabled: registration, bodyLimit: limit, cors: origins, compaction: policy,
		ctx: ctx, db: db, model: provider, Source: source,
		mux: http.NewServeMux(), running: map[string]context.CancelFunc{},
	}
	started := false
	defer func() {
		if !started {
			stop()
			s.Wait()
		}
	}()
	if address := os.Getenv("JAGENT_TRUSTED_PROXY_IP"); address != "" {
		proxy, err := netip.ParseAddr(address)
		if err != nil {
			return nil, fmt.Errorf("JAGENT_TRUSTED_PROXY_IP: %w", err)
		}
		s.passwords.proxy = proxy.Unmap()
	}
	if err := s.registerInstance(stop); err != nil {
		return nil, err
	}
	s.mcp = make(map[string]cachedMCP)
	s.toolRoutes()
	s.mcpRoutes()
	s.modelRoutes()
	s.knowledgeRoutes()
	s.agentKnowledgeRoutes()
	s.resourceRoutes()
	s.personalRoutes()
	s.contactRoutes()
	s.scheduleRoutes()
	s.evolutionRoutes()
	s.accessRoutes()
	s.pairingRoutes()
	s.adminRoutes()
	s.deviceRoutes()
	s.runnerRoutes()
	s.projectRoutes()
	s.runRoutes()
	s.route("GET /health", public, func(c *request) (any, error) {
		return obj{"status": "ok", "model": provider.Config.Model, "provider": "openai-compatible", "store": "sql"}, nil
	})
	s.route("GET /source/manifest", deviceRead, func(c *request) (any, error) {
		return obj{"version": source.Version, "revision": source.Revision, "sha256": source.Digest}, nil
	})
	s.route("GET /source/archive", deviceRead, func(c *request) (any, error) {
		c.w.Header().Set("Content-Type", "application/zip")
		_, err := c.w.Write(source.Archive)
		return served, err
	})
	s.feishu = &feishuService{s: s, active: map[channelKey]*feishuConnection{}}
	s.feishu.routes()
	if err := s.reconcile(ctx); err != nil {
		return nil, err
	}
	s.startPersonal()
	s.startCoordination()
	started = true
	return s, nil
}
func (s *Server) Done() <-chan struct{} { return s.ctx.Done() }
func (s *Server) Wait() {
	s.wg.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM harness_instances WHERE id=$1", s.worker); err != nil {
		log.Printf("retire instance: %v", err)
	}
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.ctx.Err() != nil {
		http.Error(w, "Harness stopped", http.StatusServiceUnavailable)
		return
	}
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
	s.mux.ServeHTTP(w, r)
}

type access int

const (
	public access = iota
	business
	deviceOnly
	deviceRead // Shared source and device-scoped recovery reads
	browserOnly
	bearerOnly
	adminOnly
	pairingReviewer
)

type request struct {
	*http.Request
	w                    http.ResponseWriter
	user                 store.User
	admin                bool
	cookie, bearer       string
	device, deviceSecret string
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
	s.mux.HandleFunc(method+" /api/v1"+path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch path {
		case "/pairings/start", "/pairings/poll", "/pairings/phone", "/pairings/phone/cancel",
			"/access/login", "/access/register", "/access/setup", "/access/password":
			r.Body = http.MaxBytesReader(w, r.Body, min(s.bodyLimit, 16<<10))
		case "/device/requests/result":
			r.Body = http.MaxBytesReader(w, r.Body, min(s.bodyLimit, 4<<20))
		default:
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

// The ingress proxy overwrites X-Forwarded-Proto with the browser-facing scheme.
func requestScheme(r *http.Request) string {
	if values := r.Header.Values("X-Forwarded-Proto"); len(values) == 1 {
		switch proto := strings.ToLower(strings.TrimSpace(values[0])); proto {
		case "http", "https":
			return proto
		}
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// SetAdminToken configures the operator credential before the HTTP listener starts.
func (s *Server) SetAdminToken(token string) {
	s.adminHash = store.Hash(token)
}

func (s *Server) authorize(c *request, mode access) error {
	if k, err := c.Cookie("jagent_session"); err == nil {
		c.cookie = k.Value
	}
	scheme, token, _ := strings.Cut(c.Header.Get("Authorization"), " ")
	if strings.EqualFold(scheme, "Admin") {
		if (mode != adminOnly && mode != pairingReviewer) || token == "" || subtle.ConstantTimeCompare([]byte(s.adminHash), []byte(store.Hash(token))) != 1 {
			return denied()
		}
		c.admin = true
		return nil
	}
	if mode == adminOnly {
		return denied()
	}
	if mode == pairingReviewer {
		mode = browserOnly
	}
	if strings.EqualFold(scheme, "Device") {
		if mode != deviceOnly && mode != deviceRead {
			return denied()
		}
		return s.authenticateDevice(c, token)
	}
	if mode == deviceOnly {
		return denied()
	}
	if strings.EqualFold(scheme, "Bearer") && mode != browserOnly {
		c.bearer = token
	}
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
	user, err := s.requestUser(c, mode)
	if errors.Is(err, sql.ErrNoRows) {
		return denied()
	}
	if err != nil {
		return err
	}
	c.user = user

	return nil
}

func (s *Server) requestUser(c *request, mode access) (store.User, error) {
	switch {
	case mode != browserOnly && c.bearer != "":
		if strings.HasPrefix(c.bearer, agentTokenPrefix) {
			user, err := store.ByAgentToken(c.Context(), s.db, c.bearer)
			if err == nil && !agentTokenRoute(c.Pattern) {
				return store.User{}, fail(403, "AGENT_TOKEN_SCOPE", "This token can only access the JAgent Skill API")
			}
			return user, err
		}
		return store.ByToken(c.Context(), s.db, c.bearer)
	case mode != bearerOnly && c.cookie != "":
		return store.ByCookie(c.Context(), s.db, c.cookie)
	default:
		return store.User{}, sql.ErrNoRows
	}
}

func (s *Server) defaultDeviceOnline(ctx context.Context, user string) (bool, error) {
	var online bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM harness_default_device m JOIN harness_devices r ON r.owner=m.owner AND r.id=m.device_id WHERE m.owner=$1 AND r.revoked_at=0 AND r.last_seen>$2)`, user, time.Now().Add(-65*time.Second).UnixMilli()).Scan(&online)
	return online, err
}

// A device poll lists the runs it is already handling. Other listeners
// accept all notifications for their key.
type subscribers map[chan struct{}]map[string]bool

// Notifications only tell readers to recheck durable state. Coalesce changes
// while a reader is busy and release even idle keys on disconnect.
func (s *Server) signal(key string) { s.notify(key, "") }

func (s *Server) notify(key, availableRun string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch, active := range s.waiting[key] {
		if availableRun != "" && active[availableRun] {
			continue
		}
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *Server) listen(key string) (<-chan struct{}, func()) {
	return s.subscribe(key, nil)
}

func (s *Server) subscribe(key string, active map[string]bool) (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting == nil {
		s.waiting = make(map[string]subscribers)
	}
	if s.waiting[key] == nil {
		s.waiting[key] = make(subscribers)
	}
	ch := make(chan struct{}, 1)
	s.waiting[key][ch] = active
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.waiting[key], ch)
		if len(s.waiting[key]) == 0 {
			delete(s.waiting, key)
		}
	}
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
