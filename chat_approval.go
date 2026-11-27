package main

import "errors"

type calendarReview struct {
	ReviewDigest string `json:"review_digest"`
	Draft        any    `json:"draft"`
}

// Chat approval is a host-side command, not an MCP capability. A trusted host
// must independently authenticate the owner and match the conversation to the
// exact draft before calling it. A digest binds the review, not user identity.
func (a *App) reviewCalendar(id string) (calendarReview, error) {
	if a.ChatCalendarListing == "" {
		return calendarReview{}, errors.New("trusted chat calendar approval is not configured")
	}
	v, err := a.getDraft(id)
	if err != nil {
		return calendarReview{}, err
	}
	var d Draft
	switch x := v.(type) {
	case Draft:
		d = x
	case JournalRecord:
		d = x.Draft
	default:
		return calendarReview{}, errors.New("unrecognized calendar draft")
	}
	if d.Action.CarID != a.ChatCalendarListing || (d.Action.Kind != "add_block" && d.Action.Kind != weekdayAction) {
		return calendarReview{}, errors.New("chat approval is limited to blocking availability for the configured listing")
	}
	return calendarReview{ReviewDigest: digest(v), Draft: v}, nil
}

func (a *App) approveCalendarFromChat(id, reviewDigest string) (any, error) {
	r, err := a.reviewCalendar(id)
	if err != nil {
		return nil, err
	}
	if r.ReviewDigest != reviewDigest {
		return nil, errors.New("exact reviewed calendar draft digest required")
	}
	// The ledger rechecks both the digest and fresh provider state under lock.
	return a.approveWithSource(id, reviewDigest, "human_chat_approved")
}
