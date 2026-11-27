package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

// A backend must inspect ownership and state using fresh provider reads. It must
// never retry a mutation or treat a timeout as proof that nothing happened.
type HostBackend interface {
	Inspect(context.Context, Action) (Inspection, error)
	Perform(context.Context, JournalRecord) (ProviderResult, error)
	Reconcile(context.Context, JournalRecord) (ProviderResult, error)
}
type Inspection struct {
	Account     string          `json:"account"`
	Scope       string          `json:"scope"`
	Fingerprint string          `json:"fingerprint"`
	Review      map[string]any  `json:"review"`
	Evidence    json.RawMessage `json:"evidence"`
}
type ProviderResult struct {
	ID           string `json:"id"`
	Verified     bool   `json:"verified"`
	Notification string `json:"notification,omitempty"`
}
type JournalRecord struct {
	Draft
	Inspection   Inspection `json:"inspection"`
	CreatedAt    time.Time  `json:"created_at"`
	ApprovedAt   time.Time  `json:"approved_at,omitempty"`
	StartedAt    time.Time  `json:"started_at,omitempty"`
	CompletedAt  time.Time  `json:"completed_at,omitempty"`
	Notification string     `json:"notification,omitempty"`
}
type Journal struct {
	Dir     string
	Backend HostBackend
	Now     func() time.Time
}

func (j *Journal) now() time.Time {
	if j.Now != nil {
		return j.Now().UTC()
	}
	return time.Now().UTC()
}
func (j *Journal) open() (*bolt.DB, error) {
	if e := os.MkdirAll(j.Dir, 0700); e != nil {
		return nil, e
	}
	db, e := bolt.Open(filepath.Join(j.Dir, "operations.db"), 0600, &bolt.Options{Timeout: 2 * time.Second})
	if e != nil {
		return nil, errors.New("cannot open operation ledger; another process may be active")
	}
	e = db.Update(func(tx *bolt.Tx) error {
		for _, name := range []string{"operations", "keys", "audit"} {
			if _, e := tx.CreateBucketIfNotExists([]byte(name)); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		db.Close()
		return nil, e
	}
	return db, nil
}
func loadRecord(tx *bolt.Tx, id string) (JournalRecord, error) {
	var r JournalRecord
	b := tx.Bucket([]byte("operations")).Get([]byte(id))
	if b == nil {
		return r, errors.New("operation not found")
	}
	if e := json.Unmarshal(b, &r); e != nil {
		return r, errors.New("corrupt operation record")
	}
	return r, nil
}
func saveRecord(tx *bolt.Tx, r JournalRecord, operation string, now time.Time) error {
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	if e = tx.Bucket([]byte("operations")).Put([]byte(r.ID), b); e != nil {
		return e
	}
	audit := tx.Bucket([]byte("audit"))
	seq, e := audit.NextSequence()
	if e != nil {
		return e
	}
	key := make([]byte, 8)
	binary.BigEndian.PutUint64(key, seq)
	entry, _ := json.Marshal(Event{now, r.ID, operation, digest(r.Action)})
	return audit.Put(key, entry)
}
func (j *Journal) Get(id string) (JournalRecord, error) {
	db, e := j.open()
	if e != nil {
		return JournalRecord{}, e
	}
	defer db.Close()
	var r JournalRecord
	e = db.View(func(tx *bolt.Tx) error { var e error; r, e = loadRecord(tx, id); return e })
	return r, e
}
func (j *Journal) Preview(ctx context.Context, x Action) (JournalRecord, error) {
	var r JournalRecord
	if len(x.Key) < 8 || len(x.Key) > 128 {
		return r, errors.New("idempotency_key must contain 8..128 characters")
	}
	if j.Backend == nil {
		return r, errors.New("live backend unavailable")
	}
	inspection, e := j.Backend.Inspect(ctx, x)
	if e != nil {
		return r, e
	}
	if inspection.Account == "" || inspection.Scope == "" || inspection.Fingerprint == "" {
		return r, errors.New("incomplete provider inspection")
	}
	db, e := j.open()
	if e != nil {
		return r, e
	}
	defer db.Close()
	e = db.Update(func(tx *bolt.Tx) error {
		index := []byte(inspection.Account + "\x00" + x.Key)
		if id := tx.Bucket([]byte("keys")).Get(index); id != nil {
			var e error
			r, e = loadRecord(tx, string(id))
			if e != nil {
				return e
			}
			if digest(r.Action) != digest(x) {
				return errors.New("idempotency key already belongs to different content")
			}
			return nil
		}
		if e := tx.Bucket([]byte("operations")).ForEach(func(k, v []byte) error {
			var other JournalRecord
			if json.Unmarshal(v, &other) != nil {
				return errors.New("corrupt ledger")
			}
			if other.Account == inspection.Account && other.Inspection.Scope == inspection.Scope && (other.State == "in_flight" || other.State == "unknown") {
				return errors.New("unresolved action on this target; reconcile it before creating another")
			}
			return nil
		}); e != nil {
			return e
		}
		r = JournalRecord{Draft: Draft{ID: token(), Account: inspection.Account, Action: x, Fingerprint: inspection.Fingerprint, Expires: j.now().Add(15 * time.Minute), State: "draft"}, Inspection: inspection, CreatedAt: j.now()}
		if e := tx.Bucket([]byte("keys")).Put(index, []byte(r.ID)); e != nil {
			return e
		}
		return saveRecord(tx, r, "preview", j.now())
	})
	return r, e
}
func (j *Journal) fresh(ctx context.Context, r JournalRecord) error {
	if !j.now().Before(r.Expires) {
		return errors.New("preview expired; create a new preview")
	}
	current, e := j.Backend.Inspect(ctx, r.Action)
	if e != nil {
		return e
	}
	if current.Account != r.Account || current.Scope != r.Inspection.Scope || current.Fingerprint != r.Fingerprint || digest(current.Review) != digest(r.Inspection.Review) {
		return errors.New("provider account or target changed; create a new preview")
	}
	return nil
}
func (j *Journal) Approve(ctx context.Context, id, expected string) (JournalRecord, error) {
	return j.approveWithSource(ctx, id, expected, "human_approved")
}
func (j *Journal) approveWithSource(ctx context.Context, id, expected, source string) (JournalRecord, error) {
	db, e := j.open()
	if e != nil {
		return JournalRecord{}, e
	}
	defer db.Close()
	var r JournalRecord
	e = db.View(func(tx *bolt.Tx) error { var e error; r, e = loadRecord(tx, id); return e })
	if e != nil {
		return r, e
	}
	if digest(r) != expected {
		return r, errors.New("operation changed during review")
	}
	if r.State != "draft" {
		return r, errors.New("only draft operations can be approved")
	}
	if e = j.fresh(ctx, r); e != nil {
		return r, e
	}
	r.State = "approved"
	r.ApprovedAt = j.now()
	e = db.Update(func(tx *bolt.Tx) error { return saveRecord(tx, r, source, j.now()) })
	return r, e
}
func (j *Journal) Execute(ctx context.Context, id string, enabled bool) (JournalRecord, error) {
	if !enabled {
		return JournalRecord{}, errors.New("writes disabled")
	}
	// The process-level database file lock remains held during the bounded network
	// operation. No other process can send concurrently through this ledger.
	db, e := j.open()
	if e != nil {
		return JournalRecord{}, e
	}
	defer db.Close()
	var r JournalRecord
	e = db.View(func(tx *bolt.Tx) error { var e error; r, e = loadRecord(tx, id); return e })
	if e != nil {
		return r, e
	}
	if r.State == "done" {
		return r, nil
	}
	if r.State == "in_flight" || r.State == "unknown" {
		return r, errors.New("outcome unknown; reconcile before any further action")
	}
	if r.State != "approved" {
		return r, errors.New("explicit human approval required")
	}
	if e = db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("operations")).ForEach(func(k, v []byte) error {
			var other JournalRecord
			if json.Unmarshal(v, &other) != nil {
				return errors.New("corrupt ledger")
			}
			if other.ID != r.ID && other.Account == r.Account && other.Inspection.Scope == r.Inspection.Scope && (other.State == "in_flight" || other.State == "unknown") {
				return errors.New("another unresolved operation blocks this target")
			}
			return nil
		})
	}); e != nil {
		return r, e
	}
	if e = j.fresh(ctx, r); e != nil {
		return r, e
	}
	r.State = "in_flight"
	r.StartedAt = j.now()
	if e = db.Update(func(tx *bolt.Tx) error { return saveRecord(tx, r, "attempt_started", j.now()) }); e != nil {
		return r, e
	}
	result, sendErr := j.Backend.Perform(ctx, r)
	r.State = "unknown"
	r.Result = result.ID
	r.Notification = result.Notification
	if sendErr == nil && result.Verified && result.ID != "" {
		r.State = "done"
		r.CompletedAt = j.now()
	}
	if e = db.Update(func(tx *bolt.Tx) error { return saveRecord(tx, r, r.State, j.now()) }); e != nil {
		return r, errors.New("could not persist outcome; do not repeat the action; reconcile the in-flight record")
	}
	if r.State != "done" {
		return r, fmt.Errorf("operation %s has an unknown outcome; reconciliation required (no automatic retry)", r.ID)
	}
	return r, nil
}
func (j *Journal) Reconcile(ctx context.Context, id string) (JournalRecord, error) {
	db, e := j.open()
	if e != nil {
		return JournalRecord{}, e
	}
	defer db.Close()
	var r JournalRecord
	e = db.View(func(tx *bolt.Tx) error { var e error; r, e = loadRecord(tx, id); return e })
	if e != nil {
		return r, e
	}
	if r.State == "done" {
		return r, nil
	}
	if r.State != "unknown" && r.State != "in_flight" {
		return r, errors.New("only uncertain attempts need reconciliation")
	}
	result, e := j.Backend.Reconcile(ctx, r)
	if e != nil {
		return r, e
	}
	if !result.Verified || result.ID == "" {
		return r, errors.New("provider evidence is inconclusive; action remains blocked")
	}
	r.State = "done"
	r.Result = result.ID
	r.Notification = result.Notification
	r.CompletedAt = j.now()
	e = db.Update(func(tx *bolt.Tx) error { return saveRecord(tx, r, "reconciled", j.now()) })
	return r, e
}
