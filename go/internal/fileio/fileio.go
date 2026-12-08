package fileio

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"time"
)

func Hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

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

func Replace(d, p, s string, mode os.FileMode) error {
	r, e := os.OpenRoot(d)
	if e != nil {
		return e
	}
	defer r.Close()
	tmp := fmt.Sprintf("%s.%d.tmp", p, time.Now().UnixNano())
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
