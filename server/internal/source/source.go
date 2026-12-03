// Package source embeds the release's source snapshot for Coding Runners.
package source

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"strings"
)

//go:generate go run ../../cmd/source-bundle
//go:embed assets
var assets embed.FS

func Read() (archive []byte, version, revision, digest string, err error) {
	archive, err = assets.ReadFile("assets/source.zip")
	if err != nil {
		return nil, "", "", "", fmt.Errorf("source snapshot missing: run go generate ./internal/source before building: %w", err)
	}
	v, err := assets.ReadFile("assets/VERSION")
	if err != nil {
		return nil, "", "", "", err
	}
	rev, err := assets.ReadFile("assets/revision.txt")
	if err != nil {
		return nil, "", "", "", err
	}
	return archive, strings.TrimSpace(string(v)), strings.TrimSpace(string(rev)), fmt.Sprintf("%x", sha256.Sum256(archive)), nil
}
