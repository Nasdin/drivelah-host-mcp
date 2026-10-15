package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSavedCredentialsAndRestart(t *testing.T) {
	t.Setenv("DRIVELAH_SESSION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("DRIVELAH_USERNAME", "")
	t.Setenv("DRIVELAH_PASSWORD", "")
	dir := t.TempDir()
	c := savedCredentials{"synthetic@example.invalid", "synthetic-password"}
	if !needsSetup(dir) {
		t.Fatal("fresh setup not detected")
	}
	if e := saveCredentials(dir, c); e != nil {
		t.Fatal(e)
	}
	if needsSetup(dir) {
		t.Fatal("saved setup not detected")
	}
	b, _ := os.ReadFile(credentialsPath(dir))
	if bytes.Contains(b, []byte(c.Username)) || bytes.Contains(b, []byte(c.Password)) {
		t.Fatal("plaintext persisted")
	}
	l := newLiveClient()
	l.gap = 0
	l.sessionFile = sessionPath(dir)
	n := 0
	l.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		n++
		r.ParseForm()
		if r.Form.Get("password") != c.Password {
			t.Fatal("saved credential missing")
		}
		return response(200, `{"access_token":"synthetic-access","refresh_token":"synthetic-refresh","token_type":"bearer","scope":"user","expires_in":3600}`), nil
	})
	if e := l.authenticate(context.Background()); e != nil {
		t.Fatal(e)
	}
	restarted := newLiveClient()
	restarted.sessionFile = sessionPath(dir)
	restarted.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("restart should use saved token")
		return nil, nil
	})
	if e := restarted.authenticate(context.Background()); e != nil {
		t.Fatal(e)
	}
	if n != 1 || restarted.refresh != "synthetic-refresh" {
		t.Fatal("session not reused")
	}
	b[len(b)-1] ^= 1
	os.WriteFile(credentialsPath(dir), b, 0600)
	if _, e := readCredentials(dir); e == nil {
		t.Fatal("tampering accepted")
	}
}
func TestRefreshRotatesSavedToken(t *testing.T) {
	t.Setenv("DRIVELAH_SESSION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	dir := t.TempDir()
	saveSession(sessionPath(dir), SessionSecret{"old", "old-refresh", time.Now().Add(-time.Hour)})
	l := newLiveClient()
	l.gap = 0
	l.sessionFile = sessionPath(dir)
	l.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "old-refresh" || r.Form.Get("password") != "" {
			t.Fatal("wrong refresh request")
		}
		return response(200, `{"access_token":"new","refresh_token":"new-refresh","token_type":"bearer","scope":"user","expires_in":3600}`), nil
	})
	if e := l.authenticate(context.Background()); e != nil {
		t.Fatal(e)
	}
	s, e := readSession(sessionPath(dir))
	if e != nil || s.Refresh != "new-refresh" {
		t.Fatal("rotation not persisted")
	}
}
func TestInstallerConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "path with spaces")
	if _, e := installLocal(dir); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "mcp-config.json"))
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(b, []byte("--enable-live-reads")) || bytes.Contains(b, []byte("allow-writes")) || bytes.Contains(b, []byte("password")) {
		t.Fatal("unsafe generated config")
	}
}
