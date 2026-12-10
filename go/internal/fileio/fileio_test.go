package fileio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHash(t *testing.T) {
	h1 := Hash("hello")
	h2 := Hash("hello")
	h3 := Hash("world")
	if h1 != h2 {
		t.Fatalf("Hash not deterministic: %q != %q", h1, h2)
	}
	if h1 == h3 {
		t.Fatalf("Hash collision for distinct inputs: %q", h1)
	}
	if len(h1) != 64 {
		t.Fatalf("expected 64-char sha256 hex, got %d (%q)", len(h1), h1)
	}
}

func TestRead(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "a.txt"), []byte("hello\nworld"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Read(root, filepath.Join("sub", "a.txt"))
	if err != nil || got != "hello\nworld" {
		t.Fatalf("Read = (%q, %v), want (%q, nil)", got, err, "hello\nworld")
	}

	if _, err := Read(root, "missing.txt"); err == nil {
		t.Fatal("expected error for missing file")
	}
	if _, err := Read(root, "sub"); err == nil {
		t.Fatal("expected error when reading a directory")
	}
	if _, err := Read(root, "../outside.txt"); err == nil {
		t.Fatal("expected error for path traversal")
	}
	if _, err := Read(root, filepath.Join(root, "sub", "a.txt")); err == nil {
		t.Fatal("expected error for absolute path")
	}

	// File exceeding 4 MiB limit must be rejected.
	big := make([]byte, (4<<20)+1)
	if err := os.WriteFile(filepath.Join(root, "big.bin"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(root, "big.bin"); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatalf("expected 4 MiB error, got %v", err)
	}
}

func TestReadRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(target, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink not supported in this environment: %v", err)
	}
	if _, err := Read(root, "link.txt"); err == nil {
		t.Fatal("expected error reading symlink")
	}
}

func TestReplace(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "note.txt")
	if err := os.WriteFile(p, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}

	if err := Replace(root, "note.txt", "new content", 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := Read(root, "note.txt")
	if err != nil || got != "new content" {
		t.Fatalf("after Replace: (%q, %v)", got, err)
	}

	if err := Replace(root, "../escape.txt", "bad", 0o600); err == nil {
		t.Fatal("expected Replace to reject path traversal")
	}
}

func TestWriteAndCheckWrite(t *testing.T) {
	root := t.TempDir()

	// CheckWrite on nested nonexistent file must NOT create parent dirs.
	exists, _, err := CheckWrite(root, "nested/dir/new.txt")
	if err != nil || exists {
		t.Fatalf("CheckWrite new file = (%v, %v), want (false, nil)", exists, err)
	}
	if _, err := os.Stat(filepath.Join(root, "nested")); !os.IsNotExist(err) {
		t.Fatalf("CheckWrite should not create parent dirs, stat err = %v", err)
	}

	// Write creates parent dirs and writes atomically.
	if err := Write(root, "nested/dir/new.txt", "line1\n", 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Read(root, "nested/dir/new.txt")
	if err != nil || got != "line1\n" {
		t.Fatalf("Read after Write = (%q, %v)", got, err)
	}

	// CheckWrite now reports existing file.
	exists, _, err = CheckWrite(root, "nested/dir/new.txt")
	if err != nil || !exists {
		t.Fatalf("CheckWrite existing file = (%v, %v), want (true, nil)", exists, err)
	}

	// Overwriting existing file succeeds.
	if err := Write(root, "nested/dir/new.txt", "line2\n", 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = Read(root, "nested/dir/new.txt")
	if err != nil || got != "line2\n" {
		t.Fatalf("Read after overwrite = (%q, %v)", got, err)
	}

	// Invalid paths and non-directory ancestors are rejected.
	for _, bad := range []string{"", "   ", ".", "../escape.txt", "nested/", "nested/dir", "nested/dir/new.txt/child.txt", filepath.Join(root, "abs.txt")} {
		if _, _, err := CheckWrite(root, bad); err == nil {
			t.Errorf("CheckWrite(%q) expected error, got nil", bad)
		}
		if err := Write(root, bad, "x", 0o644); err == nil {
			t.Errorf("Write(%q) expected error, got nil", bad)
		}
	}
}

func TestWriteRejectsEscapingSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	linkDir := filepath.Join(root, "escape")
	if err := os.Symlink(outside, linkDir); err != nil {
		t.Skipf("symlink not supported in this environment: %v", err)
	}
	if _, _, err := CheckWrite(root, "escape/sub/pwn.txt"); err == nil {
		t.Fatal("CheckWrite must reject symlink directory escaping root")
	}
	if err := Write(root, "escape/sub/pwn.txt", "bad", 0o644); err == nil {
		t.Fatal("Write must reject symlink directory escaping root")
	}
	if _, err := os.Stat(filepath.Join(outside, "sub", "pwn.txt")); !os.IsNotExist(err) {
		t.Fatal("file should not have been created outside root")
	}
}
