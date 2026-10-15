package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEncryptedSessionRoundtrip(t *testing.T) {
	t.Setenv("DRIVELAH_SESSION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	p := filepath.Join(t.TempDir(), "session.enc")
	s := SessionSecret{"private-access-token", "private-refresh-token", time.Now().UTC().Add(time.Hour)}
	if e := saveSession(p, s); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(b, []byte(s.Access)) || bytes.Contains(b, []byte(s.Refresh)) {
		t.Fatal("plaintext secret persisted")
	}
	got, e := readSession(p)
	if e != nil || got.Access != s.Access || got.Refresh != s.Refresh {
		t.Fatal("roundtrip failed", e)
	}
	b[len(b)-1] ^= 1
	os.WriteFile(p, b, 0600)
	if _, e = readSession(p); e == nil {
		t.Fatal("tampered ciphertext accepted")
	}
}
