package harness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
)

const defaultOutputLimit = 128 << 10
const outputHint = "Call tool_output with sessionId, outputId and query for a literal search, or offset for a UTF-8 byte range."

var outputTool = model.Tool{Name: "tool_output", Description: "Read a text attachment (use its file ID as outputId) or saved tool output by UTF-8 byte offset or find a literal and return nearby text. Device snapshots require the original device online. Continue at nextOffset.", Parameters: obj{"type": "object", "properties": obj{"outputId": obj{"type": "string"}, "query": obj{"type": "string"}, "offset": obj{"type": "integer"}, "limit": obj{"type": "integer"}, "sessionId": obj{"type": "string", "description": "Defaults to the current session. Only JAgent may read another session of this user."}}, "required": []string{"outputId"}}}

type outputStore interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// Server tools and context repair can run without a device. Only these
// snapshots need a body in SQL. Device snapshots store just the locator.
func writeOutput(ctx context.Context, db outputStore, owner, session, text string) (obj, error) {
	digest := sha256.Sum256([]byte(text))
	id := hex.EncodeToString(digest[:])
	_, err := db.ExecContext(ctx, `INSERT INTO harness_outputs(owner,session,id,device_id,content) VALUES($1,$2,$3,'',$4)
 ON CONFLICT(owner,session,id) DO UPDATE SET content=excluded.content,device_id='' WHERE harness_outputs.content IS NULL`, owner, session, id, []byte(text))
	return obj{"outputId": id, "sessionId": session, "bytes": len(text), "hint": outputHint}, err
}

func registerOutputs(ctx context.Context, tx *sql.Tx, owner string, j job, ids []string) error {
	if len(ids) > 16 {
		return invalid("Too many tool output snapshots")
	}
	for _, id := range ids {
		if j.Device == "" || !validOutputID(id) {
			return invalid("Invalid device output reference")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO harness_outputs(owner,session,id,device_id) VALUES($1,$2,$3,$4)
  ON CONFLICT(owner,session,id) DO UPDATE SET device_id=excluded.device_id WHERE harness_outputs.content IS NULL`, owner, j.Request.Session, id, j.Device); err != nil {
			return err
		}
	}
	return nil
}
func validOutputID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == sha256.Size && strings.ToLower(id) == id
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

func boundedOutput(ctx context.Context, db outputStore, owner string, j job, name string, value any) (any, error) {
	text := textOf(value)
	if len(text) <= j.outputLimit() || inlineNativeResult(name, value, j.outputLimit()) {
		return value, nil
	}
	return writeOutput(ctx, db, owner, j.Request.Session, text)
}
func (s *Server) readOutput(ctx context.Context, owner string, j job, a obj) (any, error) {
	session := str(a, "sessionId")
	sessionSupplied := session != ""
	if !sessionSupplied {
		session = j.Request.Session
	}
	if j.RepairTarget != "" && session != j.Request.Session && session != j.RepairTarget {
		return nil, invalid("Unassigned recovery target")
	}
	if session != j.Request.Session && j.Agent != primaryAgentID {
		return nil, invalid("Output belongs to another session")
	}
	id := str(a, "outputId")
	if !validOutputID(id) {
		return nil, invalid("Invalid output ID")
	}
	var device string
	var content []byte
	err := s.db.QueryRowContext(ctx, "SELECT device_id,content FROM harness_outputs WHERE owner=$1 AND session=$2 AND id=$3", owner, session, id).Scan(&device, &content)
	if errors.Is(err, sql.ErrNoRows) && session == j.Request.Session {
		err = s.db.QueryRowContext(ctx, "SELECT content FROM harness_files WHERE owner=$1 AND session=$2 AND id=$3", owner, session, id).Scan(&content)
		if err == nil && (!utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0) {
			return nil, invalid("Binary attachment. Use the file ID in a Project bash call with fileIds and a format-specific tool.")
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		if !sessionSupplied && j.Agent == primaryAgentID {
			return nil, invalid("Output not found in the current session. For a snapshot from another session, pass its sessionId.")
		}
		return nil, invalid("Output snapshot not found in this session")
	}
	if err != nil {
		return nil, err
	}
	start := asInt(a["offset"])
	if start < 0 {
		return nil, invalid("Offset outside output")
	}
	limit := int(asInt(a["limit"]))
	if limit == 0 {
		limit = min(4096, j.outputLimit()/8)
	}
	if limit < 16 || limit > 32768 {
		return nil, invalid("Read between 16 and 32768 bytes")
	}
	q := str(a, "query")
	if len(q) > 4096 {
		return nil, invalid("Search literal exceeds 4096 bytes")
	}
	if device != "" {
		r, err := getDevice(ctx, s.db, owner, device)
		if err != nil {
			return nil, err
		}
		if !r.Online {
			return nil, fail(409, "RUNNER_OFFLINE", "Reconnect the device that holds this output")
		}
		return s.deviceRequest(ctx, owner, device, "outputRequest", obj{"sessionId": session, "outputId": id, "offset": start, "limit": limit, "query": q})
	}
	if start > int64(len(content)) {
		return nil, invalid("Offset outside output")
	}
	result := obj{"outputId": id, "sessionId": session, "bytes": len(content)}
	if q != "" {
		i := bytes.Index(content[start:], []byte(q))
		if i < 0 {
			result["found"] = false
			return result, nil
		}
		hit := start + int64(i)
		result["matchOffset"] = hit
		start = max(0, hit-int64(limit/4))
	}
	b := content[start:min(int64(len(content)), start+int64(limit))]
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
		start++
	}
	if start+int64(len(b)) < int64(len(content)) {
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
