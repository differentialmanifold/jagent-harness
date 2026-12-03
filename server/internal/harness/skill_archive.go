package harness

import (
	"archive/zip"
	"gopkg.in/yaml.v3"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
)

var skillNameChars = regexp.MustCompile(`[^\p{L}\p{N}_-]+`)

func archiveFiles(archive *zip.Reader, filename string) (map[string]string, error) {
	if len(archive.File) > 2048 {
		return nil, invalid("Too many archive entries")
	}
	var remaining int64 = 32 << 20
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
		if _, ok := out[dest]; ok || !editable(dest) {
			return nil, invalid("Conflicting skill resource paths")
		}
		out[dest] = content
	}
	return out, nil
}
