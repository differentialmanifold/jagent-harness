package harness

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"slices"
	"strings"
	"unicode"
)

// URL is consumed on admission. Only metadata travels in jobs, events and model context.
type fileRef struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Type   string `json:"mediaType,omitempty"`
	Size   int    `json:"size,omitempty"`
	URL    string `json:"url,omitempty"`
	source string // Set only by the Harness when forwarding to another session.
}

func (f *fileRef) decode() ([]byte, error) {
	name := strings.TrimSpace(f.Name)
	if name == "" || name == "." || name == ".." || len(f.Name) > 255 ||
		strings.ContainsAny(name, "/\\") || strings.IndexFunc(f.Name, unicode.IsControl) >= 0 {
		return nil, invalid("Invalid attachment filename")
	}
	f.Name = name
	media, params, err := mime.ParseMediaType(f.Type)
	if err != nil || len(media) > 255 || len(params) != 0 || !strings.Contains(media, "/") || strings.Contains(media, "*") {
		return nil, invalid("Invalid attachment media type")
	}
	header, data, ok := strings.Cut(f.URL, ",")
	if !ok || !strings.EqualFold(header, "data:"+media+";base64") || len(data) > base64.StdEncoding.EncodedLen(10<<20) {
		return nil, invalid("Expected a base64 file data URL up to 10 MiB")
	}
	content, err := base64.StdEncoding.Strict().DecodeString(data)
	if err != nil || len(content) == 0 || len(content) > 10<<20 {
		return nil, invalid("Invalid or empty file, maximum size is 10 MiB")
	}
	h := sha256.New()
	h.Write([]byte(f.Name + "\x00" + media + "\x00"))
	h.Write(content)
	f.ID, f.Type, f.Size, f.URL = hex.EncodeToString(h.Sum(nil)), media, len(content), ""
	return content, nil
}

func (f *fileRef) store(ctx context.Context, tx *sql.Tx, owner, session string) error {
	if f.ID == "" {
		content, err := f.decode()
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO harness_files(owner,session,id,name,media_type,size,content)
			VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, owner, session, f.ID, f.Name, f.Type, f.Size, content)
		return err
	}
	if !validOutputID(f.ID) || f.URL != "" {
		return invalid("Invalid file reference")
	}
	// Re-read stored metadata even if the caller supplied a name or size.
	source := f.source
	if source == "" {
		source = session
	}
	err := tx.QueryRowContext(ctx, `SELECT name,media_type,size FROM harness_files
		WHERE owner=$1 AND session=$2 AND id=$3`, owner, source, f.ID).Scan(&f.Name, &f.Type, &f.Size)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("File is unavailable in this session")
	}
	f.source = ""
	if err != nil || source == session {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO harness_files(owner,session,id,name,media_type,size,content)
		SELECT owner,$1,id,name,media_type,size,content FROM harness_files
		WHERE owner=$2 AND session=$3 AND id=$4 ON CONFLICT DO NOTHING`, session, owner, source, f.ID)
	return err
}

// Resolve retries and store uploads in the same transaction as the message.
func prepareAttachments(ctx context.Context, tx *sql.Tx, owner, session string, images []imageRef, files []fileRef) error {
	if len(images)+len(files) > 4 {
		return invalid("At most four attachments are allowed")
	}
	total := 0
	for i := range files {
		if err := files[i].store(ctx, tx, owner, session); err != nil {
			return err
		}
		total += files[i].Size
		if total > 20<<20 {
			return invalid("Attachments exceed 20 MiB")
		}
	}
	return validateImageBudget(images, total)
}

func resolveAttachments(ctx context.Context, db reader, owner, session string, ids []string) ([]imageRef, []fileRef, error) {
	if len(ids) > 4 {
		return nil, nil, invalid("At most four attachment references are allowed")
	}
	var images []string
	var files []fileRef
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			return nil, nil, invalid("Duplicate attachment reference")
		}
		if validOutputID(id) {
			files = append(files, fileRef{ID: id, source: session})
		} else {
			images = append(images, id)
		}
	}
	refs, err := resolveImages(ctx, db, owner, session, images)
	return refs, files, err
}

func (s *Server) runnerFile(c *request) (any, error) {
	var session, raw string
	err := s.db.QueryRowContext(c.Context(), `SELECT session,pending FROM harness_runs
		WHERE owner=$1 AND id=$2 AND device_id=$3 AND phase='CLAIMED' AND NOT cancelled`, c.id(), c.PathValue("run"), c.device).Scan(&session, &raw)
	if err != nil {
		return nil, err
	}
	var pending []call
	if err = json.Unmarshal([]byte(raw), &pending); err != nil {
		return nil, err
	}
	for _, tool := range pending {
		if tool.Name == "bash" && slices.Contains(stringsFrom(tool.Arguments["fileIds"]), c.PathValue("id")) {
			return s.serveFile(c, session)
		}
	}
	return nil, sql.ErrNoRows
}

func (s *Server) serveFile(c *request, session string) (any, error) {
	var name string
	var content []byte
	if err := s.db.QueryRowContext(c.Context(), "SELECT name,content FROM harness_files WHERE owner=$1 AND session=$2 AND id=$3", c.id(), session, c.PathValue("id")).Scan(&name, &content); err != nil {
		return nil, err
	}
	c.w.Header().Set("Content-Type", "application/octet-stream")
	c.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	c.w.Header().Set("X-Content-Type-Options", "nosniff")
	_, err := c.w.Write(content)
	return served, err
}
