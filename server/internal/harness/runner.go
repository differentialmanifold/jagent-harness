package harness

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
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

type deviceSummary struct {
	ID      string `json:"deviceId"`
	Type    string `json:"runnerType"`
	Revoked bool   `json:"revoked,omitempty"`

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
type device struct {
	deviceSummary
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
func scanDevice(row rowScanner, summaryOnly bool) (device, error) {
	var r device
	var raw string
	var last int64
	var hidden bool
	var revoked int64
	if err := row.Scan(&raw, &last, &hidden, &revoked); err != nil {
		return r, err
	}
	var err error
	if summaryOnly {
		err = json.Unmarshal([]byte(raw), &r.deviceSummary)
	} else {
		err = json.Unmarshal([]byte(raw), &r)
	}
	r.Revoked = revoked != 0
	r.Seen = last
	r.Online = !r.Revoked && last > time.Now().Add(-65*time.Second).UnixMilli()
	r.Hidden = hidden || r.Revoked
	return r, err
}

func getDevice(ctx context.Context, db reader, owner, id string) (device, error) {
	row := db.QueryRowContext(ctx, "SELECT descriptor,last_seen,hidden,revoked_at FROM harness_devices WHERE owner=$1 AND id=$2", owner, id)
	return scanDevice(row, false)
}

func (s *Server) devices(ctx context.Context, owner string, includeHidden bool) ([]deviceSummary, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT descriptor,last_seen,hidden,revoked_at FROM harness_devices WHERE owner=$1 AND ((NOT hidden AND revoked_at=0) OR $2) ORDER BY last_seen DESC,id", owner, includeHidden)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []deviceSummary{}
	for rows.Next() {
		r, err := scanDevice(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, r.deviceSummary)
	}
	return out, rows.Err()
}

func (s *Server) runnerRoutes() {
	s.route("POST /device/register", deviceOnly, s.register)
	s.route("GET /devices", business, func(c *request) (any, error) {
		return s.devices(c.Context(), c.id(), c.URL.Query().Get("includeHidden") == "true")
	})
	s.route("GET /devices/{id}", business, func(c *request) (any, error) { return getDevice(c.Context(), s.db, c.id(), c.PathValue("id")) })
	s.route("PUT /devices/{id}/visibility", business, func(c *request) (any, error) {
		var body struct{ Hidden *bool }
		if err := c.body(&body); err != nil {
			return nil, err
		}
		if body.Hidden == nil {
			return nil, invalid("hidden is required")
		}
		return s.visibility(c.Context(), c.id(), c.PathValue("id"), *body.Hidden)
	})
	s.route("POST /device/disconnect", deviceOnly, func(c *request) (any, error) {
		id := c.device
		_, err := s.db.ExecContext(c.Context(), "UPDATE harness_devices SET last_seen=0 WHERE owner=$1 AND id=$2", c.id(), id)
		s.signal(key(c.id(), "device", id))
		return obj{"accepted": true}, err
	})
	s.route("GET /device/poll", deviceOnly, s.poll)
	s.route("GET /devices/{id}/workspaces", business, s.browse)
	s.route("POST /device/workspaces/result", deviceOnly, s.browseResult)
}
func (s *Server) register(c *request) (any, error) {
	var r device
	if err := c.body(&r); err != nil {
		return nil, err
	}
	if c.device != r.ID {
		return nil, fail(403, "WRONG_RUNNER", "Device ID differs from credential")
	}
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		return s.registerDevice(c, tx, &r, false)
	})
	if err == nil {
		s.signal(key(c.id(), "device", r.ID))
	}
	return r, err
}

// Enrollment authorizes a device credential. Ordinary registration can only
// refresh that device, and cannot undo revocation or rotate the secret.
func (s *Server) registerDevice(c *request, tx *sql.Tx, r *device, enroll bool) error {
	secret := c.Header.Get("X-Device-Secret")
	if !enroll {
		secret = c.deviceSecret
	}
	r.Revoked = false
	if !toolName.MatchString(r.Type) {
		return invalid("Invalid Runner type")
	}
	if !identifier.MatchString(r.ID) || strings.TrimSpace(r.Name) == "" || len(secret) < 32 || len(secret) > 256 ||
		len(r.Name) > 128 || len(r.Tools) == 0 || len(r.Tools) > 128 ||
		len(r.Instructions) > 32000 || len(r.Description) > 4000 ||
		len(r.Platform) > 256 || len(r.Root) > 2048 ||
		len(r.Source) > 2048 || len(r.RunnerSource) > 2048 ||
		len(r.Version) > 128 || len(r.Protocol) > 32 || len(r.Revision) > 160 || len(r.Capabilities) > 64 ||
		(r.Source == "") != (r.SHA == "") || r.SHA != "" && !digestPattern.MatchString(r.SHA) {
		return fail(400, "INVALID_RUNNER", "Invalid device descriptor")
	}
	names := map[string]bool{}
	for _, t := range r.Tools {
		if t.Name == outputTool.Name || t.Name == submitReviewTool.Name || t.Name == dreamTool.Name || !toolName.MatchString(t.Name) || names[t.Name] || t.Parameters["type"] != "object" {
			return fail(400, "INVALID_TOOLS", "Invalid tool catalog")
		}
		names[t.Name] = true
	}
	for _, v := range r.Capabilities {
		if len(v) > 128 {
			return invalid("Invalid capability")
		}
	}
	r.Hidden, r.Online, r.Seen = false, !enroll, 0
	if enroll {
		res, err := tx.ExecContext(c.Context(), `INSERT INTO harness_devices(owner,id,secret_hash,descriptor,last_seen,hidden) VALUES($1,$2,$3,$4,0,false) ON CONFLICT(owner,id) DO NOTHING`, c.id(), r.ID, store.Hash(secret), jsonString(r))
		if err != nil {
			return err
		}
		inserted, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if inserted == 1 {
			_, err = tx.ExecContext(c.Context(), "INSERT INTO harness_default_device(owner,device_id) VALUES($1,$2) ON CONFLICT DO NOTHING", c.id(), r.ID)
			return err
		}
	} else {
		r.Seen = now()
	}
	var old, hash string
	var revoked int64
	err := tx.QueryRowContext(c.Context(), "SELECT descriptor,secret_hash,revoked_at FROM harness_devices WHERE owner=$1 AND id=$2", c.id(), r.ID).Scan(&old, &hash, &revoked)
	if err != nil {
		return err
	}
	// Normal reconnects and retries use the active secret. Re-enrollment
	// can rotate it only with proof of the previous secret.
	same := subtle.ConstantTimeCompare([]byte(hash), []byte(store.Hash(secret))) == 1
	rotate := enroll && !same && subtle.ConstantTimeCompare([]byte(hash), []byte(store.Hash(c.Header.Get("X-Previous-Secret")))) == 1
	if !rotate && (!same || revoked != 0) {
		return fail(403, "RUNNER_AUTH", "Invalid device credential")
	}
	var prev device
	if err = json.Unmarshal([]byte(old), &prev); err != nil {
		return err
	}
	if prev.Type != r.Type {
		return invalid("Runner type cannot change for an existing device")
	}
	if !reflect.DeepEqual(prev.Tools, r.Tools) || prev.Instructions != r.Instructions || prev.Workspaces != r.Workspaces || prev.Root != r.Root {
		var busy bool
		if err := tx.QueryRowContext(c.Context(), "SELECT EXISTS(SELECT 1 FROM harness_runs WHERE owner=$1 AND device_id=$2 AND phase IN ('QUEUED','CLAIMED'))", c.id(), r.ID).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return fail(409, "RUNNER_BUSY", "Finish pending jobs before changing tools")
		}
	}
	changed, err := tx.ExecContext(c.Context(), `UPDATE harness_devices SET descriptor=$1,last_seen=$2,hidden=false,secret_hash=$3,
                revoked_at=0 WHERE owner=$4 AND id=$5 AND secret_hash=$6 AND revoked_at=$7`,
		jsonString(r), r.Seen, store.Hash(secret), c.id(), r.ID, hash, revoked)
	if err != nil {
		return err
	}
	if n, err := changed.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return denied()
	}
	return nil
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
	id := c.device
	var out obj
	if err := c.body(&out); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if q := s.lookups[key(c.id(), "device", id)]; q != nil && q.id == out["requestId"] {
		select {
		case q.reply <- out:
		default:
		}
	}
	return obj{"accepted": true}, nil
}
func (s *Server) poll(c *request) (any, error) {
	id := c.device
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
	if _, err := s.db.ExecContext(c.Context(), "UPDATE harness_devices SET last_seen=$1 WHERE owner=$2 AND id=$3 AND revoked_at=0", now(), c.id(), id); err != nil {
		return nil, err
	}
	k := key(c.id(), "device", id)
	timer := time.NewTimer(25 * time.Second)
	defer timer.Stop()
	for {
		wake := s.listen(k)
		// A device may have been revoked or the account suspended during long polling.
		if err := s.authorize(c, deviceOnly); err != nil {
			return nil, err
		}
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
	r, err := getDevice(ctx, s.db, owner, id)
	if err != nil {
		return nil, err
	}
	if r.Revoked {
		return nil, invalid("Re-enroll this device before restoring it")
	}
	if hidden {
		var used bool
		err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM harness_default_device WHERE owner=$1 AND device_id=$2 UNION ALL SELECT 1 FROM harness_runs WHERE owner=$1 AND device_id=$2 AND phase IN ('QUEUED','CLAIMED'))`, owner, id).Scan(&used)
		if err != nil {
			return nil, err
		}
		if used || r.Online {
			return nil, fail(409, "RUNNER_BUSY", "Device is in use")
		}
	}
	_, err = s.db.ExecContext(ctx, "UPDATE harness_devices SET hidden=$1 WHERE owner=$2 AND id=$3", hidden, owner, id)
	return obj{"hidden": hidden}, err
}

func (s *Server) browsePath(ctx context.Context, owner, id, path string) (any, error) {
	if len(path) > 2048 {
		return nil, invalid("Workspace path too long")
	}
	r, err := getDevice(ctx, s.db, owner, id)
	if err != nil {
		return nil, err
	}
	if !r.Workspaces || !r.Online {
		return nil, fail(409, "RUNNER_UNAVAILABLE", "Workspace Device unavailable")
	}
	k := key(owner, "device", id)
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
