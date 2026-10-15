package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}
func TestLiveAdapterReadOnlyAndProjection(t *testing.T) {
	t.Setenv("DRIVELAH_USERNAME", "test@example.invalid")
	t.Setenv("DRIVELAH_PASSWORD", "test-secret")
	a := testApp(t)
	a.Mode = "live"
	a.LiveReads = true
	l := newLiveClient()
	l.gap = 0
	a.live = l
	calls := 0
	l.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" || r.URL.Host != "flex-api.sharetribe.com" {
			t.Fatal("credentials could leave fixed origin")
		}
		switch r.URL.Path {
		case "/v1/auth/token":
			if r.Method != "POST" {
				t.Fatal(r.Method)
			}
			r.ParseForm()
			if r.Form.Get("password") != "test-secret" || r.Form.Get("scope") != "user" {
				t.Fatal("wrong authentication")
			}
			return response(200, `{"access_token":"secret-token","token_type":"bearer","scope":"user","expires_in":3600}`), nil
		case "/v1/api/transactions/query":
			if r.Method != "GET" || r.URL.Query().Get("only") != "sale" || r.Header.Get("Authorization") != "Bearer secret-token" {
				t.Fatal("unsafe request")
			}
			return response(200, `{"data":[{"id":"tx","type":"transaction","attributes":{"lastTransition":"transition/enquire","protectedData":{"secret":"must-not-escape"}}}],"meta":{"page":1,"totalPages":1}}`), nil
		default:
			t.Fatal("unexpected path", r.URL.Path)
			return nil, nil
		}
	})
	v, e := a.liveRead(context.Background(), LiveQuery{Resource: "transactions"})
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(dump(v), "must-not-escape") {
		t.Fatal("private data escaped")
	}
	if _, e = a.liveRead(context.Background(), LiveQuery{Resource: "transactions"}); e != nil {
		t.Fatal(e)
	}
	if calls != 3 {
		t.Fatal("token not cached", calls)
	}
	if _, e = a.execute("unapproved-live-action"); e == nil {
		t.Fatal("live writes must remain gated")
	}
}
func dump(v any) string { b, _ := json.Marshal(v); return string(b) }
func TestLiveStopsAfterRestriction(t *testing.T) {
	l := newLiveClient()
	l.gap = 0
	l.access = "secret"
	l.expires = time.Now().Add(time.Hour)
	n := 0
	l.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		n++
		return response(403, `{"secret":"never-print"}`), nil
	})
	var out any
	e := l.request(context.Background(), "/v1/api/transactions/query", nil, nil, &out)
	if e == nil || strings.Contains(e.Error(), "never-print") {
		t.Fatal(e)
	}
	if e = l.authenticate(context.Background()); e == nil || n != 1 {
		t.Fatal("did not stop")
	}
	if e = l.request(context.Background(), "/v1/api/messages/send", nil, map[string][]string{"content": {"x"}}, &out); e == nil {
		t.Fatal("write endpoint allowed")
	}
}
func TestHostRoleCheck(t *testing.T) {
	a := testApp(t)
	a.Mode = "live"
	a.LiveReads = true
	l := newLiveClient()
	l.gap = 0
	a.live = l
	l.access = "secret"
	l.expires = time.Now().Add(time.Hour)
	l.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/api/current_user/show":
			return response(200, `{"data":{"id":"host"}}`), nil
		case "/v1/api/transactions/show":
			return response(200, `{"data":{"id":"tx","relationships":{"provider":{"data":{"id":"somebody-else"}}}}}`), nil
		default:
			t.Fatal("accessed messages before host check")
			return nil, nil
		}
	})
	if _, e := a.liveRead(context.Background(), LiveQuery{Resource: "messages", ID: "11111111-1111-4111-8111-111111111111"}); e == nil {
		t.Fatal("wrong host accepted")
	}
}

func TestPacingCancellation(t *testing.T) {
	l := newLiveClient()
	l.lastRequest = time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := l.pace(ctx); e == nil {
		t.Fatal("ignored cancellation")
	}
}
