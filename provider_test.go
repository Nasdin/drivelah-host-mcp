package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

const testHostID = "11111111-1111-4111-8111-111111111111"
const testGuestID = "22222222-2222-4222-8222-222222222222"
const testTxID = "33333333-3333-4333-8333-333333333333"
const testCarID = "44444444-4444-4444-8444-444444444444"
const testMessageID = "55555555-5555-4555-8555-555555555555"
const testBlockID = "66666666-6666-4666-8666-666666666666"

type providerFixture struct {
	t                                      *testing.T
	messages, blocks                       []any
	sends, notifications, creates, deletes int
	uncertain                              bool
	booked                                 bool
	plan                                   any
	planWrites                             int
	planLostResponse                       bool
	planIgnoreWrite                        bool
}

func relation(id string) any { return map[string]any{"data": map[string]string{"id": id}} }
func (f *providerFixture) reply(v any) (*http.Response, error) {
	b, _ := json.Marshal(v)
	return response(200, string(b)), nil
}
func (f *providerFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	t := f.t
	path := r.URL.Path
	if r.URL.Scheme != "https" {
		t.Fatal("non-TLS")
	}
	resource := func(id, typ string, attrs, rels map[string]any) map[string]any {
		return map[string]any{"id": id, "type": typ, "attributes": attrs, "relationships": rels}
	}
	page := func(items []any) map[string]any {
		if items == nil {
			items = []any{}
		}
		return map[string]any{"data": items, "meta": map[string]int{"page": 1, "totalPages": 1, "totalItems": len(items)}}
	}
	var payload map[string]any
	if r.Method == "POST" {
		if e := json.NewDecoder(r.Body).Decode(&payload); e != nil {
			t.Fatal(e)
		}
	}
	switch path {
	case "/v1/api/current_user/show":
		return f.reply(map[string]any{"data": resource(testHostID, "currentUser", map[string]any{"profile": map[string]any{"privateData": map[string]any{"userVerificationKey": "fixture-key"}}}, nil)})
	case "/v1/api/transactions/show":
		return f.reply(map[string]any{"data": resource(testTxID, "transaction", map[string]any{"state": "state/pick-up-confirmed", "lastTransition": "transition/confirm-pick-up-non-refundable"}, map[string]any{"provider": relation(testHostID), "customer": relation(testGuestID)})})
	case "/v1/api/messages/query":
		return f.reply(page(f.messages))
	case "/v1/api/messages/send":
		f.sends++
		if payload["transactionId"] != testTxID || r.URL.Host != "flex-api.sharetribe.com" {
			t.Fatal("wrong destination")
		}
		sent := resource(testMessageID, "message", map[string]any{"content": payload["content"], "createdAt": time.Now().UTC().Format(time.RFC3339Nano)}, map[string]any{"sender": relation(testHostID)})
		f.messages = append(f.messages, sent)
		if f.uncertain {
			return nil, errors.New("connection closed after remote commit")
		}
		return f.reply(map[string]any{"data": sent})
	case "/api/transaction-webhook":
		f.notifications++
		if payload["uvk"] != "fixture-key" || payload["transition"] != "USER_SEND_MESSAGE" || r.URL.Host != "api-prod.drivelah.sg" || r.Header.Get("Authorization") != "" {
			t.Fatal("wrong notification contract")
		}
		return f.reply(map[string]any{"ok": true})
	case "/v1/api/own_listings/show":
		plan := f.plan
		if plan == nil {
			plan = map[string]any{"timezone": "Asia/Singapore"}
		}
		return f.reply(map[string]any{"data": resource(testCarID, "ownListing", map[string]any{"title": "Fixture car", "availabilityPlan": plan}, map[string]any{"author": relation(testHostID)})})
	case listingUpdatePath:
		f.planWrites++
		if len(payload) != 2 || payload["id"] != testCarID || r.Method != "POST" || r.URL.Host != "flex-api.sharetribe.com" || r.Header.Get("Authorization") != "Bearer fixture-access" {
			t.Fatal("unexpected weekly update contract")
		}
		if !f.planIgnoreWrite {
			f.plan = payload["availabilityPlan"]
		}
		if f.planLostResponse {
			return nil, errors.New("connection closed after remote commit")
		}
		return f.reply(map[string]any{"data": resource(testCarID, "ownListing", nil, nil)})
	case "/v1/api/availability_exceptions/query":
		return f.reply(page(f.blocks))
	case "/v1/api/bookings/query":
		if f.booked {
			return f.reply(page([]any{resource("booking", "booking", map[string]any{"start": r.URL.Query().Get("start"), "end": r.URL.Query().Get("end")}, nil)}))
		}
		return f.reply(page(nil))
	case "/api/listings/" + testCarID + "/availability-exceptions":
		f.creates++
		if payload["uvk"] != "fixture-key" || payload["seats"] != float64(0) {
			t.Fatal("wrong calendar contract")
		}
		block := resource(testBlockID, "availabilityException", map[string]any{"start": payload["start"], "end": payload["end"], "seats": 0}, nil)
		f.blocks = append(f.blocks, block)
		return f.reply(map[string]any{"result": map[string]any{"data": map[string]any{"data": block}}})
	case "/v1/api/availability_exceptions/delete":
		f.deletes++
		if payload["id"] != testBlockID {
			t.Fatal("wrong deletion")
		}
		f.blocks = nil
		return f.reply(map[string]any{"data": nil})
	default:
		t.Fatal("unexpected request", path)
		return nil, nil
	}
}
func integrated(t *testing.T) (*Journal, *providerFixture) {
	a := testApp(t)
	a.Mode = "live"
	a.LiveReads = true
	l := newLiveClient()
	l.gap = 0
	l.access = "fixture-access"
	l.expires = time.Now().Add(time.Hour)
	f := &providerFixture{t: t}
	l.client.Transport = f
	a.live = l
	return &Journal{Dir: filepath.Join(a.Dir, "ledger"), Backend: &DriveBackend{App: a}}, f
}
func approveAction(t *testing.T, j *Journal, x Action) JournalRecord {
	t.Helper()
	r, e := j.Preview(context.Background(), x)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = j.Approve(context.Background(), r.ID, digest(r)); e != nil {
		t.Fatal(e)
	}
	return r
}
func TestProviderMessageFullWorkflow(t *testing.T) {
	j, f := integrated(t)
	x := messageAction()
	x.ThreadID = testTxID
	r := approveAction(t, j, x)
	r, e := j.Execute(context.Background(), r.ID, true)
	if e != nil || r.State != "done" || r.Notification != "confirmed" {
		t.Fatal(r.State, e)
	}
	if f.sends != 1 || f.notifications != 1 {
		t.Fatal("message or notification missing")
	}
	if _, e = j.Execute(context.Background(), r.ID, true); e != nil || f.sends != 1 || f.notifications != 1 {
		t.Fatal("retry duplicated side effect")
	}
}
func TestProviderMessageLostResponse(t *testing.T) {
	j, f := integrated(t)
	f.uncertain = true
	x := messageAction()
	x.ThreadID = testTxID
	r := approveAction(t, j, x)
	r, e := j.Execute(context.Background(), r.ID, true)
	if e == nil || r.State != "unknown" {
		t.Fatal(r.State, e)
	}
	r, e = j.Reconcile(context.Background(), r.ID)
	if e != nil || r.State != "done" || r.Result != testMessageID || f.sends != 1 {
		t.Fatal("reconciliation failed", e)
	}
	if r.Notification == "confirmed" {
		t.Fatal("unperformed notification claimed")
	}
}
func TestProviderFullDayBlockRoundtrip(t *testing.T) {
	j, f := integrated(t)
	zone, _ := time.LoadLocation("Asia/Singapore")
	now := time.Now().In(zone).AddDate(0, 0, 2)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	x := Action{Kind: "add_block", CarID: testCarID, Start: start, End: start.AddDate(0, 0, 1), Key: "calendar-add-001"}
	r := approveAction(t, j, x)
	r, e := j.Execute(context.Background(), r.ID, true)
	if e != nil || r.Result != testBlockID || f.creates != 1 {
		t.Fatal(e)
	}
	x.Kind = "remove_block"
	x.BlockID = testBlockID
	x.Key = "calendar-remove-001"
	r = approveAction(t, j, x)
	r, e = j.Execute(context.Background(), r.ID, true)
	if e != nil || r.State != "done" || f.deletes != 1 {
		t.Fatal(e)
	}
}
func TestProviderRejectsConflictsAndContactProcessing(t *testing.T) {
	j, f := integrated(t)
	x := messageAction()
	x.ThreadID = testTxID
	x.Body = "Email me at test@example.invalid"
	if _, e := j.Preview(context.Background(), x); e == nil {
		t.Fatal("contact moderation bypass")
	}
	zone, _ := time.LoadLocation("Asia/Singapore")
	now := time.Now().In(zone).AddDate(0, 0, 2)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	f.booked = true
	if _, e := j.Preview(context.Background(), Action{Kind: "add_block", CarID: testCarID, Start: start, End: start.AddDate(0, 0, 1), Key: "calendar-conflict"}); e == nil {
		t.Fatal("booking conflict accepted")
	}
}
