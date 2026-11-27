package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var fixtureWeek = json.RawMessage(`{"type":"availability-plan/time","timezone":"Asia/Singapore","entries":[{"dayOfWeek":"mon","seats":1,"startTime":"09:00","endTime":"12:00"},{"dayOfWeek":"mon","seats":2,"startTime":"13:00","endTime":"18:00"},{"dayOfWeek":"fri","seats":1,"startTime":"20:00","endTime":"00:00"},{"dayOfWeek":"sat","seats":1,"startTime":"00:00","endTime":"00:00"},{"dayOfWeek":"sun","seats":1,"startTime":"00:00","endTime":"00:00"}]}`)

func TestWeekdayDefaultReplacesOnlyWeekendEntries(t *testing.T) {
	before, after, err := weekdaysOnly(fixtureWeek)
	if err != nil || len(before.Entries) != 5 || len(after.Entries) != 3 {
		t.Fatal(before, after, err)
	}
	for i, raw := range after.Entries {
		if string(raw) != string(before.Entries[i]) {
			t.Fatal("weekday entry changed")
		}
	}
	if _, _, err := weekdaysOnly(json.RawMessage(strings.Replace(string(fixtureWeek), "Asia/Singapore", "Europe/London", 1))); err == nil {
		t.Fatal("unsupported timezone accepted")
	}
	if _, _, err := weekdaysOnly(json.RawMessage(strings.Replace(string(fixtureWeek), "18:00", "01:00", 1))); err == nil {
		t.Fatal("overnight interval accepted")
	}
	zone, _ := time.LoadLocation(sgTimezone)
	fri := time.Date(2030, 1, 4, 20, 0, 0, 0, zone)
	sat := fri.Add(4 * time.Hour)
	if weekendOverlap(fri, sat, zone) || !weekendOverlap(fri, sat.Add(time.Minute), zone) {
		t.Fatal("weekend boundaries are not end-exclusive")
	}
}

func TestWeekdayProviderReadbackAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		name        string
		lost, stale bool
	}{
		{name: "confirmed"},
		{name: "lost response", lost: true},
		{name: "mismatched readback", stale: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			j, f := integrated(t)
			f.plan, f.booked, f.planLostResponse, f.planIgnoreWrite = fixtureWeek, true, tc.lost, tc.stale
			x := Action{Kind: weekdayAction, CarID: testCarID, Key: "weekday-plan-123"}
			r, err := j.Preview(ctx, x)
			if err != nil || r.Inspection.Review["existing_weekend_bookings_unchanged"] != float64(1) {
				t.Fatal(r, err)
			}
			if _, err = j.approveWithSource(ctx, r.ID, digest(r), "human_chat_approved"); err != nil {
				t.Fatal(err)
			}
			r, err = j.Execute(ctx, r.ID, true)
			if tc.lost || tc.stale {
				if err == nil || r.State != "unknown" {
					t.Fatal("unverified write should be uncertain", r.State, err)
				}
				if _, err := j.Execute(ctx, r.ID, true); err == nil || f.planWrites != 1 {
					t.Fatal("uncertain write was retried")
				}
				r, err = j.Reconcile(ctx, r.ID)
				if tc.stale {
					if err == nil || r.State != "unknown" {
						t.Fatal("unexpected reconciliation")
					}
					return
				}
			}
			if err != nil || r.State != "done" || r.Result != testCarID || f.planWrites != 1 || !f.booked || f.creates != 0 || f.deletes != 0 || f.sends != 0 {
				t.Fatal("unexpected result", r.State, err)
			}
			if _, err := j.Execute(ctx, r.ID, true); err != nil || f.planWrites != 1 {
				t.Fatal("confirmed operation was not idempotent", err)
			}
		})
	}
}

func TestWeekdayProviderRejectsOpenWeekendOverrideAndStalePlan(t *testing.T) {
	ctx := context.Background()
	j, f := integrated(t)
	f.plan = fixtureWeek
	zone, _ := time.LoadLocation(sgTimezone)
	sat := time.Date(2030, 1, 5, 0, 0, 0, 0, zone)
	f.blocks = []any{map[string]any{"id": testBlockID, "type": "availabilityException", "attributes": map[string]any{
		"seats": 1, "start": sat.Format(time.RFC3339), "end": sat.Add(time.Hour).Format(time.RFC3339),
	}}}
	x := Action{Kind: weekdayAction, CarID: testCarID, Key: "weekday-override"}
	if _, err := j.Preview(ctx, x); err == nil || !strings.Contains(err.Error(), "override opens a weekend") {
		t.Fatal("positive exception not rejected", err)
	}
	f.blocks = nil
	r, err := j.Preview(ctx, x)
	if err != nil {
		t.Fatal(err)
	}
	f.plan = json.RawMessage(strings.Replace(string(fixtureWeek), "18:00", "17:00", 1))
	if _, err := j.Approve(ctx, r.ID, digest(r)); err == nil || f.planWrites != 0 {
		t.Fatal("stale preview approved")
	}
}

func TestChatApprovalIsScopedAndDoesNotDisableLiveReleaseGate(t *testing.T) {
	a := testApp(t)
	start := time.Now().AddDate(0, 0, 1)
	d := draft(t, a, Action{Kind: "add_block", CarID: "demo-car", Start: start, End: start.Add(time.Hour), Key: "chat-block-001"})
	if _, err := a.approveCalendarFromChat(d.ID, digest(d)); err == nil {
		t.Fatal("approval option enabled by default")
	}
	a.ChatCalendarListing = "different"
	if _, err := a.approveCalendarFromChat(d.ID, digest(d)); err == nil {
		t.Fatal("approval accepted for another listing")
	}
	a.ChatCalendarListing = "demo-car"
	m := draft(t, a, messageAction())
	if _, err := a.approveCalendarFromChat(m.ID, digest(m)); err == nil {
		t.Fatal("calendar option approved a guest message")
	}
	if _, err := a.approveCalendarFromChat(d.ID, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong exact preview accepted")
	}
	r, err := a.reviewCalendar(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.approveCalendarFromChat(d.ID, r.ReviewDigest); err != nil {
		t.Fatal(err)
	}
	if _, err := a.execute(d.ID); err != nil {
		t.Fatal(err)
	}
	a.Mode = "live"
	if _, err := a.execute(d.ID); err == nil || !strings.Contains(err.Error(), "await acceptance testing") {
		t.Fatal("live release gate was bypassed", err)
	}
}
