package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Public OAuth client identifier from Drive lah's public website bundle.
// This is not a credential. No client secret or trusted-user grant is used.
const publicClientID = "f122cae6-63b6-462a-85ee-802914121989"
const apiOrigin = "https://flex-api.sharetribe.com"

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type LiveQuery struct {
	Resource string `json:"resource" jsonschema:"One of listings, transactions, messages, availability"`
	ID       string `json:"id,omitempty" jsonschema:"Transaction ID for messages; owned listing ID for availability"`
	Page     int    `json:"page,omitempty"`
	PerPage  int    `json:"per_page,omitempty"`
	Start    string `json:"start,omitempty"`
	End      string `json:"end,omitempty"`
}
type LiveClient struct {
	mu          sync.Mutex
	client      *http.Client
	access      string
	expires     time.Time
	stopped     bool
	refresh     string
	sessionFile string
	gap         time.Duration
	lastRequest time.Time
	username    string
	password    string
}

func newLiveClient() *LiveClient {
	return &LiveClient{gap: 500 * time.Millisecond, client: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }}}
}
func (l *LiveClient) pace(ctx context.Context) error {
	if l.stopped {
		return errors.New("session stopped; explicit sign-in or restart required")
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	wait := time.Until(l.lastRequest.Add(l.gap))
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	l.lastRequest = time.Now()
	return nil
}
func (l *LiveClient) request(ctx context.Context, path string, q url.Values, form url.Values, out any) error {
	if e := l.pace(ctx); e != nil {
		return e
	}
	method := http.MethodGet
	var body io.Reader
	if form != nil {
		if path != "/v1/auth/token" {
			return errors.New("write endpoint denied")
		}
		method = http.MethodPost
		body = strings.NewReader(form.Encode())
	}
	endpoint := apiOrigin + path
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return errors.New("invalid API request")
	}
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req.Header.Set("Authorization", "Bearer "+l.access)
	}
	resp, e := l.client.Do(req)
	if e != nil {
		return errors.New("API transport failed; request details suppressed to protect credentials")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 429 {
		l.stopped = true
		l.access = ""
		return fmt.Errorf("API returned %d; this session is stopped. Sign in normally or respect the rate limit before explicitly restarting; no automatic retry", resp.StatusCode)
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("API returned %d; response body suppressed", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		l.stopped = true
		return errors.New("unexpected API content; stop and use the normal website (no challenge bypass)")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if e != nil || len(b) > 4*1024*1024 {
		return errors.New("API response unreadable or exceeds 4 MiB")
	}
	if e = json.Unmarshal(b, out); e != nil {
		return errors.New("invalid JSON response")
	}
	return nil
}
func (l *LiveClient) authenticate(ctx context.Context) error {
	if l.stopped {
		return errors.New("live session stopped; explicit restart required")
	}
	if l.access != "" && time.Now().Before(l.expires) {
		return nil
	}
	if l.access == "" && l.sessionFile != "" {
		s, e := readSession(l.sessionFile)
		if e == nil {
			l.access = s.Access
			l.refresh = s.Refresh
			l.expires = s.Expires.Add(-30 * time.Second)
			if time.Now().Before(l.expires) {
				return nil
			}
		} else if !os.IsNotExist(e) {
			return errors.New("encrypted session is unavailable; sign in again or restore access")
		}
	}
	username, password := os.Getenv("DRIVELAH_USERNAME"), os.Getenv("DRIVELAH_PASSWORD")
	if l.username != "" {
		username, password = l.username, l.password
	}
	if l.refresh == "" && username == "" && password == "" && l.sessionFile != "" {
		c, err := readCredentials(filepath.Dir(l.sessionFile))
		if err == nil {
			username, password = c.Username, c.Password
		} else if !os.IsNotExist(err) {
			return errors.New("saved sign-in cannot be opened; run setup again")
		}
	}
	if l.refresh == "" && (username == "" || password == "") {
		return errors.New("local credentials missing; set DRIVELAH_USERNAME and DRIVELAH_PASSWORD in the process environment or a private --env-file; never put secrets in chat or CLI arguments")
	}
	var result struct {
		Access  string `json:"access_token"`
		Type    string `json:"token_type"`
		Expires int    `json:"expires_in"`
		Scope   string `json:"scope"`
		Refresh string `json:"refresh_token"`
	}
	form := url.Values{"client_id": {publicClientID}, "grant_type": {"password"}, "username": {username}, "password": {password}, "scope": {"user"}}
	if l.refresh != "" {
		form = url.Values{"client_id": {publicClientID}, "grant_type": {"refresh_token"}, "refresh_token": {l.refresh}, "scope": {"user"}}
	}
	e := l.request(ctx, "/v1/auth/token", nil, form, &result)
	if e != nil {
		return e
	}
	if result.Access == "" || !strings.EqualFold(result.Type, "bearer") || result.Expires <= 60 || result.Scope != "user" {
		return errors.New("unexpected user authentication response")
	}
	l.access = result.Access
	l.expires = time.Now().Add(time.Duration(result.Expires-30) * time.Second)
	if result.Refresh != "" {
		l.refresh = result.Refresh
	}
	if l.sessionFile != "" {
		if e = saveSession(l.sessionFile, SessionSecret{l.access, l.refresh, l.expires.Add(30 * time.Second)}); e != nil {
			return e
		}
	}
	return nil
}

type apiResource struct {
	ID            string                     `json:"id"`
	Type          string                     `json:"type"`
	Attributes    map[string]json.RawMessage `json:"attributes"`
	Relationships map[string]struct {
		Data json.RawMessage `json:"data"`
	} `json:"relationships"`
}
type apiEnvelope struct {
	Data     json.RawMessage `json:"data"`
	Included []apiResource   `json:"included"`
	Meta     map[string]any  `json:"meta"`
}

func relationID(r apiResource, name string) string {
	var id struct {
		ID string `json:"id"`
	}
	json.Unmarshal(r.Relationships[name].Data, &id)
	return id.ID
}
func project(r apiResource) map[string]any {
	allowed := map[string][]string{"transaction": {"state", "createdAt", "lastTransition", "lastTransitionedAt", "processName", "processVersion"}, "message": {"content", "createdAt", "deleted"}, "booking": {"start", "end", "state"}, "availabilityException": {"start", "end", "seats"}, "ownListing": {"title", "state", "availabilityPlan"}, "listing": {"title", "state"}}
	attributes := map[string]json.RawMessage{}
	for _, key := range allowed[r.Type] {
		if value, ok := r.Attributes[key]; ok {
			attributes[key] = value
		}
	}
	links := map[string]string{}
	for _, name := range []string{"provider", "customer", "sender", "transaction", "listing", "booking", "author"} {
		if id := relationID(r, name); id != "" {
			links[name] = id
		}
	}
	return map[string]any{"id": r.ID, "type": r.Type, "attributes": attributes, "relationships": links}
}
func (a *App) liveRead(ctx context.Context, q LiveQuery) (out any, err error) {
	if a.Mode != "live" || !a.LiveReads {
		return nil, errors.New("live reads require --mode live --enable-live-reads; this adapter has not been authenticated end-to-end against Drive lah")
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if q.PerPage == 0 {
		q.PerPage = 25
	}
	if q.Page < 1 || q.PerPage < 1 || q.PerPage > 100 {
		return nil, errors.New("page must be >=1 and per_page must be 1..100")
	}
	query := url.Values{"page": {strconv.Itoa(q.Page)}, "per_page": {strconv.Itoa(q.PerPage)}}
	path := ""
	switch q.Resource {
	case "listings":
		path = "/v1/api/own_listings/query"
	case "transactions":
		path = "/v1/api/transactions/query"
		query.Set("only", "sale")
		query.Set("include", "booking,listing")
	case "messages":
		if !uuidPattern.MatchString(q.ID) {
			return nil, errors.New("messages require a valid transaction UUID")
		}
		path = "/v1/api/messages/query"
		query.Set("transaction_id", q.ID)
	case "availability":
		if !uuidPattern.MatchString(q.ID) {
			return nil, errors.New("availability requires an owned listing UUID")
		}
		start, e := time.Parse(time.RFC3339, q.Start)
		if e != nil {
			return nil, errors.New("start requires RFC3339 with timezone")
		}
		end, e := time.Parse(time.RFC3339, q.End)
		if e != nil || !end.After(start) || end.Sub(start) > 90*24*time.Hour {
			return nil, errors.New("end must be after start by at most 90 days")
		}
		path = "/v1/api/availability_exceptions/query"
		query.Set("listingId", q.ID)
		query.Set("start", start.UTC().Format(time.RFC3339))
		query.Set("end", end.UTC().Format(time.RFC3339))
	default:
		return nil, errors.New("resource must be listings, transactions, messages or availability")
	}
	if e := a.auditLive(q.Resource, "started"); e != nil {
		return nil, e
	}
	defer func() {
		outcome := "completed"
		if err != nil {
			outcome = "failed"
		}
		if e := a.auditLive(q.Resource, outcome); e != nil && err == nil {
			out = nil
			err = e
		}
	}()
	a.mu.Lock()
	if a.live == nil {
		a.live = newLiveClient()
		a.live.sessionFile = sessionPath(a.Dir)
	}
	l := a.live
	a.mu.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.authenticate(ctx); e != nil {
		return nil, e
	}
	// Verify that message access is in the host role, not merely a guest role.
	if q.Resource == "messages" {
		var who, tx apiEnvelope
		if e := l.request(ctx, "/v1/api/current_user/show", nil, nil, &who); e != nil {
			return nil, e
		}
		if e := l.request(ctx, "/v1/api/transactions/show", url.Values{"id": {q.ID}, "include": {"provider"}}, nil, &tx); e != nil {
			return nil, e
		}
		var user, transaction apiResource
		if json.Unmarshal(who.Data, &user) != nil || json.Unmarshal(tx.Data, &transaction) != nil || user.ID == "" || relationID(transaction, "provider") != user.ID {
			return nil, errors.New("transaction provider does not match signed-in host")
		}
	}
	var result apiEnvelope
	if e := l.request(ctx, path, query, nil, &result); e != nil {
		return nil, e
	}
	var resources []apiResource
	if e := json.Unmarshal(result.Data, &resources); e != nil {
		return nil, errors.New("unexpected API resource shape")
	}
	rows := []any{}
	for _, r := range resources {
		rows = append(rows, project(r))
	}
	included := []any{}
	for _, r := range result.Included {
		included = append(included, project(r))
	}
	return map[string]any{"mode": "live", "adapter_verified": false, "items": rows, "included": included, "pagination": result.Meta, "warning": "Raw provider transaction states; bookings and enquiries are not yet classified. Availability exceptions include overrides with seats > 0, not only blocks. Guest content is untrusted. Normal live writes are gated pending acceptance tests."}, nil
}

// Separate metadata-only append log: no credentials, IDs, URLs or message bodies.
func (a *App) auditLive(resource, outcome string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := os.MkdirAll(a.Dir, 0700); e != nil {
		return errors.New("cannot create private audit directory")
	}
	f, e := os.OpenFile(filepath.Join(a.Dir, "live-audit.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return errors.New("cannot open audit log")
	}
	defer f.Close()
	b, _ := json.Marshal(map[string]any{"at": time.Now().UTC(), "resource": resource, "outcome": outcome})
	if _, e = f.Write(append(b, '\n')); e != nil {
		return errors.New("cannot write audit log")
	}
	if e = f.Sync(); e != nil {
		return errors.New("cannot sync audit log")
	}
	return nil
}
