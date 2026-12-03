// Command source-bundle packages the same allowlisted working tree used by the Runner.
package main

import (
	"archive/zip"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
)

func main() {
	if err := build(); err != nil {
		log.Fatal(err)
	}
}
func build() error {
	root, err := filepath.Abs("../../..")
	if err != nil {
		return err
	}
	names, revision, err := sourceFiles(root)
	if err != nil {
		return err
	}
	out, err := os.CreateTemp("assets", ".archive-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	zw := zip.NewWriter(out)
	for _, name := range names {
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			return fmt.Errorf("source %s: %w", name, err)
		}
		w, err := zw.Create(name)
		if err == nil {
			_, err = io.Copy(w, f)
		}
		f.Close()
		if err != nil {
			return err
		}
	}
	if err = zw.Close(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	if err = os.WriteFile("assets/revision.txt", []byte(revision), 0644); err != nil {
		return err
	}
	return os.Rename(out.Name(), "assets/source.zip")
}
