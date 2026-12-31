package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var sourceRoots = []string{"server", "console", "desktop", "mobile", "sdk", "protocol", "docs", "skills", "examples", "scripts", "assets", ".github"}
var rootFiles = []string{"README.md", "README.zh-CN.md", "CONTRIBUTING.md", "QUICK_START.md", "Makefile", "LICENSE", ".env.example", ".gitignore", ".gitattributes"}

// In a source export, or for an uncommitted implementation file, admit only product paths.
var sourcePattern = regexp.MustCompile(`^(server/(cmd|internal)/.+\.(go|sql)|server/internal/agenttools/(operations|personal-tools)\.json|server/internal/harness/builtin/.+\.(txt|md|json|mjs)|server/(go\.(mod|sum)|README\.md|internal/source/assets/VERSION)|(console|sdk/node)/(src/.+\.(ts|json|vue|css)|test/.+\.test\.ts)|mobile/(README(\.zh-CN)?\.md|ios/(JAgent(Tests|UITests)?/[\w]+\.swift|JAgent/Info\.plist|JAgent/Assets\.xcassets/[\w./-]+\.(json|png|svg)|JAgent\.xcodeproj/(project\.pbxproj|xcshareddata/xcschemes/JAgent\.xcscheme)))|sdk/node/install\.mjs|desktop/(build\.mts|assets/jagent\.(svg|png)|src/[\w-]+\.(ts|cts|html)|test/[\w.-]+\.test\.mts)|(console|desktop|sdk/node|protocol|scripts)/(README(\.zh-CN)?\.md|LICENSE|(package(-lock)?|tsconfig(\.test)?)\.json)|console/(src/visualization\.html|serve\.mts|index\.html|vite\.config\.ts)|scripts/((lib/)?[\w.-]+\.mts|README\.md|macos/(start|desktop)\.command|windows/(start|desktop)\.cmd)|protocol/(openapi\.json|schema\.json|schema\.test\.mts|fixtures/[\w-]+\.json)|examples/credential-plugin/(main\.go|README\.md)|(docs|skills|assets|\.github/workflows)/.+\.(md|mts|svg|yml|png|webp))$`)

func sourceFiles(root string) ([]string, string, error) {
	var entries map[string]bool
	revision := "unknown"
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		git := func(args ...string) ([]byte, error) {
			cmd := exec.Command("git", args...)
			cmd.Dir = root
			return cmd.Output()
		}
		data, err := git("ls-files", "-t", "-z", "--cached", "--others", "--exclude-standard")
		if err != nil {
			return nil, "", fmt.Errorf("list product sources: %w", err)
		}
		entries = map[string]bool{}
		for _, line := range bytes.Split(data, []byte{0}) {
			if len(line) > 2 {
				entries[string(line[2:])] = line[0] != '?'
			}
		}
		if rev, err := git("rev-parse", "HEAD"); err == nil {
			revision = strings.TrimSpace(string(rev))
			if dirty, err := git("status", "--porcelain"); err == nil && len(dirty) > 0 {
				revision += "-dirty"
			}
		}
	}
	var out []string
	err := fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if d.IsDir() {
			if !strings.Contains(p, "/") && !slices.Contains(sourceRoots, p) || strings.HasPrefix(d.Name(), ".") && p != ".github" || slices.Contains([]string{"target", "dist", "data", "node_modules", "coverage"}, d.Name()) || p == "server/bin" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(p, "server/internal/source/assets/") && p != "server/internal/source/assets/VERSION" {
			return nil
		}
		// Skip native packaging icons even when Git tracks them.
		if ext := strings.ToLower(filepath.Ext(p)); ext == ".icns" || ext == ".ico" || strings.Contains(p, ".appiconset/") {
			return nil
		}
		base := slices.Contains(rootFiles, p)
		if entries != nil {
			tracked, listed := entries[p]
			if !listed || !base && !tracked && !sourcePattern.MatchString(p) {
				return nil
			}
		} else if !base && !sourcePattern.MatchString(p) {
			return nil
		}
		if !strings.Contains(p, "/") && !base {
			return nil
		}
		out = append(out, p)
		return nil
	})
	slices.Sort(out)
	return out, revision, err
}
