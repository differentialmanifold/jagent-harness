package harness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

const defaultOutputLimit = 128 << 10
const outputHint = "Call tool_output with sessionId, outputId and query for a literal search, or offset for a UTF-8 byte range."

var outputTool = model.Tool{Name: "tool_output", Description: "Read an immutable tool output by UTF-8 byte offset or find a literal and return nearby text. Continue at nextOffset.", Parameters: obj{"type": "object", "properties": obj{"outputId": obj{"type": "string"}, "query": obj{"type": "string"}, "offset": obj{"type": "integer"}, "limit": obj{"type": "integer"}, "sessionId": obj{"type": "string", "description": "Defaults to the current session. Only mainbot may read another session of this user."}}, "required": []string{"outputId"}}}

func outputDir(owner, session string) string {
	root := os.Getenv("JAGENT_OUTPUT_DIR")
	if root == "" {
		root = filepath.Join(os.Getenv("JAGENT_STATE_DIR"), "data", "tool-outputs")
	}
	app := os.Getenv("JAGENT_APPLICATION_ID")
	if app == "" {
		app = "agent-server"
	}
	return filepath.Join(root, store.Hash(app+"\x00"+owner), store.Hash(session))
}

func writeOutput(owner, session string, src io.Reader, expected string) (obj, error) {
	dir := outputDir(owner, session)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".incoming-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, h), src)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return nil, err
	}
	id := hex.EncodeToString(h.Sum(nil))
	if expected != "" && expected != id {
		return nil, invalid("Tool output checksum mismatch")
	}
	if err = os.Rename(f.Name(), filepath.Join(dir, id)); err != nil {
		return nil, err
	}
	return obj{"outputId": id, "sessionId": session, "bytes": size, "hint": outputHint}, nil
}
func validOutputID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == sha256.Size && strings.ToLower(id) == id
}
func (s *Server) uploadOutput(c *request) (any, error) {
	id := c.PathValue("digest")
	if !validOutputID(id) {
		return nil, invalid("Invalid output digest")
	}
	runner := c.PathValue("id")
	if err := s.runnerAuth(c, runner); err != nil {
		return nil, err
	}
	j, err := getJob(c.Context(), s.db, c.id(), c.PathValue("run"))
	if err != nil {
		return nil, err
	}
	if j.Runner != runner || (j.Status != "CLAIMED" && j.Status != "INTERRUPTED") {
		return nil, fail(403, "WRONG_RUNNER", "This Runner does not own an active claim")
	}
	return writeOutput(c.id(), j.Request.Session, c.Body, id)
}

func (j job) outputLimit() int {
	if j.OutputLimit > 0 {
		return j.OutputLimit
	}
	return defaultOutputLimit
}

// Match the Runner's byte count before JSON escaping native text and shell streams.
func inlineNativeResult(name string, value any, limit int) bool {
	fields, ok := value.(obj)
	if !ok {
		return false
	}
	meta := maps.Clone(fields)
	var size int
	switch name {
	case "read":
		s, ok := meta["content"].(string)
		if !ok || meta["type"] != "text" {
			return false
		}
		size = len(s)
		delete(meta, "content")
	case "bash":
		out, okOut := meta["stdout"].(string)
		errOut, okErr := meta["stderr"].(string)
		if !okOut || !okErr {
			return false
		}
		size = len(out) + len(errOut)
		delete(meta, "stdout")
		delete(meta, "stderr")
	default:
		return false
	}
	return size <= limit && len(jsonString(meta)) <= limit
}

func boundedOutput(owner string, j job, name string, value any) (any, error) {
	text := textOf(value)
	if len(text) <= j.outputLimit() || inlineNativeResult(name, value, j.outputLimit()) {
		return value, nil
	}
	return writeOutput(owner, j.Request.Session, strings.NewReader(text), "")
}
func readOutput(ctx context.Context, owner string, j job, a obj) (any, error) {
	session := str(a, "sessionId")
	sessionSupplied := session != ""
	if !sessionSupplied {
		session = j.Request.Session
	}
	if j.RepairTarget != "" && session != j.Request.Session && session != j.RepairTarget {
		return nil, invalid("Unassigned recovery target")
	}
	if session != j.Request.Session && j.Agent != mainbot {
		return nil, invalid("Output belongs to another session")
	}
	id := str(a, "outputId")
	if !validOutputID(id) {
		return nil, invalid("Invalid output ID")
	}
	f, err := os.Open(filepath.Join(outputDir(owner, session), id))
	if errors.Is(err, os.ErrNotExist) {
		if !sessionSupplied && j.Agent == mainbot {
			return nil, invalid("Output not found in the current session. For a snapshot from another session, pass its sessionId.")
		}
		return nil, invalid("Output snapshot not found in this session")
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := asInt(a["offset"])
	if start < 0 || start > info.Size() {
		return nil, invalid("Offset outside output")
	}
	limit := int(asInt(a["limit"]))
	if limit == 0 {
		limit = min(4096, j.outputLimit()/8)
	}
	if limit < 16 || limit > 32768 {
		return nil, invalid("Read between 16 and 32768 bytes")
	}
	result := obj{"outputId": id, "sessionId": session, "bytes": info.Size()}
	if q := str(a, "query"); q != "" {
		if len(q) > 4096 {
			return nil, invalid("Search literal exceeds 4096 bytes")
		}
		window := make([]byte, 65536+len(q))
		pos := start
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n, e := f.ReadAt(window, pos)
			idx := bytes.Index(window[:n], []byte(q))
			if idx >= 0 {
				hit := pos + int64(idx)
				result["matchOffset"] = hit
				start = max(0, hit-int64(limit/4))
				break
			}
			if e == io.EOF {
				result["found"] = false
				return result, nil
			}
			if e != nil {
				return nil, e
			}
			pos += int64(n - len(q) + 1)
		}
	}
	b := make([]byte, limit)
	n, err := f.ReadAt(b, start)
	if err != nil && err != io.EOF {
		return nil, err
	}
	b = b[:n]
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
		start++
	}
	if start+int64(len(b)) < info.Size() {
		for k := 0; k < 3 && len(b) > 0; k++ {
			_, size := utf8.DecodeLastRune(b)
			if size != 1 || b[len(b)-1] < utf8.RuneSelf {
				break
			}
			b = b[:len(b)-1]
		}
	}
	result["offset"] = start
	result["content"] = strings.ToValidUTF8(string(b), "�")
	result["nextOffset"] = start + int64(len(b))
	return result, nil
}

func (s *Server) projectOutputSettings(ctx context.Context, owner, id string, a obj) (any, error) {
	ss, err := getSession(ctx, s.db, owner, id)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(ss.Project, "personal_") {
		return nil, invalid("Expected a Project session")
	}
	if v, ok := a["bytes"]; ok {
		n := asInt(v)
		if n < 1024 || n > 8<<20 || float64(n) != v {
			return nil, invalid("bytes must be an integer between 1024 and 8388608")
		}
		_, err = s.db.ExecContext(ctx, "INSERT INTO harness_project_output_limits(owner,project,bytes) VALUES($1,$2,$3) ON CONFLICT(owner,project) DO UPDATE SET bytes=excluded.bytes", owner, ss.Project, n)
		if err != nil {
			return nil, err
		}
	}
	var n int
	err = s.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT bytes FROM harness_project_output_limits WHERE owner=$1 AND project=$2),$3)", owner, ss.Project, defaultOutputLimit).Scan(&n)
	return obj{"projectId": ss.Project, "bytes": n}, err
}
