package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"time"
)

const weekdayAction = "set_weekdays_only"
const listingUpdatePath = "/v1/api/own_listings/update"
const sgTimezone = "Asia/Singapore"

type weekEntry struct {
	Day   string `json:"dayOfWeek"`
	Seats *int   `json:"seats"`
	Start string `json:"startTime"`
	End   string `json:"endTime"`
}

type weekPlan struct {
	Type    string            `json:"type"`
	Zone    string            `json:"timezone"`
	Entries []json.RawMessage `json:"entries"`
}

// Preserve exact weekday entry fields. Reject unknown plan-level fields rather
// than accidentally dropping a future provider setting when replacing the plan.
func weekdaysOnly(raw json.RawMessage) (before, after weekPlan, err error) {
	if err = decode(raw, &before); err != nil || before.Type != "availability-plan/time" || before.Zone != sgTimezone {
		err = errors.New("only a recognized Asia/Singapore time-based weekly plan is supported")
		return
	}
	after = before
	after.Entries = make([]json.RawMessage, 0, len(before.Entries))
	openWeekday := false
	for _, r := range before.Entries {
		var e weekEntry
		if json.Unmarshal(r, &e) != nil || e.Seats == nil || *e.Seats < 0 {
			err = errors.New("weekly plan entry has invalid seats")
			return
		}
		start, a := time.Parse("15:04", e.Start)
		end, b := time.Parse("15:04", e.End)
		if a != nil || b != nil || len(e.Start) != 5 || len(e.End) != 5 || (e.End != "00:00" && !end.After(start)) {
			err = errors.New("weekly plan has an invalid or overnight interval")
			return
		}
		switch e.Day {
		case "sat", "sun":
			continue
		case "mon", "tue", "wed", "thu", "fri":
			after.Entries = append(after.Entries, r)
			openWeekday = openWeekday || *e.Seats > 0
		default:
			err = errors.New("weekly plan has an unknown day")
			return
		}
	}
	if !openWeekday {
		err = errors.New("refusing to leave the listing without weekday availability")
	}
	return
}

func sameWeekPlan(a, b weekPlan) bool {
	if a.Type != b.Type || a.Zone != b.Zone || len(a.Entries) != len(b.Entries) {
		return false
	}
	keys := func(p weekPlan) []string {
		entries := make([]string, 0, len(p.Entries))
		for _, raw := range p.Entries {
			var obj map[string]json.RawMessage
			if json.Unmarshal(raw, &obj) != nil {
				return nil
			}
			entries = append(entries, digest(obj))
		}
		sort.Strings(entries)
		return entries
	}
	ak, bk := keys(a), keys(b)
	return ak != nil && bk != nil && digest(ak) == digest(bk)
}

func weekendOverlap(start, end time.Time, zone *time.Location) bool {
	s := start.In(zone)
	day := time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, zone)
	for ; day.Before(end); day = day.AddDate(0, 0, 1) {
		if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
			return true
		}
	}
	return false
}

func (b *DriveBackend) inspectWeekdays(ctx context.Context, l *LiveClient, user apiResource, x Action, ins *Inspection, ev *providerEvidence) error {
	if !uuidPattern.MatchString(x.CarID) || x.ThreadID != "" || x.Body != "" || x.BlockID != "" || !x.Start.IsZero() || !x.End.IsZero() {
		return errors.New("weekday schedule accepts only an owned listing and idempotency key")
	}
	listing, _, err := single(ctx, l, "/v1/api/own_listings/show", url.Values{"id": {x.CarID}, "include": {"author"}})
	if err != nil {
		return err
	}
	if listing.ID != x.CarID || relationID(listing, "author") != user.ID {
		return errors.New("listing ownership could not be verified")
	}
	before, after, err := weekdaysOnly(listing.Attributes["availabilityPlan"])
	if err != nil {
		return err
	}
	if sameWeekPlan(before, after) {
		return errors.New("weekly plan already excludes Saturdays and Sundays")
	}
	zone, err := time.LoadLocation(sgTimezone)
	if err != nil {
		return err
	}
	now := time.Now().In(zone)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	end := start.AddDate(0, 0, 90)
	q := url.Values{"listingId": {x.CarID}, "start": {start.UTC().Format(time.RFC3339)}, "end": {end.UTC().Format(time.RFC3339)}}
	exceptions, err := collect(ctx, l, "/v1/api/availability_exceptions/query", q)
	if err != nil {
		return err
	}
	for _, ex := range exceptions {
		es, ee := attrTime(ex, "start"), attrTime(ex, "end")
		if es.IsZero() || !ee.After(es) || seats(ex) < 0 {
			return errors.New("availability override is incomplete")
		}
		if seats(ex) > 0 && weekendOverlap(es, ee, zone) {
			return errors.New("an existing availability override opens a weekend; resolve it separately before changing the default")
		}
		ev.Exceptions = append(ev.Exceptions, safeResource(ex))
	}
	q.Del("page")
	q.Set("state", "pending,accepted")
	bookings, err := collect(ctx, l, "/v1/api/bookings/query", q)
	if err != nil {
		return err
	}
	weekendBookings := 0
	for _, booking := range bookings {
		bs, be := attrTime(booking, "start"), attrTime(booking, "end")
		if bs.IsZero() || !be.After(bs) {
			return errors.New("booking dates unavailable")
		}
		if weekendOverlap(bs, be, zone) {
			weekendBookings++
		}
		ev.Bookings = append(ev.Bookings, safeResource(booking))
	}
	ev.Listing = safeResource(listing)
	ins.Scope = "listing:" + x.CarID
	review := map[string]any{"account_id": user.ID, "listing_id": x.CarID, "listing": attrString(listing, "title"), "operation": x.Kind, "before": before, "after": after, "exceptions_checked_through_exclusive": end, "existing_weekend_bookings_unchanged": weekendBookings}
	// Use the same JSON representation as a reloaded journal record when
	// calculating the exact review digest and comparing provider snapshots.
	raw, err := json.Marshal(review)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &ins.Review)
}

func reviewedWeekdayPlan(r JournalRecord) (weekPlan, error) {
	var evidence providerEvidence
	if json.Unmarshal(r.Inspection.Evidence, &evidence) != nil {
		return weekPlan{}, errors.New("invalid original evidence")
	}
	_, after, err := weekdaysOnly(evidence.Listing.Attributes["availabilityPlan"])
	return after, err
}
