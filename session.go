package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type SessionSecret struct {
	Access  string    `json:"access_token"`
	Refresh string    `json:"refresh_token"`
	Expires time.Time `json:"expires_at"`
}

func sessionPath(dir string) string { return filepath.Join(dir, "session.enc") }
func saveSession(path string, s SessionSecret) error {
	if strings.TrimSpace(s.Access) == "" || len(s.Access) > 16384 || len(s.Refresh) > 16384 || s.Expires.IsZero() {
		return errors.New("invalid session data")
	}
	plain, e := json.Marshal(s)
	if e != nil {
		return errors.New("session encoding failed")
	}
	defer clear(plain)
	encrypted, e := protectSecret(plain)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return errors.New("cannot create session directory")
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".session-")
	if e != nil {
		return errors.New("cannot create encrypted session")
	}
	temp := f.Name()
	defer os.Remove(temp)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(encrypted)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		return errors.New("cannot persist encrypted session")
	}
	if e = os.Rename(temp, path); e != nil {
		return errors.New("cannot replace encrypted session")
	}
	return nil
}
func readSession(path string) (SessionSecret, error) {
	var s SessionSecret
	f, e := os.Open(path)
	if e != nil {
		return s, e
	}
	defer f.Close()
	encrypted, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil || len(encrypted) > 65536 {
		return s, errors.New("invalid encrypted session")
	}
	plain, e := unprotectSecret(encrypted)
	if e != nil {
		return s, e
	}
	defer clear(plain)
	if e = json.Unmarshal(plain, &s); e != nil || s.Access == "" || s.Expires.IsZero() {
		return s, errors.New("invalid session payload")
	}
	return s, nil
}
func importSession(dir string, r io.Reader) error {
	b, e := io.ReadAll(io.LimitReader(r, 65537))
	if e != nil || len(b) > 65536 {
		return errors.New("invalid session input")
	}
	defer clear(b)
	var s SessionSecret
	if e = decode(b, &s); e != nil {
		return errors.New("invalid session JSON")
	}
	if !s.Expires.After(time.Now()) {
		return errors.New("session already expired")
	}
	return saveSession(sessionPath(dir), s)
}
