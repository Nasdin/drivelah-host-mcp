package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const driveOrigin = "https://api-prod.drivelah.sg"

type DriveBackend struct{ App *App }

func (a *App) journal() *Journal {
	return &Journal{Dir: filepath.Join(a.Dir, "ledger"), Backend: &DriveBackend{App: a}}
}

type providerEvidence struct {
	Transaction   apiResource   `json:"transaction,omitempty"`
	Listing       apiResource   `json:"listing,omitempty"`
	MessageIDs    []string      `json:"message_ids,omitempty"`
	MessageDigest string        `json:"message_digest,omitempty"`
	Exceptions    []apiResource `json:"exceptions,omitempty"`
	Bookings      []apiResource `json:"bookings,omitempty"`
}

func (a *App) client() *LiveClient {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.live == nil {
		a.live = newLiveClient()
		a.live.sessionFile = sessionPath(a.Dir)
	}
	return a.live
}
func (b *DriveBackend) withClient(ctx context.Context, fn func(*LiveClient) error) error {
	l := b.App.client()
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.authenticate(ctx); e != nil {
		return e
	}
	return fn(l)
}
func single(ctx context.Context, l *LiveClient, path string, q url.Values) (apiResource, []apiResource, error) {
	var env apiEnvelope
	if e := l.request(ctx, path, q, nil, &env); e != nil {
		return apiResource{}, nil, e
	}
	var r apiResource
	if json.Unmarshal(env.Data, &r) != nil || r.ID == "" {
		return r, nil, errors.New("invalid provider resource")
	}
	return r, env.Included, nil
}
func collect(ctx context.Context, l *LiveClient, path string, q url.Values) ([]apiResource, error) {
	rows := []apiResource{}
	seen := map[string]bool{}
	if q == nil {
		q = url.Values{}
	}
	q.Set("per_page", "100")
	for page := 1; page <= 100; page++ {
		q.Set("page", strconv.Itoa(page))
		var env apiEnvelope
		if e := l.request(ctx, path, q, nil, &env); e != nil {
			return nil, e
		}
		var batch []apiResource
		if json.Unmarshal(env.Data, &batch) != nil {
			return nil, errors.New("invalid provider list")
		}
		for _, r := range batch {
			if r.ID == "" || seen[r.ID] {
				return nil, errors.New("provider pagination changed; restart inspection")
			}
			seen[r.ID] = true
			rows = append(rows, r)
		}
		total, ok := env.Meta["totalPages"].(float64)
		if !ok {
			return nil, errors.New("provider pagination metadata missing")
		}
		if page >= int(total) {
			sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
			return rows, nil
		}
	}
	return nil, errors.New("inspection exceeds page limit; narrow its scope")
}
func attrString(r apiResource, k string) string {
	var s string
	json.Unmarshal(r.Attributes[k], &s)
	return s
}
func attrTime(r apiResource, k string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, attrString(r, k))
	return t
}
func seats(r apiResource) int {
	var n int
	if json.Unmarshal(r.Attributes["seats"], &n) != nil {
		return -1
	}
	return n
}
func userKey(r apiResource) string {
	var p struct {
		Private struct {
			Key string `json:"userVerificationKey"`
		} `json:"privateData"`
	}
	json.Unmarshal(r.Attributes["profile"], &p)
	return p.Private.Key
}
func safeResource(r apiResource) apiResource {
	out := apiResource{ID: r.ID, Type: r.Type, Attributes: map[string]json.RawMessage{}, Relationships: r.Relationships}
	for _, key := range []string{"state", "processName", "processVersion", "lastTransition", "lastTransitionedAt", "start", "end", "seats", "title", "availabilityPlan"} {
		if v, ok := r.Attributes[key]; ok {
			out.Attributes[key] = v
		}
	}
	return out
}
func supportedMessageState(r apiResource) bool {
	state := strings.TrimPrefix(attrString(r, "state"), "state/")
	switch state {
	case "enquiry", "accepted-refundable", "accepted-non-refundable", "accepted-after-one-hour", "pick-up-requested-refundable", "pick-up-requested-non-refundable", "pick-up-confirmed", "drop-off-requested":
		return true
	}
	if state != "" {
		return false
	}
	switch attrString(r, "lastTransition") {
	case "transition/enquire", "transition/accept", "transition/confirm-payment-instant", "transition/confirm-pick-up-after-accepted", "transition/confirm-pick-up-non-refundable", "transition/confirm-pick-up-refundable":
		return true
	}
	return false
}

// Reject messages that might trigger the site's contact-detail masking or
// moderation workflow. Those must be sent through the website until supported.
var contactPattern = regexp.MustCompile(`(?i)(@|https?://|www\.|[a-z0-9-]+\.[a-z]{2,}|(?:\d[\s()+.-]*){7,}|\b(?:book offline|book direct|directly book|direct book|whatsapp|telegram|dm|signal|email|mail|gmail|yahoo|hotmail|outlook|watsapp|whatsap|wtsp|wtsap)\b)`)

func (b *DriveBackend) Inspect(ctx context.Context, x Action) (inspection Inspection, err error) {
	if !b.App.LiveReads {
		return inspection, errors.New("live reads must be enabled")
	}
	if len(x.Key) < 8 || len(x.Key) > 128 {
		return inspection, errors.New("invalid idempotency key")
	}
	err = b.withClient(ctx, func(l *LiveClient) error {
		user, _, e := single(ctx, l, "/v1/api/current_user/show", nil)
		if e != nil {
			return e
		}
		inspection.Account = user.ID
		var evidence providerEvidence
		switch x.Kind {
		case "send_message":
			if !uuidPattern.MatchString(x.ThreadID) || strings.TrimSpace(x.Body) == "" || len(x.Body) > 4000 {
				return errors.New("valid transaction ID and a 1..4000-byte message are required")
			}
			if contactPattern.MatchString(x.Body) {
				return errors.New("message may trigger website contact-detail processing; use the normal website for this message")
			}
			if x.CarID != "" || x.BlockID != "" || !x.Start.IsZero() || !x.End.IsZero() {
				return errors.New("message action contains unrelated fields")
			}
			tx, _, e := single(ctx, l, "/v1/api/transactions/show", url.Values{"id": {x.ThreadID}, "include": {"provider,customer,listing,booking"}})
			if e != nil {
				return e
			}
			if relationID(tx, "provider") != user.ID {
				return errors.New("signed-in account is not this transaction's host")
			}
			if !supportedMessageState(tx) {
				return errors.New("unsupported or inactive booking state; use the website")
			}
			messages, e := collect(ctx, l, "/v1/api/messages/query", url.Values{"transaction_id": {x.ThreadID}})
			if e != nil {
				return e
			}
			evidence.Transaction = safeResource(tx)
			evidence.MessageDigest = digest(messages)
			for _, m := range messages {
				evidence.MessageIDs = append(evidence.MessageIDs, m.ID)
			}
			inspection.Scope = "thread:" + x.ThreadID
			inspection.Review = map[string]any{"account_id": user.ID, "transaction_id": tx.ID, "recipient_id": relationID(tx, "customer"), "message": x.Body, "state": attrString(tx, "state"), "last_transition": attrString(tx, "lastTransition")}
		case weekdayAction:
			if e = b.inspectWeekdays(ctx, l, user, x, &inspection, &evidence); e != nil {
				return e
			}
		case "add_block", "remove_block":
			if !uuidPattern.MatchString(x.CarID) || x.ThreadID != "" || x.Body != "" {
				return errors.New("valid owned listing ID required; unrelated message fields are rejected")
			}
			if x.Kind == "add_block" && x.BlockID != "" {
				return errors.New("add_block cannot supply a block ID")
			}
			if x.Kind == "remove_block" && !uuidPattern.MatchString(x.BlockID) {
				return errors.New("remove_block requires the exact exception UUID")
			}
			listing, _, e := single(ctx, l, "/v1/api/own_listings/show", url.Values{"id": {x.CarID}, "include": {"author"}})
			if e != nil {
				return e
			}
			if relationID(listing, "author") != user.ID {
				return errors.New("listing ownership could not be verified")
			}
			var plan struct {
				Timezone string `json:"timezone"`
				TimeZone string `json:"timeZone"`
			}
			json.Unmarshal(listing.Attributes["availabilityPlan"], &plan)
			if plan.Timezone == "" {
				plan.Timezone = plan.TimeZone
			}
			if plan.Timezone != "Asia/Singapore" {
				return errors.New("only verified Asia/Singapore listing calendars are supported")
			}
			zone, _ := time.LoadLocation(plan.Timezone)
			start, end := x.Start.In(zone), x.End.In(zone)
			if !x.Start.After(time.Now()) || start.Hour() != 0 || start.Minute() != 0 || start.Second() != 0 || start.Nanosecond() != 0 || !start.AddDate(0, 0, 1).Equal(end) {
				return errors.New("live blocks currently require exactly one future full calendar day in Asia/Singapore")
			}
			q := url.Values{"listingId": {x.CarID}, "start": {x.Start.UTC().Format(time.RFC3339)}, "end": {x.End.UTC().Format(time.RFC3339)}}
			exceptions, e := collect(ctx, l, "/v1/api/availability_exceptions/query", q)
			if e != nil {
				return e
			}
			q.Del("page")
			q.Set("state", "pending,accepted")
			bookings, e := collect(ctx, l, "/v1/api/bookings/query", q)
			if e != nil {
				return e
			}
			for _, booking := range bookings {
				if attrTime(booking, "start").IsZero() || attrTime(booking, "end").IsZero() {
					return errors.New("booking dates unavailable; refusing calendar mutation")
				}
				if overlaps(x.Start, x.End, attrTime(booking, "start"), attrTime(booking, "end")) {
					return errors.New("requested calendar day overlaps a pending or accepted booking")
				}
			}
			found := false
			for _, ex := range exceptions {
				if attrTime(ex, "start").IsZero() || attrTime(ex, "end").IsZero() || seats(ex) < 0 {
					return errors.New("availability override is incomplete; refusing calendar mutation")
				}
				if x.Kind == "add_block" && overlaps(x.Start, x.End, attrTime(ex, "start"), attrTime(ex, "end")) {
					return errors.New("existing override overlaps requested block; it will not be overwritten")
				}
				if x.Kind == "remove_block" && ex.ID == x.BlockID && seats(ex) == 0 && attrTime(ex, "start").Equal(x.Start) && attrTime(ex, "end").Equal(x.End) {
					found = true
				}
				evidence.Exceptions = append(evidence.Exceptions, safeResource(ex))
			}
			if x.Kind == "remove_block" && !found {
				return errors.New("exact blocking exception and date range not found")
			}
			evidence.Listing = safeResource(listing)
			for _, r := range bookings {
				evidence.Bookings = append(evidence.Bookings, safeResource(r))
			}
			inspection.Scope = "listing:" + x.CarID
			inspection.Review = map[string]any{"account_id": user.ID, "listing_id": x.CarID, "listing": attrString(listing, "title"), "operation": x.Kind, "exception_id": x.BlockID, "start": x.Start, "end_exclusive": x.End, "timezone": plan.Timezone}
		default:
			return errors.New("unsupported live action")
		}
		inspection.Evidence, _ = json.Marshal(evidence)
		inspection.Fingerprint = digest(evidence)
		return nil
	})
	return inspection, err
}
func (l *LiveClient) mutate(ctx context.Context, origin, path string, payload any, out any) error {
	allowed := origin == apiOrigin && (path == "/v1/api/messages/send" || path == "/v1/api/availability_exceptions/delete" || path == listingUpdatePath)
	if origin == driveOrigin && (path == "/api/transaction-webhook" || regexp.MustCompile(`^/api/listings/[0-9a-f-]{36}/availability-exceptions$`).MatchString(path)) {
		allowed = true
	}
	if !allowed {
		return errors.New("mutation destination denied")
	}
	if e := l.pace(ctx); e != nil {
		return e
	}
	if l.stopped {
		return errors.New("session stopped")
	}
	body, e := json.Marshal(payload)
	if e != nil {
		return errors.New("invalid mutation payload")
	}
	defer clear(body)
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, origin+path, bytes.NewReader(body))
	if e != nil {
		return errors.New("invalid mutation")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if origin == apiOrigin {
		req.Header.Set("Authorization", "Bearer "+l.access)
	}
	response, e := l.client.Do(req)
	if e != nil {
		return errors.New("mutation response unavailable; outcome is uncertain")
	}
	defer response.Body.Close()
	if response.StatusCode == 401 || response.StatusCode == 403 || response.StatusCode == 429 {
		l.stopped = true
		l.access = ""
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return errors.New("mutation was not confirmed; reconcile before retrying")
	}
	if out == nil {
		return nil
	}
	if !strings.Contains(response.Header.Get("Content-Type"), "application/json") {
		return errors.New("unexpected mutation response")
	}
	data, e := io.ReadAll(io.LimitReader(response.Body, 4*1024*1024+1))
	if e != nil || len(data) > 4*1024*1024 || json.Unmarshal(data, out) != nil {
		return errors.New("mutation result could not be decoded")
	}
	return nil
}
func (b *DriveBackend) Perform(ctx context.Context, r JournalRecord) (result ProviderResult, err error) {
	err = b.withClient(ctx, func(l *LiveClient) error {
		user, _, e := single(ctx, l, "/v1/api/current_user/show", nil)
		if e != nil {
			return e
		}
		if user.ID != r.Account {
			return errors.New("account changed")
		}
		x := r.Action
		key := userKey(user)
		switch x.Kind {
		case "send_message":
			if key == "" {
				return errors.New("required Drive lah notification credential missing")
			}
			var env apiEnvelope
			if e = l.mutate(ctx, apiOrigin, "/v1/api/messages/send", map[string]any{"transactionId": x.ThreadID, "content": x.Body}, &env); e != nil {
				return e
			}
			var sent apiResource
			if json.Unmarshal(env.Data, &sent) != nil || !uuidPattern.MatchString(sent.ID) {
				return errors.New("message result missing")
			}
			result.ID = sent.ID
			e = l.mutate(ctx, driveOrigin, "/api/transaction-webhook", map[string]any{"userId": user.ID, "transactionId": x.ThreadID, "transition": "USER_SEND_MESSAGE", "uvk": key, "metadata": map[string]any{}}, nil)
			result.Notification = "confirmed"
			if e != nil {
				result.Notification = "unknown; do not resend the message"
			}
		case weekdayAction:
			plan, e := reviewedWeekdayPlan(r)
			if e != nil {
				return e
			}
			var response apiEnvelope
			if e = l.mutate(ctx, apiOrigin, listingUpdatePath, map[string]any{"id": x.CarID, "availabilityPlan": plan}, &response); e != nil {
				return e
			}
			var changed apiResource
			if json.Unmarshal(response.Data, &changed) != nil || changed.ID != x.CarID {
				return errors.New("listing update result did not confirm the requested listing")
			}
			result.ID = changed.ID
		case "add_block":
			if key == "" {
				return errors.New("required Drive lah calendar credential missing")
			}
			var response struct {
				Result struct {
					Data apiEnvelope `json:"data"`
				} `json:"result"`
			}
			if e = l.mutate(ctx, driveOrigin, "/api/listings/"+x.CarID+"/availability-exceptions", map[string]any{"start": x.Start.UTC(), "end": x.End.UTC(), "seats": 0, "uvk": key}, &response); e != nil {
				return e
			}
			var created apiResource
			if json.Unmarshal(response.Result.Data.Data, &created) != nil || !uuidPattern.MatchString(created.ID) {
				return errors.New("block result missing")
			}
			result.ID = created.ID
		case "remove_block":
			if e = l.mutate(ctx, apiOrigin, "/v1/api/availability_exceptions/delete", map[string]any{"id": x.BlockID}, nil); e != nil {
				return e
			}
			result.ID = x.BlockID
		default:
			return errors.New("unsupported live action")
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	confirmed, e := b.Reconcile(ctx, r)
	if e != nil {
		return result, e
	}
	if result.ID != confirmed.ID {
		return result, errors.New("provider result does not match read-back")
	}
	result.Verified = confirmed.Verified
	return result, nil
}
func (b *DriveBackend) Reconcile(ctx context.Context, r JournalRecord) (result ProviderResult, err error) {
	var evidence providerEvidence
	if json.Unmarshal(r.Inspection.Evidence, &evidence) != nil {
		return result, errors.New("invalid original evidence")
	}
	err = b.withClient(ctx, func(l *LiveClient) error {
		user, _, e := single(ctx, l, "/v1/api/current_user/show", nil)
		if e != nil {
			return e
		}
		if user.ID != r.Account {
			return errors.New("account changed")
		}
		x := r.Action
		if x.Kind == "send_message" {
			tx, _, e := single(ctx, l, "/v1/api/transactions/show", url.Values{"id": {x.ThreadID}, "include": {"provider"}})
			if e != nil {
				return e
			}
			if relationID(tx, "provider") != user.ID {
				return errors.New("host role changed")
			}
			messages, e := collect(ctx, l, "/v1/api/messages/query", url.Values{"transaction_id": {x.ThreadID}})
			if e != nil {
				return e
			}
			baseline := map[string]bool{}
			for _, id := range evidence.MessageIDs {
				baseline[id] = true
			}
			matches := []string{}
			for _, m := range messages {
				if !baseline[m.ID] && relationID(m, "sender") == user.ID && attrString(m, "content") == x.Body && !attrTime(m, "createdAt").Before(r.StartedAt.Add(-5*time.Second)) {
					matches = append(matches, m.ID)
				}
			}
			if len(matches) != 1 {
				return errors.New("message outcome remains ambiguous")
			}
			result = ProviderResult{ID: matches[0], Verified: true, Notification: "unknown after reconciliation; do not resend"}
			return nil
		}
		listing, _, e := single(ctx, l, "/v1/api/own_listings/show", url.Values{"id": {x.CarID}, "include": {"author"}})
		if e != nil {
			return e
		}
		if listing.ID != x.CarID || relationID(listing, "author") != user.ID {
			return errors.New("listing ownership changed")
		}
		if x.Kind == weekdayAction {
			want, e := reviewedWeekdayPlan(r)
			if e != nil {
				return e
			}
			got, _, e := weekdaysOnly(listing.Attributes["availabilityPlan"])
			if e != nil || !sameWeekPlan(got, want) {
				return errors.New("weekday schedule readback does not match the approved plan")
			}
			result = ProviderResult{ID: x.CarID, Verified: true}
			return nil
		}
		exceptions, e := collect(ctx, l, "/v1/api/availability_exceptions/query", url.Values{"listingId": {x.CarID}, "start": {x.Start.UTC().Format(time.RFC3339)}, "end": {x.End.UTC().Format(time.RFC3339)}})
		if e != nil {
			return e
		}
		if x.Kind == "remove_block" {
			for _, ex := range exceptions {
				if ex.ID == x.BlockID {
					return errors.New("block is still present")
				}
			}
			result = ProviderResult{ID: x.BlockID, Verified: true}
			return nil
		}
		matches := []string{}
		for _, ex := range exceptions {
			if seats(ex) == 0 && attrTime(ex, "start").Equal(x.Start) && attrTime(ex, "end").Equal(x.End) {
				matches = append(matches, ex.ID)
			}
		}
		if len(matches) != 1 {
			return errors.New("block outcome remains ambiguous")
		}
		result = ProviderResult{ID: matches[0], Verified: true}
		return nil
	})
	return result, err
}
