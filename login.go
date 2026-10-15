package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// BrowserLogin opens an isolated, visible browser for human sign-in. It observes
// only successful token responses from the fixed provider authentication URL;
// it never reads password fields, solves challenges, or exports browser storage.
func BrowserLogin(parent context.Context, dir string) (map[string]any, error) {
	if _, e := protectSecret([]byte("storage-check")); e != nil {
		return nil, e
	}
	parent, cancelTimeout := context.WithTimeout(parent, 15*time.Minute)
	defer cancelTimeout()
	// The allocator creates and removes its own temporary browser profile.
	opts := []chromedp.ExecAllocatorOption{chromedp.Flag("headless", false), chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck, chromedp.Flag("remote-debugging-address", "127.0.0.1")}
	if browser := os.Getenv("DRIVELAH_BROWSER_PATH"); browser != "" {
		info, err := os.Stat(browser)
		if err != nil || info.IsDir() {
			return nil, errors.New("DRIVELAH_BROWSER_PATH must point to an installed Chrome, Chromium or Edge executable")
		}
		opts = append(opts, chromedp.ExecPath(browser))
	}
	alloc, cancelAlloc := chromedp.NewExecAllocator(parent, opts...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(alloc, chromedp.WithLogf(func(string, ...any) {}), chromedp.WithErrorf(func(string, ...any) {}))
	defer cancel()
	sessions := make(chan SessionSecret, 1)
	pending := map[network.RequestID]bool{}
	var mu sync.Mutex
	chromedp.ListenTarget(ctx, func(ev any) {
		switch ev := ev.(type) {
		case *network.EventResponseReceived:
			u, e := url.Parse(ev.Response.URL)
			if e == nil && u.Scheme == "https" && u.Host == "flex-api.sharetribe.com" && u.Path == "/v1/auth/token" && ev.Response.Status == 200 {
				mu.Lock()
				pending[ev.RequestID] = true
				mu.Unlock()
			}
		case *network.EventLoadingFinished:
			mu.Lock()
			match := pending[ev.RequestID]
			delete(pending, ev.RequestID)
			mu.Unlock()
			if !match {
				return
			}
			go func(id network.RequestID) {
				target := chromedp.FromContext(ctx)
				if target == nil || target.Target == nil {
					return
				}
				b, e := network.GetResponseBody(id).Do(cdp.WithExecutor(ctx, target.Target))
				if e != nil {
					return
				}
				defer clear(b)
				var token struct {
					Access  string `json:"access_token"`
					Refresh string `json:"refresh_token"`
					Expires int    `json:"expires_in"`
					Scope   string `json:"scope"`
					Type    string `json:"token_type"`
				}
				if json.Unmarshal(b, &token) != nil || token.Scope != "user" || token.Type != "bearer" || token.Expires <= 60 || token.Access == "" {
					return
				}
				s := SessionSecret{token.Access, token.Refresh, time.Now().UTC().Add(time.Duration(token.Expires) * time.Second)}
				select {
				case sessions <- s:
				default:
				}
			}(ev.RequestID)
		}
	})
	fmt.Fprintln(os.Stderr, "Sign in on the official Drive lah page in the new browser. Credentials are never printed. Close the window to cancel. The app will save an encrypted session after verifying the signed-in account.")
	if e := chromedp.Run(ctx, network.Enable(), chromedp.Navigate("https://www.drivelah.sg/login")); e != nil {
		return nil, errors.New("could not open the login browser; install Chrome or set DRIVELAH_BROWSER_PATH to an installed Edge or Chromium executable")
	}
	select {
	case <-ctx.Done():
		return nil, errors.New("sign-in cancelled or timed out; no session saved")
	case s := <-sessions:
		client := newLiveClient()
		client.access = s.Access
		client.expires = s.Expires
		var who apiEnvelope
		if e := client.request(ctx, "/v1/api/current_user/show", nil, nil, &who); e != nil {
			return nil, e
		}
		var user apiResource
		if json.Unmarshal(who.Data, &user) != nil || !uuidPattern.MatchString(user.ID) {
			return nil, errors.New("could not verify signed-in account")
		}
		if e := saveSession(sessionPath(dir), s); e != nil {
			return nil, e
		}
		return map[string]any{"signed_in": true, "account_id": user.ID, "session_storage": "encrypted", "password_captured": false}, nil
	}
}
