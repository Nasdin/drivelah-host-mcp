package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	bolt "go.etcd.io/bbolt"
)

func (a *App) liveCollection(ctx context.Context, kind string, q Query) (any, error) {
	if q.Limit == 0 {
		q.Limit = 25
	}
	if q.Limit < 1 || q.Limit > 100 || q.Offset < 0 || q.Offset%q.Limit != 0 {
		return nil, errors.New("live offset must be a nonnegative multiple of limit (1..100)")
	}
	if kind == "audit" {
		db, e := a.journal().open()
		if e != nil {
			return nil, e
		}
		defer db.Close()
		rows := []any{}
		total := 0
		e = db.View(func(tx *bolt.Tx) error {
			return tx.Bucket([]byte("audit")).ForEach(func(k, v []byte) error {
				if total >= q.Offset && len(rows) < q.Limit {
					var event Event
					if json.Unmarshal(v, &event) != nil {
						return errors.New("invalid audit entry")
					}
					rows = append(rows, event)
				}
				total++
				return nil
			})
		})
		return Page{"live", rows, total, q.Offset + len(rows), q.Offset+len(rows) < total}, e
	}
	request := LiveQuery{Page: q.Offset/q.Limit + 1, PerPage: q.Limit}
	switch kind {
	case "bookings", "threads", "enquiries":
		request.Resource = "transactions"
	case "messages":
		request.Resource = "messages"
		request.ID = q.ThreadID
	case "blocks":
		request.Resource = "availability"
		request.ID = q.CarID
		request.Start = q.Start
		request.End = q.End
	default:
		return nil, errors.New("unknown live collection")
	}
	since := time.Time{}
	if q.Since != "" {
		var e error
		since, e = time.Parse(time.RFC3339Nano, q.Since)
		if e != nil {
			return nil, errors.New("since must be RFC3339")
		}
	}
	raw, e := a.liveRead(ctx, request)
	if e != nil {
		return nil, e
	}
	result := raw.(map[string]any)
	items := result["items"].([]any)
	selected := []any{}
	for _, item := range items {
		b, _ := json.Marshal(item)
		var projected struct {
			ID            string                     `json:"id"`
			Attributes    map[string]json.RawMessage `json:"attributes"`
			Relationships map[string]string          `json:"relationships"`
		}
		if json.Unmarshal(b, &projected) != nil {
			return nil, errors.New("invalid projected resource")
		}
		var state, transition string
		json.Unmarshal(projected.Attributes["state"], &state)
		json.Unmarshal(projected.Attributes["lastTransition"], &transition)
		enquiry := state == "state/enquiry" || state == "enquiry" || transition == "transition/enquire"
		if kind == "enquiries" && !enquiry {
			continue
		}
		if kind == "bookings" && (enquiry || projected.Relationships["booking"] == "") {
			continue
		}
		if q.CarID != "" && request.Resource == "transactions" && projected.Relationships["listing"] != q.CarID {
			continue
		}
		if kind == "blocks" {
			var n int
			if json.Unmarshal(projected.Attributes["seats"], &n) != nil || n != 0 {
				continue
			}
		}
		if kind == "messages" && !since.IsZero() {
			var s string
			json.Unmarshal(projected.Attributes["createdAt"], &s)
			at, e := time.Parse(time.RFC3339Nano, s)
			if e != nil {
				return nil, errors.New("message timestamp unavailable")
			}
			if at.Before(since) {
				continue
			}
		}
		selected = append(selected, item)
	}
	meta, ok := result["pagination"].(map[string]any)
	if !ok {
		return nil, errors.New("pagination unavailable")
	}
	pages, ok := meta["totalPages"].(float64)
	if !ok {
		return nil, errors.New("page count unavailable")
	}
	result["items"] = selected
	result["next_offset"] = q.Offset + q.Limit
	result["has_more"] = request.Page < int(pages)
	result["pagination_note"] = "Pagination describes source pages before filtering; an empty filtered page may still have_more. Retain the same limit across pages."
	return result, nil
}
