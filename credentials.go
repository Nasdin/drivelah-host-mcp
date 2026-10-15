package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type savedCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func credentialsPath(dir string) string { return filepath.Join(dir, "credentials.enc") }
func needsSetup(dir string) bool {
	if os.Getenv("DRIVELAH_USERNAME") != "" || os.Getenv("DRIVELAH_PASSWORD") != "" {
		return false
	}
	for _, p := range []string{sessionPath(dir), credentialsPath(dir)} {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			return false
		}
	}
	return true
}
func saveCredentials(dir string, c savedCredentials) error {
	if c.Username == "" || c.Password == "" || len(c.Username) > 1024 || len(c.Password) > 4096 {
		return errors.New("invalid sign-in details")
	}
	b, e := json.Marshal(c)
	if e != nil {
		return errors.New("cannot encode sign-in")
	}
	defer clear(b)
	encrypted, e := protectSecret(b)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return errors.New("cannot create private settings folder")
	}
	f, e := os.CreateTemp(dir, ".credentials-")
	if e != nil {
		return errors.New("cannot save sign-in")
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(encrypted)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil || ce != nil {
		return errors.New("cannot save encrypted sign-in")
	}
	return os.Rename(f.Name(), credentialsPath(dir))
}
func readCredentials(dir string) (savedCredentials, error) {
	var c savedCredentials
	info, e := os.Stat(credentialsPath(dir))
	if e != nil {
		return c, e
	}
	if info.Size() > 65536 {
		return c, errors.New("invalid sign-in file")
	}
	b, e := os.ReadFile(credentialsPath(dir))
	if e != nil {
		return c, e
	}
	p, e := unprotectSecret(b)
	if e != nil {
		return c, e
	}
	defer clear(p)
	if json.Unmarshal(p, &c) != nil || c.Username == "" || c.Password == "" {
		return savedCredentials{}, errors.New("invalid sign-in file")
	}
	return c, nil
}
func setupCredentials(ctx context.Context, dir string) error {
	c, e := promptCredentials(ctx)
	if e != nil {
		return e
	}
	l := newLiveClient()
	l.username, l.password = c.Username, c.Password
	defer func() { l.username = ""; l.password = ""; c.Password = "" }()
	check, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if e = l.authenticate(check); e == nil {
		var who apiEnvelope
		e = l.request(check, "/v1/api/current_user/show", nil, nil, &who)
	}
	if e != nil {
		setupNotice("Sign-in was not completed. No new credentials were saved. Check your details, or use browser login for MFA/social sign-in. The service may not support password sign-in for this account.")
		return e
	}
	if e = saveCredentials(dir, c); e != nil {
		return e
	}
	// A new setup replaces an old account's session only after successful authentication.
	if e = saveSession(sessionPath(dir), SessionSecret{l.access, l.refresh, l.expires.Add(30 * time.Second)}); e != nil {
		return e
	}
	setupNotice("Sign-in saved encrypted for your Windows account. Restart your AI app if it was already connected. Future starts use your saved sign-in. Live actions remain experimental and require approval.")
	return nil
}
