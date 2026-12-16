package harness

import (
	"archive/zip"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"gopkg.in/yaml.v3"
)

const maxSkillBytes = 32 << 20

var unsafeSkillPart = regexp.MustCompile(`(?i)[<>:"|?*\\\x00-\x1f]|[. ]$|^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)`)

func portableSkillPath(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == "" || unsafeSkillPart.MatchString(part) {
			return false
		}
	}
	return true
}

var skillNameChars = regexp.MustCompile(`[^\p{L}\p{N}_-]+`)

func archiveFiles(archive *zip.Reader, filename string) (map[string]string, error) {
	if len(archive.File) > 2048 {
		return nil, invalid("Too many archive entries")
	}
	var remaining int64 = maxSkillBytes
	files := map[string]string{}
	roots := map[string]string{}
	for _, entry := range archive.File {
		name := strings.ReplaceAll(entry.Name, "\\", "/")
		if strings.HasPrefix(name, "/") || len(name) > 1 && name[1] == ':' {
			return nil, invalid("Archive paths must be relative")
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() {
			return nil, invalid("Skill archives can only contain regular files")
		}
		p, err := normalized(name)
		if err != nil {
			return nil, err
		}
		stream, err := entry.Open()
		if err != nil {
			return nil, invalid("Invalid archive entry")
		}
		b, err := io.ReadAll(io.LimitReader(stream, remaining+1))
		stream.Close()
		if err != nil || int64(len(b)) > remaining {
			return nil, invalid("Archive exceeds 32 MiB")
		}
		remaining -= int64(len(b))
		if slices.ContainsFunc(strings.Split(p, "/"), func(s string) bool { return s == "__MACOSX" || s == ".DS_Store" || strings.HasPrefix(s, "._") }) {
			continue
		}
		if _, ok := files[p]; ok {
			return nil, invalid("Duplicate archive path")
		}
		files[p] = string(b)
		if path.Base(p) != "SKILL.md" {
			continue
		}
		dir := path.Dir(p)
		name = path.Base(dir)
		if dir == "." || dir == "skills" {
			name = path.Base(filename)
			name = strings.TrimSuffix(name, path.Ext(name))
			var meta struct{ Name string }
			if front, ok := strings.CutPrefix(strings.ReplaceAll(string(b), "\r\n", "\n"), "---\n"); ok {
				if header, _, ok := strings.Cut(front, "\n---"); ok && yaml.Unmarshal([]byte(header), &meta) == nil && meta.Name != "" {
					name = meta.Name
				}
			}
			name = strings.Trim(skillNameChars.ReplaceAllString(strings.ToLower(name), "-"), "-")
			if name == "" {
				name = "imported-skill"
			}
		}
		if dir == "." {
			dir = ""
		}
		roots[dir] = "skills/" + name + "/"
	}
	if len(roots) == 0 {
		return nil, invalid("Archive must contain SKILL.md")
	}
	out := map[string]string{}
	for p, content := range files {
		found := false
		root := ""
		for prefix := range roots {
			if (prefix == "" || strings.HasPrefix(p, prefix+"/")) && (!found || len(prefix) > len(root)) {
				found = true
				root = prefix
			}
		}
		if !found {
			continue
		}
		dest := roots[root] + strings.TrimPrefix(p, root+"/")
		if _, ok := out[dest]; ok || !skillPath(dest) || !portableSkillPath(dest) {
			return nil, invalid("Conflicting skill resource paths")
		}
		out[dest] = content
	}
	return out, nil
}

// All edits, including directory deletes, renames and ZIP imports, use the
// Agent's existing revision check, change history and undo mechanism.
func (s *Server) applySkillFiles(c *request, p agentProfile, revision int64, files map[string]string, remove []string, reason string) (any, error) {
	ctx := c.Context()
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		edit := func(action, path, value string) error {
			change := obj{"revision": revision, "path": path, "content": value, "reason": reason}
			if err := editKnowledgeTx(ctx, tx, c.id(), p.ID, "", action, "USER", change, &p); err != nil {
				return err
			}
			revision = int64(p.Revision)
			return nil
		}
		for _, path := range remove {
			if err := edit("skills.remove", path, ""); err != nil {
				return err
			}
		}
		for _, path := range slices.Sorted(maps.Keys(files)) {
			if err := edit("skills.save", path, files[path]); err != nil {
				return err
			}
		}
		return nil
	})
	return p, err
}

func (s *Server) saveSkillFiles(c *request, p agentProfile) (any, error) {
	var b struct {
		Revision      int64
		Path, Content string
		Remove        []string
	}
	if err := c.body(&b); err != nil {
		return nil, err
	}
	files := map[string]string{}
	if b.Path != "" {
		files[b.Path] = b.Content
	}
	if len(files)+len(b.Remove) == 0 {
		return nil, invalid("Select a Skill file to edit")
	}
	return s.applySkillFiles(c, p, b.Revision, files, b.Remove, "Edited in Agent configuration")
}

func (s *Server) importSkills(c *request, p agentProfile) (any, error) {
	r, h, err := c.FormFile("file")
	if err != nil {
		return nil, invalid("Skills ZIP file is required")
	}
	defer r.Close()
	revision, err := strconv.ParseInt(c.FormValue("revision"), 10, 64)
	if err != nil {
		return nil, invalid("Agent revision is required")
	}
	reader, err := zip.NewReader(r, h.Size)
	if err != nil {
		return nil, invalid("Invalid Skills archive")
	}
	files, err := archiveFiles(reader, h.Filename)
	if err != nil {
		return nil, err
	}
	profile, err := s.applySkillFiles(c, p, revision, files, nil, "Imported Skills ZIP")
	return obj{"imported": len(files), "agent": profile}, err
}

func (s *Server) exportSkills(c *request, p agentProfile) (any, error) {
	files, err := s.files(c.Context(), c.id(), "agent/"+p.ID)
	if err != nil {
		return nil, err
	}
	c.w.Header().Set("Content-Disposition", "attachment; filename=\"skills.zip\"")
	return serveSkillsZip(c, files)
}

func serveSkillsZip(c *request, files map[string]file) (any, error) {
	c.w.Header().Set("Content-Type", "application/zip")
	return served, writeSkillsZip(c.w, files)
}

func writeSkillsZip(w io.Writer, files map[string]file) error {
	zw := zip.NewWriter(w)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !skillPath(name) {
			continue
		}
		entry, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return err
		}
		if _, err := io.WriteString(entry, files[name].Content); err != nil {
			return err
		}
	}
	return zw.Close()
}

// A digest travels with the tool requests. The archive itself goes only to
// the assigned device and never through the model, event stream or transcript.
func skillArchiveDigest(files map[string]file) (string, error) {
	for path := range files {
		if skillPath(path) {
			h := sha256.New()
			if err := writeSkillsZip(h, files); err != nil {
				return "", err
			}
			return hex.EncodeToString(h.Sum(nil)), nil
		}
	}
	return "", nil
}

func (s *Server) runnerSkills(c *request) (any, error) {
	j, err := getJob(c.Context(), s.db, c.id(), c.PathValue("run"))
	if err != nil {
		return nil, err
	}
	if c.device != j.Device || j.Status != "CLAIMED" || j.Cancelled || j.Agent != "" {
		return nil, fail(403, "WRONG_RUNNER", "An active Project claim is required")
	}
	resources, err := s.projectResources(c.Context(), c.id(), j.Request.Session)
	if err != nil {
		return nil, err
	}
	return serveSkillsZip(c, resources.files)
}
