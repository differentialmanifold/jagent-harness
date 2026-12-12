package harness

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

var identifier = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")
var toolName = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var digestPattern = regexp.MustCompile("^[a-f0-9]{64}$")

type runnerSummary struct {
	ID           string   `json:"runnerId"`
	Name         string   `json:"name"`
	Runtime      string   `json:"runtime"`
	Version      string   `json:"version,omitempty"`
	Description  string   `json:"description"`
	Platform     string   `json:"platform"`
	Capabilities []string `json:"capabilities"`
	Workspaces   bool     `json:"workspaces"`
	Root         string   `json:"workspaceRoot,omitempty"`
	Online       bool     `json:"online"`
	Hidden       bool     `json:"hidden"`
	Seen         int64    `json:"lastSeen"`
}
type runner struct {
	runnerSummary
	Tools        []model.Tool      `json:"tools"`
	Instructions string            `json:"instructions"`
	Revision     string            `json:"buildRevision,omitempty"`
	Protocol     string            `json:"protocolVersion,omitempty"`
	RunnerSource string            `json:"runnerSourceWorkspace,omitempty"`
	Source       string            `json:"harnessSourceWorkspace,omitempty"`
	SHA          string            `json:"harnessSourceSha256,omitempty"`
	Diagnostics  map[string]string `json:"toolDiagnostics"`
}

// List requests only need the summary. Skip decoding potentially large tool
// schemas and diagnostics unless the caller explicitly requests the descriptor.
func scanRunner(row rowScanner, summaryOnly bool) (runner, error) {
	var r runner
	var raw string
	var last int64
	var hidden bool
	if err := row.Scan(&raw, &last, &hidden); err != nil {
		return r, err
	}
	var err error
	if summaryOnly {
		err = json.Unmarshal([]byte(raw), &r.runnerSummary)
	} else {
		err = json.Unmarshal([]byte(raw), &r)
	}
	r.Seen = last
	r.Online = last > time.Now().Add(-65*time.Second).UnixMilli()
	r.Hidden = hidden
	return r, err
}

func getRunner(ctx context.Context, db reader, owner, id string) (runner, error) {
	row := db.QueryRowContext(ctx, "SELECT descriptor,last_seen,hidden FROM harness_runners WHERE owner=$1 AND id=$2", owner, id)
	return scanRunner(row, false)
}

func (s *Server) runners(ctx context.Context, owner string, includeHidden bool) ([]runnerSummary, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT descriptor,last_seen,hidden FROM harness_runners WHERE owner=$1 AND (NOT hidden OR $2) ORDER BY last_seen DESC,id", owner, includeHidden)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []runnerSummary{}
	for rows.Next() {
		r, err := scanRunner(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, r.runnerSummary)
	}
	return out, rows.Err()
}

func (s *Server) runnerAuth(c *request, id string) error {
	var expected string
	err := s.db.QueryRowContext(c.Context(), "SELECT secret_hash FROM harness_runners WHERE owner=$1 AND id=$2", c.id(), id).Scan(&expected)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err != nil || subtle.ConstantTimeCompare([]byte(expected), []byte(store.Hash(c.Header.Get("X-Runner-Secret")))) != 1 {
		return fail(403, "RUNNER_AUTH", "Invalid Runner credentials")
	}
	return nil
}
func (s *Server) runnerRoutes() {
	s.route("POST /runners", bearerOnly, s.register)
	s.route("GET /runners", business, func(c *request) (any, error) {
		return s.runners(c.Context(), c.id(), c.URL.Query().Get("includeHidden") == "true")
	})
	s.route("GET /runners/{id}", business, func(c *request) (any, error) { return getRunner(c.Context(), s.db, c.id(), c.PathValue("id")) })
	s.route("PUT /runners/{id}/visibility", business, func(c *request) (any, error) {
		var body struct{ Hidden *bool }
		if err := c.body(&body); err != nil {
			return nil, err
		}
		if body.Hidden == nil {
			return nil, invalid("hidden is required")
		}
		return s.visibility(c.Context(), c.id(), c.PathValue("id"), *body.Hidden)
	})
	s.route("POST /runners/{id}/disconnect", bearerOnly, func(c *request) (any, error) {
		id := c.PathValue("id")
		if err := s.runnerAuth(c, id); err != nil {
			return nil, err
		}
		_, err := s.db.ExecContext(c.Context(), "UPDATE harness_runners SET last_seen=0 WHERE owner=$1 AND id=$2", c.id(), id)
		s.signal(key(c.id(), "runner", id))
		return obj{"accepted": true}, err
	})
	s.route("GET /runners/{id}/poll", bearerOnly, s.poll)
	s.route("GET /runners/{id}/workspaces", business, s.browse)
	s.route("POST /runners/{id}/workspaces/result", bearerOnly, s.browseResult)
}
func (s *Server) register(c *request) (any, error) {
	var r runner
	if err := c.body(&r); err != nil {
		return nil, err
	}
	secret := c.Header.Get("X-Runner-Secret")
	if !identifier.MatchString(r.ID) || len(secret) < 32 || len(secret) > 256 || len(r.Name) > 128 || len(r.Tools) == 0 || len(r.Tools) > 128 || len(r.Instructions) > 32000 || len(r.Description) > 4000 || len(r.Platform) > 256 || len(r.Root) > 2048 || len(r.Source) > 2048 || len(r.RunnerSource) > 2048 || len(r.Version) > 128 || len(r.Protocol) > 32 || len(r.Revision) > 160 || len(r.Capabilities) > 64 || (r.Source == "") != (r.SHA == "") || r.SHA != "" && !digestPattern.MatchString(r.SHA) {
		return nil, fail(400, "INVALID_RUNNER", "Invalid Runner registration")
	}
	names := map[string]bool{}
	for _, t := range r.Tools {
		if t.Name == outputTool.Name || t.Name == submitReviewTool.Name || t.Name == dreamTool.Name || !toolName.MatchString(t.Name) || names[t.Name] || t.Parameters["type"] != "object" {
			return nil, fail(400, "INVALID_TOOLS", "Invalid tool catalog")
		}
		names[t.Name] = true
	}
	for _, v := range r.Capabilities {
		if len(v) > 128 {
			return nil, invalid("Invalid capability")
		}
	}
	r.Seen = now()
	r.Hidden = false
	r.Online = true
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		// The insert wins the identity once, including simultaneous registrations.
		res, err := tx.ExecContext(c.Context(), `INSERT INTO harness_runners(owner,id,secret_hash,descriptor,last_seen,hidden) VALUES($1,$2,$3,$4,$5,false) ON CONFLICT DO NOTHING`, c.id(), r.ID, store.Hash(secret), jsonString(r), r.Seen)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			var old, hash string
			err = tx.QueryRowContext(c.Context(), "SELECT descriptor,secret_hash FROM harness_runners WHERE owner=$1 AND id=$2", c.id(), r.ID).Scan(&old, &hash)
			if err != nil {
				return err
			}
			if subtle.ConstantTimeCompare([]byte(hash), []byte(store.Hash(secret))) != 1 {
				return fail(403, "RUNNER_AUTH", "Invalid Runner credentials")
			}
			var prev runner
			if err = json.Unmarshal([]byte(old), &prev); err != nil {
				return err
			}
			if !reflect.DeepEqual(prev.Tools, r.Tools) || prev.Instructions != r.Instructions || prev.Workspaces != r.Workspaces || prev.Root != r.Root {
				var busy bool
				if err := tx.QueryRowContext(c.Context(), "SELECT EXISTS(SELECT 1 FROM harness_runs WHERE owner=$1 AND runner=$2 AND phase IN ('QUEUED','CLAIMED'))", c.id(), r.ID).Scan(&busy); err != nil {
					return err
				}
				if busy {
					return fail(409, "RUNNER_BUSY", "Finish pending jobs before changing tools")
				}
			}
			if _, err := tx.ExecContext(c.Context(), "UPDATE harness_runners SET descriptor=$1,last_seen=$2,hidden=false WHERE owner=$3 AND id=$4", jsonString(r), r.Seen, c.id(), r.ID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(c.Context(), "INSERT INTO harness_mainbot(owner,runner_id) VALUES($1,$2) ON CONFLICT DO NOTHING", c.id(), r.ID)
		return err
	})
	if err == nil {
		s.signal(key(c.id(), "runner", r.ID))
	}
	return r, err
}

type lookup struct {
	id, path  string
	delivered time.Time
	reply     chan obj
}

func (s *Server) browse(c *request) (any, error) {
	return s.browsePath(c.Context(), c.id(), c.PathValue("id"), c.URL.Query().Get("path"))
}
func (s *Server) browseResult(c *request) (any, error) {
	id := c.PathValue("id")
	if err := s.runnerAuth(c, id); err != nil {
		return nil, err
	}
	var out obj
	if err := c.body(&out); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if q := s.lookups[key(c.id(), "runner", id)]; q != nil && q.id == out["requestId"] {
		select {
		case q.reply <- out:
		default:
		}
	}
	return obj{"accepted": true}, nil
}
func (s *Server) poll(c *request) (any, error) {
	id := c.PathValue("id")
	if err := s.runnerAuth(c, id); err != nil {
		return nil, err
	}
	active := map[string]bool{}
	for _, a := range strings.Split(c.URL.Query().Get("activeRun"), ",") {
		if a != "" {
			active[a] = true
		}
	}
	available := len(active) == 0
	if v := c.URL.Query().Get("availableSlots"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, invalid("Invalid available slots")
		}
		available = n > 0
	}
	if _, err := s.db.ExecContext(c.Context(), "UPDATE harness_runners SET last_seen=$1 WHERE owner=$2 AND id=$3", now(), c.id(), id); err != nil {
		return nil, err
	}
	k := key(c.id(), "runner", id)
	timer := time.NewTimer(25 * time.Second)
	defer timer.Stop()
	for {
		wake := s.listen(k)
		out := obj{}
		s.mu.Lock()
		if q := s.lookups[k]; q != nil && time.Since(q.delivered) >= 2*time.Second {
			out["workspaceRequest"] = obj{"requestId": q.id, "path": q.path}
			q.delivered = time.Now()
		}
		s.mu.Unlock()
		err := s.pollJobs(c, id, active, available, out)
		if err != nil {
			return nil, err
		}
		if len(out) > 0 {
			return out, nil
		}
		select {
		case <-wake:
		case <-c.Context().Done():
			return nil, c.Context().Err()
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		case <-timer.C:
			return out, nil
		}
	}
}

func (s *Server) visibility(ctx context.Context, owner, id string, hidden bool) (any, error) {
	r, err := getRunner(ctx, s.db, owner, id)
	if err != nil {
		return nil, err
	}
	if hidden {
		var used bool
		err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM harness_mainbot WHERE owner=$1 AND runner_id=$2 UNION ALL SELECT 1 FROM harness_runs WHERE owner=$1 AND runner=$2 AND phase IN ('QUEUED','CLAIMED'))`, owner, id).Scan(&used)
		if err != nil {
			return nil, err
		}
		if used || r.Online {
			return nil, fail(409, "RUNNER_BUSY", "Runner is in use")
		}
	}
	_, err = s.db.ExecContext(ctx, "UPDATE harness_runners SET hidden=$1 WHERE owner=$2 AND id=$3", hidden, owner, id)
	return obj{"hidden": hidden}, err
}

func (s *Server) browsePath(ctx context.Context, owner, id, path string) (any, error) {
	if len(path) > 2048 {
		return nil, invalid("Workspace path too long")
	}
	r, err := getRunner(ctx, s.db, owner, id)
	if err != nil {
		return nil, err
	}
	if !r.Workspaces || !r.Online {
		return nil, fail(409, "RUNNER_UNAVAILABLE", "Workspace Runner unavailable")
	}
	k := key(owner, "runner", id)
	q := &lookup{id: store.Secret("lookup_"), path: path, reply: make(chan obj, 1)}
	s.mu.Lock()
	if s.lookups[k] != nil {
		s.mu.Unlock()
		return nil, fail(409, "LOOKUP_PENDING", "A directory lookup is pending")
	}
	s.lookups[k] = q
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.lookups, k); s.mu.Unlock() }()
	s.signal(k)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(10 * time.Second):
		return nil, fail(504, "RUNNER_TIMEOUT", "Directory lookup timed out")
	case out := <-q.reply:
		if e, _ := out["error"].(string); e != "" {
			return nil, fail(400, "WORKSPACE_ERROR", e)
		}
		return out, nil
	}
}
