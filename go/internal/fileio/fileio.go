package fileio

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

var tmpSeq atomic.Uint64

func Hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// CleanLocal validates and cleans a relative file path inside a workspace root.
func CleanLocal(p string) (string, error) {
	if strings.TrimSpace(p) == "" || strings.HasSuffix(p, "/") || strings.HasSuffix(p, `\`) {
		return "", errors.New("invalid file path")
	}
	clean := filepath.Clean(p)
	if clean == "." || !filepath.IsLocal(clean) {
		return "", errors.New("path escapes workspace root")
	}
	return clean, nil
}

func Read(d, p string) (string, error) {
	r, e := os.OpenRoot(d)
	if e != nil {
		return "", e
	}
	defer r.Close()
	i, e := r.Lstat(p)
	if e != nil {
		return "", e
	}
	if !i.Mode().IsRegular() || i.Size() > 4<<20 {
		return "", errors.New("expected regular file <=4 MiB")
	}
	b, e := r.ReadFile(p)
	return string(b), e
}

// CheckWrite validates a target file path inside root d without creating directories or files.
// It reports whether a regular file already exists at p along with its permission bits.
func CheckWrite(d, p string) (exists bool, mode os.FileMode, err error) {
	clean, err := CleanLocal(p)
	if err != nil {
		return false, 0, err
	}
	r, err := os.OpenRoot(d)
	if err != nil {
		return false, 0, err
	}
	defer r.Close()

	info, err := r.Lstat(clean)
	if err == nil {
		if !info.Mode().IsRegular() {
			return false, 0, errors.New("expected regular file")
		}
		return true, info.Mode().Perm(), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, 0, err
	}

	// Verify existing ancestor path components are directories within root
	// and do not escape via symlinks or traverse through a regular file.
	dir := filepath.Dir(clean)
	if dir != "." {
		parts := strings.Split(filepath.ToSlash(dir), "/")
		for i := range parts {
			prefix := filepath.FromSlash(strings.Join(parts[:i+1], "/"))
			st, se := r.Stat(prefix)
			if se == nil {
				if !st.IsDir() {
					return false, 0, fmt.Errorf("%s is not a directory", filepath.ToSlash(prefix))
				}
				continue
			}
			if errors.Is(se, os.ErrNotExist) {
				break
			}
			return false, 0, se
		}
	}
	return false, 0, nil
}

func Replace(d, p, s string, mode os.FileMode) error {
	r, e := os.OpenRoot(d)
	if e != nil {
		return e
	}
	defer r.Close()
	return writeAtomic(r, p, s, mode)
}

// Write safely creates parent directories inside root d and atomically writes s to p.
func Write(d, p, s string, mode os.FileMode) error {
	clean, err := CleanLocal(p)
	if err != nil {
		return err
	}
	r, err := os.OpenRoot(d)
	if err != nil {
		return err
	}
	defer r.Close()

	if info, err := r.Lstat(clean); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("expected regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if dir := filepath.Dir(clean); dir != "." {
		if err := r.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return writeAtomic(r, clean, s, mode)
}

func writeAtomic(r *os.Root, p, s string, mode os.FileMode) error {
	mode &= 0o777
	if mode == 0 {
		mode = 0o644
	}
	tmp := fmt.Sprintf("%s.%d.%d.tmp", p, time.Now().UnixNano(), tmpSeq.Add(1))
	f, e := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if e != nil {
		return e
	}
	defer r.Remove(tmp)
	_, e = f.WriteString(s)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return r.Rename(tmp, p)
}
