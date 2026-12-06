package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGgufDirTakesTheFolder(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "model-00001-of-00001.gguf")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ggufDir(file); got != dir {
		t.Fatalf("a file must become its folder: got %q, want %q", got, dir)
	}
	if got := ggufDir(dir); got != dir {
		t.Fatalf("a folder must stay as it is: got %q, want %q", got, dir)
	}
	if got := ggufDir(""); got != "" {
		t.Fatalf("empty must stay empty: got %q", got)
	}
	// A .gguf that is not on disk yet still names a file, so its folder is used;
	// this is what lets the argument be built before a mount is there.
	missing := filepath.Join(dir, "absent.gguf")
	if got := ggufDir(missing); got != dir {
		t.Fatalf("a .gguf path that is not there must still become its folder: got %q, want %q", got, dir)
	}
	// Anything without the suffix is taken as a folder, even when it does not exist.
	unknown := filepath.Join(dir, "not-there-yet")
	if got := ggufDir(unknown); got != unknown {
		t.Fatalf("a path with no .gguf suffix stays as it is: got %q", got)
	}
}
