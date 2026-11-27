package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Booking struct {
	ID     string    `json:"id"`
	CarID  string    `json:"car_id"`
	Status string    `json:"status"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
}
type Thread struct {
	ID        string `json:"id"`
	BookingID string `json:"booking_id,omitempty"`
	CarID     string `json:"car_id"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
}
type Message struct {
	ID       string    `json:"id"`
	ThreadID string    `json:"thread_id"`
	Sender   string    `json:"sender"`
	Body     string    `json:"body"`
	At       time.Time `json:"at"`
}
type Block struct {
	ID    string    `json:"id"`
	CarID string    `json:"car_id"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}
type Action struct {
	Kind     string    `json:"kind"`
	ThreadID string    `json:"thread_id,omitempty"`
	Body     string    `json:"body,omitempty"`
	CarID    string    `json:"car_id,omitempty"`
	BlockID  string    `json:"block_id,omitempty"`
	Start    time.Time `json:"start,omitempty"`
	End      time.Time `json:"end,omitempty"`
	Key      string    `json:"idempotency_key"`
}
type Draft struct {
	ID          string    `json:"id"`
	Account     string    `json:"account"`
	Action      Action    `json:"action"`
	Fingerprint string    `json:"fingerprint"`
	Expires     time.Time `json:"expires"`
	State       string    `json:"state"`
	Result      string    `json:"result,omitempty"`
}
type Event struct {
	At        time.Time `json:"at"`
	DraftID   string    `json:"draft_id"`
	Operation string    `json:"operation"`
	Digest    string    `json:"digest"`
}
type State struct {
	Version  int              `json:"version"`
	Account  string           `json:"account"`
	Cars     []string         `json:"cars"`
	Bookings []Booking        `json:"bookings"`
	Threads  []Thread         `json:"threads"`
	Messages []Message        `json:"messages"`
	Blocks   []Block          `json:"blocks"`
	Drafts   map[string]Draft `json:"drafts"`
	Audit    []Event          `json:"audit"`
}
type App struct {
	Mode                string
	Dir                 string
	AllowWrites         bool
	LiveReads           bool
	AcceptanceTest      bool
	ChatCalendarListing string
	live                *LiveClient
	mu                  sync.Mutex
}

func token() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func digest(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func fingerprint(s *State) string {
	return digest(struct {
		Account string
		Cars    []string
		B       []Booking
		T       []Thread
		M       []Message
		A       []Block
	}{s.Account, s.Cars, s.Bookings, s.Threads, s.Messages, s.Blocks})
}
func seed() State {
	start, _ := time.Parse(time.RFC3339, "2030-01-10T10:00:00+08:00")
	return State{Version: 1, Account: "demo-host", Cars: []string{"demo-car"}, Bookings: []Booking{{"demo-booking", "demo-car", "confirmed", start, start.Add(24 * time.Hour)}}, Threads: []Thread{{"demo-trip", "demo-booking", "demo-car", "booking", "open"}, {"demo-enquiry", "", "demo-car", "enquiry", "open"}}, Messages: []Message{{"demo-message", "demo-trip", "guest", "Where do I pick up the car?", start.Add(-time.Hour)}, {"demo-question", "demo-enquiry", "guest", "Is the car available next weekend?", start.Add(-2 * time.Hour)}}, Blocks: []Block{}, Drafts: map[string]Draft{}, Audit: []Event{}}
}
func (a *App) transaction(fn func(*State) (any, bool, error)) (any, error) {
	if a.Mode != "demo" {
		return nil, errors.New("LIVE_BLOCKED: authenticated Drive lah workflows and API contracts have not been verified; no live request was sent")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := os.MkdirAll(a.Dir, 0700); e != nil {
		return nil, e
	}
	lock := filepath.Join(a.Dir, "lock")
	f, e := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, errors.New("state is locked; wait for the other process; after a crash remove lock only when all app processes have stopped")
	}
	f.Close()
	defer os.Remove(lock)
	path := filepath.Join(a.Dir, "state.json")
	s := seed()
	b, e := os.ReadFile(path)
	if e == nil {
		if e = json.Unmarshal(b, &s); e != nil {
			return nil, errors.New("invalid state; restore a trusted backup")
		}
		if s.Version != 1 || s.Account != "demo-host" || s.Drafts == nil {
			return nil, errors.New("state schema/account mismatch")
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	out, changed, e := fn(&s)
	if e != nil {
		return nil, e
	}
	if changed {
		if e = saveState(path, &s); e != nil {
			return nil, e
		}
	}
	return out, nil
}
func saveState(path string, s *State) error {
	b, e := json.MarshalIndent(s, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".state-")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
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
	return os.Rename(tmp, path)
}
func event(s *State, d Draft, op string) {
	s.Audit = append(s.Audit, Event{time.Now().UTC(), d.ID, op, digest(d.Action)})
}
func overlaps(a, b, c, d time.Time) bool { return a.Before(d) && c.Before(b) }
func validate(s *State, x Action) error {
	if len(x.Key) < 8 || len(x.Key) > 128 {
		return errors.New("idempotency_key must contain 8..128 characters")
	}
	switch x.Kind {
	case "send_message":
		if len(strings.TrimSpace(x.Body)) == 0 || len(x.Body) > 4000 {
			return errors.New("message must contain 1..4000 bytes")
		}
		if x.CarID != "" || x.BlockID != "" || !x.Start.IsZero() || !x.End.IsZero() {
			return errors.New("unexpected availability fields on message")
		}
		for _, t := range s.Threads {
			if t.ID == x.ThreadID {
				if t.Status != "open" {
					return errors.New("thread is closed")
				}
				if t.Kind == "enquiry" && t.BookingID == "" {
					return nil
				}
				for _, b := range s.Bookings {
					if b.ID == t.BookingID && b.CarID == t.CarID && (b.Status == "confirmed" || b.Status == "ongoing") {
						return nil
					}
				}
				return errors.New("booking is not confirmed or ongoing")
			}
		}
		return errors.New("thread not found")
	case "add_block":
		if x.ThreadID != "" || x.Body != "" || x.BlockID != "" {
			return errors.New("unexpected fields on add_block")
		}
		found := false
		for _, id := range s.Cars {
			if id == x.CarID {
				found = true
			}
		}
		if !found {
			return errors.New("car not owned by this account")
		}
		if !x.Start.After(time.Now()) || !x.End.After(x.Start) || x.End.Sub(x.Start) > 366*24*time.Hour {
			return errors.New("use future RFC3339 start/end with timezone; end must follow start by at most 366 days")
		}
		for _, b := range s.Bookings {
			if b.CarID == x.CarID && b.Status != "cancelled" && b.Status != "completed" && overlaps(x.Start, x.End, b.Start, b.End) {
				return errors.New("block conflicts with a booking")
			}
		}
		for _, b := range s.Blocks {
			if b.CarID == x.CarID && overlaps(x.Start, x.End, b.Start, b.End) {
				return errors.New("block overlaps an existing block")
			}
		}
		return nil
	case "remove_block":
		if x.ThreadID != "" || x.Body != "" || !x.Start.IsZero() || !x.End.IsZero() {
			return errors.New("unexpected fields on remove_block")
		}
		for _, b := range s.Blocks {
			if b.ID == x.BlockID && b.CarID == x.CarID {
				return nil
			}
		}
		return errors.New("block not found for this car")
	default:
		return errors.New("kind must be send_message, add_block, or remove_block")
	}
}
func (a *App) preview(x Action) (any, error) {
	return a.previewContext(context.Background(), x)
}
func (a *App) previewContext(ctx context.Context, x Action) (any, error) {
	if a.Mode == "live" {
		return a.journal().Preview(ctx, x)
	}
	return a.transaction(func(s *State) (any, bool, error) {
		for _, d := range s.Drafts {
			if d.Action.Key == x.Key {
				if digest(d.Action) != digest(x) {
					return nil, false, errors.New("idempotency key already used with different content")
				}
				return d, false, nil
			}
		}
		if e := validate(s, x); e != nil {
			return nil, false, e
		}
		d := Draft{ID: token(), Account: s.Account, Action: x, Fingerprint: fingerprint(s), Expires: time.Now().UTC().Add(15 * time.Minute), State: "draft"}
		s.Drafts[d.ID] = d
		event(s, d, "preview")
		return d, true, nil
	})
}
func (a *App) approve(id, expected string) (any, error) {
	return a.approveWithSource(id, expected, "human_approved")
}
func (a *App) approveWithSource(id, expected, source string) (any, error) {
	if a.Mode == "live" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		return a.journal().approveWithSource(ctx, id, expected, source)
	}
	return a.transaction(func(s *State) (any, bool, error) {
		d, ok := s.Drafts[id]
		if !ok {
			return nil, false, errors.New("draft not found")
		}
		if digest(d) != expected {
			return nil, false, errors.New("draft changed during review")
		}
		if d.State != "draft" {
			return nil, false, errors.New("only a draft may be approved")
		}
		if e := fresh(s, d); e != nil {
			return nil, false, e
		}
		d.State = "approved"
		s.Drafts[id] = d
		event(s, d, source)
		return d, true, nil
	})
}
func fresh(s *State, d Draft) error {
	if time.Now().After(d.Expires) {
		return errors.New("draft expired; create a new preview with a new key")
	}
	if s.Account != d.Account || fingerprint(s) != d.Fingerprint {
		return errors.New("account or booking/message/availability state changed; preview again")
	}
	return validate(s, d.Action)
}
func (a *App) execute(id string) (any, error) {
	return a.executeContext(context.Background(), id)
}
func (a *App) executeContext(ctx context.Context, id string) (any, error) {
	if a.Mode == "live" {
		if !a.AcceptanceTest && !releaseLiveWrites {
			return nil, errors.New("live writes await acceptance testing; only an explicitly approved --acceptance-test operation is permitted")
		}
		return a.journal().Execute(ctx, id, a.AllowWrites)
	}
	if !a.AllowWrites {
		return nil, errors.New("writes disabled; start with --allow-writes only after reviewing the preview")
	}
	return a.transaction(func(s *State) (any, bool, error) {
		d, ok := s.Drafts[id]
		if !ok {
			return nil, false, errors.New("draft not found")
		}
		if d.State == "done" {
			return d, false, nil
		}
		if d.State != "approved" {
			return nil, false, errors.New("explicit human approval required")
		}
		if e := fresh(s, d); e != nil {
			return nil, false, e
		}
		x := d.Action
		result := token()
		switch x.Kind {
		case "send_message":
			s.Messages = append(s.Messages, Message{result, x.ThreadID, "host", x.Body, time.Now().UTC()})
		case "add_block":
			s.Blocks = append(s.Blocks, Block{result, x.CarID, x.Start, x.End})
		case "remove_block":
			for i, b := range s.Blocks {
				if b.ID == x.BlockID {
					s.Blocks = append(s.Blocks[:i], s.Blocks[i+1:]...)
					result = x.BlockID
					break
				}
			}
		}
		d.State = "done"
		d.Result = result
		s.Drafts[id] = d
		event(s, d, "demo_executed")
		return d, true, nil
	})
}

type Query struct {
	ThreadID string `json:"thread_id,omitempty"`
	CarID    string `json:"car_id,omitempty"`
	Offset   int    `json:"offset,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	Since    string `json:"since,omitempty"`
	Start    string `json:"start,omitempty"`
	End      string `json:"end,omitempty"`
}
type Page struct {
	Mode       string `json:"mode"`
	Items      []any  `json:"items"`
	Total      int    `json:"total"`
	NextOffset int    `json:"next_offset"`
	HasMore    bool   `json:"has_more"`
}

func (a *App) list(kind string, q Query) (any, error) {
	return a.listContext(context.Background(), kind, q)
}
func (a *App) listContext(ctx context.Context, kind string, q Query) (any, error) {
	if a.Mode == "live" {
		return a.liveCollection(ctx, kind, q)
	}
	return a.transaction(func(s *State) (any, bool, error) {
		if q.Offset < 0 || q.Limit < 0 || q.Limit > 100 {
			return nil, false, errors.New("offset must be >=0; limit must be 1..100")
		}
		if q.Limit == 0 {
			q.Limit = 25
		}
		since := time.Time{}
		if q.Since != "" {
			var e error
			since, e = time.Parse(time.RFC3339Nano, q.Since)
			if e != nil {
				return nil, false, errors.New("since must be RFC3339 with timezone")
			}
		}
		rows := []any{}
		switch kind {
		case "bookings":
			for _, v := range s.Bookings {
				if q.CarID == "" || q.CarID == v.CarID {
					rows = append(rows, v)
				}
			}
		case "threads", "enquiries":
			for _, v := range s.Threads {
				if (kind != "enquiries" || v.Kind == "enquiry") && (q.CarID == "" || q.CarID == v.CarID) {
					rows = append(rows, v)
				}
			}
		case "messages":
			for _, v := range s.Messages {
				if (q.ThreadID == "" || v.ThreadID == q.ThreadID) && !v.At.Before(since) {
					rows = append(rows, v)
				}
			}
		case "blocks":
			for _, v := range s.Blocks {
				if q.CarID == "" || q.CarID == v.CarID {
					rows = append(rows, v)
				}
			}
		case "audit":
			for _, v := range s.Audit {
				rows = append(rows, v)
			}
		default:
			return nil, false, fmt.Errorf("unknown collection %q", kind)
		}
		total := len(rows)
		start := q.Offset
		if start > total {
			start = total
		}
		end := start + q.Limit
		if end > total {
			end = total
		}
		return Page{a.Mode, rows[start:end], total, end, end < total}, false, nil
	})
}
func (a *App) getDraft(id string) (any, error) {
	if a.Mode == "live" {
		return a.journal().Get(id)
	}
	return a.transaction(func(s *State) (any, bool, error) {
		d, ok := s.Drafts[id]
		if !ok {
			return nil, false, errors.New("draft not found")
		}
		return d, false, nil
	})
}
