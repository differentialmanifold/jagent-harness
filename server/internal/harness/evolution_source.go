package harness

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Only the packaged source is visible. Never read paths from the host.
func (s *Server) evolutionSourceText(path, query string) string {
	z, err := zip.NewReader(bytes.NewReader(s.Source.Archive), int64(len(s.Source.Archive)))
	if err != nil {
		return "No source snapshot available."
	}
	var names []string
	for _, f := range z.File {
		if path == "" {
			if strings.Contains(f.Name, query) {
				names = append(names, f.Name)
			}
			if len(names) == 80 {
				break
			}
			continue
		}
		if f.Name != path {
			continue
		}
		r, err := f.Open()
		if err != nil {
			break
		}
		defer r.Close()
		data, err := io.ReadAll(io.LimitReader(r, 512<<10))
		if err != nil || !utf8.Valid(data) {
			break
		}
		i := bytes.Index(data, []byte(query))
		if i < 0 {
			return "Query not found in the first 512 KiB."
		}
		start := max(0, i-1800)
		for start > 0 && !utf8.RuneStart(data[start]) {
			start--
		}
		return boundedText(string(data[start:]), 6000)
	}
	if len(names) > 0 {
		return strings.Join(names, "\n")
	}
	return "No matching source file."
}

// Only explicit public links supplied in a local research request can cause
// network reads. A model or recorded conversation cannot select a destination.
var publicFile = regexp.MustCompile(`https://github\.com/([a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+)/blob/([a-zA-Z0-9_./-]+)`)

func publicReferences(ctx context.Context, text string) map[string]string {
	refs := map[string]string{}
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, match := range publicFile.FindAllStringSubmatch(text, 3) {
		if strings.Contains(match[0], "..") {
			continue
		}
		refs[match[0]] = "Unavailable"
		req, err := http.NewRequestWithContext(ctx, "GET", "https://raw.githubusercontent.com/"+match[1]+"/"+match[2], nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		if resp.StatusCode == 200 && err == nil {
			refs[match[0]] = boundedText(strings.ToValidUTF8(string(body), ""), 6000)
		}
	}
	return refs
}
