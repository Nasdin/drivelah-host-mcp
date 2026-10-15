package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

type crashHost struct{ fakeHost }

func (f *crashHost) Perform(context.Context, JournalRecord) (ProviderResult, error) {
	os.Exit(83)
	return ProviderResult{}, nil
}
func TestJournalCrashProcess(t *testing.T) {
	if os.Getenv("DRIVELAH_CRASH_TEST") != "1" {
		return
	}
	j := &Journal{Dir: os.Getenv("DRIVELAH_CRASH_DIR"), Backend: &crashHost{fakeHost: fakeHost{account: "host", state: "initial"}}}
	_, _ = j.Execute(context.Background(), os.Getenv("DRIVELAH_CRASH_ID"), true)
	os.Exit(84)
}
func TestJournalAbruptProcessExit(t *testing.T) {
	j, f := ledger(t)
	r := approvedRecord(t, j)
	cmd := exec.Command(os.Args[0], "-test.run=^TestJournalCrashProcess$")
	cmd.Env = append(os.Environ(), "DRIVELAH_CRASH_TEST=1", "DRIVELAH_CRASH_DIR="+j.Dir, "DRIVELAH_CRASH_ID="+r.ID)
	e := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(e, &exitErr) || exitErr.ExitCode() != 83 {
		t.Fatal("crash fixture did not reach dispatch", e)
	}
	r, e = j.Get(r.ID)
	if e != nil || r.State != "in_flight" {
		t.Fatal("lost durable dispatch record", e)
	}
	if _, e = j.Execute(context.Background(), r.ID, true); e == nil || f.sends != 0 {
		t.Fatal("crashed process action retried")
	}
}
func TestApprovedQueueCannotBypassUnknown(t *testing.T) {
	j, f := ledger(t)
	first := approvedRecord(t, j)
	x := messageAction()
	x.Key = "second-approved-message"
	second, e := j.Preview(context.Background(), x)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = j.Approve(context.Background(), second.ID, digest(second)); e != nil {
		t.Fatal(e)
	}
	f.uncertain = true
	if _, e = j.Execute(context.Background(), first.ID, true); e == nil {
		t.Fatal("expected uncertainty")
	}
	if _, e = j.Execute(context.Background(), second.ID, true); e == nil || f.sends != 1 {
		t.Fatal("queued action bypassed uncertain target")
	}
}

type fakeHost struct {
	account, state string
	sends          int
	uncertain      bool
	observed       bool
}

func (f *fakeHost) Inspect(_ context.Context, x Action) (Inspection, error) {
	return Inspection{Account: f.account, Scope: x.ThreadID, Fingerprint: f.state, Review: map[string]any{"body": x.Body}}, nil
}
func (f *fakeHost) Perform(_ context.Context, r JournalRecord) (ProviderResult, error) {
	f.sends++
	if f.uncertain {
		return ProviderResult{}, errors.New("timeout after provider accepted")
	}
	return ProviderResult{ID: "provider-message", Verified: true}, nil
}
func (f *fakeHost) Reconcile(_ context.Context, r JournalRecord) (ProviderResult, error) {
	return ProviderResult{ID: "provider-message", Verified: f.observed}, nil
}
func ledger(t *testing.T) (*Journal, *fakeHost) {
	t.Helper()
	f := &fakeHost{account: "host", state: "initial"}
	return &Journal{Dir: t.TempDir(), Backend: f}, f
}
func approvedRecord(t *testing.T, j *Journal) JournalRecord {
	t.Helper()
	r, e := j.Preview(context.Background(), messageAction())
	if e != nil {
		t.Fatal(e)
	}
	r, e = j.Approve(context.Background(), r.ID, digest(r))
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestJournalUnknownNeverRetries(t *testing.T) {
	j, f := ledger(t)
	f.uncertain = true
	r := approvedRecord(t, j)
	r, e := j.Execute(context.Background(), r.ID, true)
	if e == nil || r.State != "unknown" {
		t.Fatal(r, e)
	}
	if _, e = j.Execute(context.Background(), r.ID, true); e == nil || f.sends != 1 {
		t.Fatal("retried unknown send")
	}
	x := messageAction()
	x.Key = "different-key"
	if _, e = j.Preview(context.Background(), x); e == nil {
		t.Fatal("new key bypassed unresolved action")
	}
	if _, e = j.Reconcile(context.Background(), r.ID); e == nil {
		t.Fatal("unproven outcome accepted")
	}
	f.observed = true
	r, e = j.Reconcile(context.Background(), r.ID)
	if e != nil || r.State != "done" {
		t.Fatal(r, e)
	}
	if _, e = j.Execute(context.Background(), r.ID, true); e != nil || f.sends != 1 {
		t.Fatal("duplicate after reconciliation")
	}
}
func TestJournalCrashRecovery(t *testing.T) {
	j, f := ledger(t)
	r := approvedRecord(t, j)
	db, e := j.open()
	if e != nil {
		t.Fatal(e)
	}
	r.State = "in_flight"
	r.StartedAt = time.Now()
	e = db.Update(func(tx *bolt.Tx) error { return saveRecord(tx, r, "attempt_started", time.Now()) })
	db.Close()
	if e != nil {
		t.Fatal(e)
	}
	restarted := &Journal{Dir: j.Dir, Backend: f}
	if _, e = restarted.Execute(context.Background(), r.ID, true); e == nil || f.sends != 0 {
		t.Fatal("crashed attempt retried")
	}
	f.observed = true
	if _, e = restarted.Reconcile(context.Background(), r.ID); e != nil {
		t.Fatal(e)
	}
}
func TestJournalFreshnessApprovalAndDuplicates(t *testing.T) {
	j, f := ledger(t)
	r, e := j.Preview(context.Background(), messageAction())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = j.Execute(context.Background(), r.ID, true); e == nil {
		t.Fatal("no approval")
	}
	if _, e = j.Approve(context.Background(), r.ID, "bad hash"); e == nil {
		t.Fatal("wrong preview hash")
	}
	if _, e = j.Approve(context.Background(), r.ID, digest(r)); e != nil {
		t.Fatal(e)
	}
	f.state = "changed"
	if _, e = j.Execute(context.Background(), r.ID, true); e == nil || f.sends != 0 {
		t.Fatal("stale action executed")
	}
	f.state = "initial"
	if _, e = j.Execute(context.Background(), r.ID, false); e == nil {
		t.Fatal("write optin ignored")
	}
	r, e = j.Execute(context.Background(), r.ID, true)
	if e != nil || r.State != "done" {
		t.Fatal(r, e)
	}
	if _, e = j.Execute(context.Background(), r.ID, true); e != nil || f.sends != 1 {
		t.Fatal("duplicate")
	}
}
func TestJournalExpiryAndProcessLock(t *testing.T) {
	j, _ := ledger(t)
	r := approvedRecord(t, j)
	j.Now = func() time.Time { return r.Expires.Add(time.Second) }
	if _, e := j.Execute(context.Background(), r.ID, true); e == nil {
		t.Fatal("expired")
	}
	db, e := j.open()
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = j.Get(r.ID); e == nil {
		t.Fatal("another process could open the ledger")
	}
}
