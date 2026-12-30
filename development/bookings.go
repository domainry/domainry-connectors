package development

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
	cal "github.com/domainry/domainry-connector-sdk/calendar"
)

const (
	calCom           = "appointment_scheduling/cal_com"
	calendly         = "appointment_scheduling/calendly"
	microsoftBooking = "appointment_scheduling/microsoft_booking"
	feishuCalendar   = "appointment_scheduling/feishu_calendar"
)

func bookingOperation(pair, op string) bool {
	switch pair {
	case calCom, microsoftBooking:
		return slices.Contains([]string{"create_booking", "list_scheduled_events", "cancel_scheduled_event", "reschedule_scheduled_event"}, op)
	case calendly:
		return slices.Contains([]string{"create_scheduling_link", "list_scheduled_events", "cancel_scheduled_event"}, op)
	case feishuCalendar:
		return slices.Contains([]string{"create_booking", "enqueue_booking", "calendar_list", "calendar_availability", "calendar_events", "calendar_event"}, op)
	}
	return false
}

type slot struct {
	Meeting   string    `json:"meeting,omitempty"`
	ID        string    `json:"id"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Title     string    `json:"title"`
	Cancelled bool      `json:"cancelled"`
}

func (b slot) native(provider string) fields {
	a, z := b.Start.Format(time.RFC3339), b.End.Format(time.RFC3339)
	switch provider {
	case calCom:
		status := "accepted"
		if b.Cancelled {
			status = "cancelled"
		}
		return fields{"uid": b.ID, "start": a, "end": z, "status": status}
	case microsoftBooking:
		return fields{"id": b.ID, "start": fields{"dateTime": a, "timeZone": "UTC"}, "end": fields{"dateTime": z, "timeZone": "UTC"}, "serviceName": b.Title}
	default:
		status := "active"
		if b.Cancelled {
			status = "canceled"
		}
		return fields{"uri": "https://capture.invalid/scheduled_events/" + b.ID, "start_time": a, "end_time": z, "status": status, "name": b.Title}
	}
}
func (s *state) reserve(b slot) error {
	if b.ID == "" || !b.End.After(b.Start) {
		return denied
	}
	if s.Slots == nil {
		s.Slots = map[string]slot{}
	}
	for id, other := range s.Slots {
		if id != b.ID && !other.Cancelled && other.Start.Before(b.End) && b.Start.Before(other.End) {
			return denied
		}
	}
	s.Slots[b.ID] = b
	return nil
}
func (s *state) booking(r sdk.CallRequest, in fields) (any, error) {
	op := r.OperationKey
	if strings.HasPrefix(op, "calendar_") {
		return s.slotCalendar(r)
	}
	if op == "create_scheduling_link" {
		if textField(in, "owner") == "" || in["owner_type"] != "EventType" {
			return nil, denied
		}
		key := s.id("link")
		s.collection("links")[key] = fields{"owner": in["owner"]}
		return fields{"resource": fields{"booking_url": "https://capture.invalid/schedule/" + key, "owner": in["owner"], "owner_type": "EventType"}}, nil
	}
	if op == "list_scheduled_events" {
		for key := range in {
			if key != "user" && key != "organization" && key != "status" && key != "bookingUid" {
				return nil, denied
			}
		}
		rows := []fields{}
		for _, k := range slices.Sorted(maps.Keys(s.Slots)) {
			b := s.Slots[k]
			if b.Cancelled && s.Pair == microsoftBooking {
				continue
			}
			item := b.native(s.Pair)
			if in["status"] != nil && item["status"] != in["status"] || in["bookingUid"] != nil && in["bookingUid"] != k {
				continue
			}
			rows = append(rows, item)
		}
		switch s.Pair {
		case calCom:
			return fields{"status": "success", "data": rows}, nil
		case calendly:
			return fields{"collection": rows}, nil
		default:
			return fields{"value": rows}, nil
		}
	}
	id := textField(in, "booking_uid")
	if id == "" {
		id = textField(in, "event_uuid")
	}
	current, exists := s.Slots[id]
	if op == "cancel_scheduled_event" {
		if !exists || current.Cancelled {
			return nil, denied
		}
		current.Cancelled = true
		s.Slots[id] = current
		switch s.Pair {
		case calCom:
			return fields{"data": current.native(s.Pair), "status": "success"}, nil
		case calendly:
			return fields{"resource": fields{"reason": in["reason"], "created_at": time.Unix(s.Clock, 0).UTC()}}, nil
		default:
			return fields{}, nil
		}
	}
	a, err := time.Parse(time.RFC3339, textField(in, "start"))
	if err != nil {
		return nil, denied
	}
	if op == "reschedule_scheduled_event" {
		if !exists || current.Cancelled {
			return nil, denied
		}
	} else {
		id = s.id("booking")
	}
	var z time.Time
	title := current.Title
	switch s.Pair {
	case calCom:
		if !strings.HasSuffix(textField(in, "start"), "Z") {
			return nil, denied
		}
		if exists {
			z = a.Add(current.End.Sub(current.Start))
		} else {
			attendee := objectField(in, "attendee")
			if textField(attendee, "name") == "" || textField(attendee, "email") == "" || textField(attendee, "timeZone") == "" || minor(in, "eventTypeId") == 0 && textField(in, "eventTypeSlug") == "" {
				return nil, denied
			}
			minutes := minor(in, "lengthInMinutes")
			if minutes == 0 {
				minutes = 30
			}
			if minutes > 1440 {
				return nil, denied
			}
			z = a.Add(time.Duration(minutes) * time.Minute)
		}
	default:
		z, err = time.Parse(time.RFC3339, textField(in, "end"))
		if err != nil {
			return nil, denied
		}
		if !exists {
			title = textField(in, "serviceName")
			if title == "" {
				title = textField(in, "summary")
			}
		}
	}
	b := slot{ID: id, Start: a.UTC(), End: z.UTC(), Title: title}
	if err := s.reserve(b); err != nil {
		return nil, err
	}
	switch s.Pair {
	case calCom:
		return fields{"status": "success", "data": b.native(s.Pair)}, nil
	case feishuCalendar:
		people, _ := in["attendees"].([]any)
		if person := objectField(in, "attendee"); person != nil {
			people = append(people, person)
		}
		if len(people) == 0 || op == "enqueue_booking" && len(objectField(in, "metadata")) == 0 {
			return nil, denied
		}
		for _, p := range people {
			v, _ := p.(fields)
			if textField(v, "email") == "" && textField(v, "user_id") == "" {
				return nil, denied
			}
		}
		b.Meeting = fmt.Sprintf("%09d", s.Sequence+100000000)
		s.Slots[id] = b
		return fields{"event_id": id, "join_url": "https://capture.invalid/meeting/" + b.Meeting, "attendees": people, "provider": "feishu_calendar"}, nil
	default:
		return b.native(s.Pair), nil
	}
}

func (s *state) slotCalendar(r sdk.CallRequest) (any, error) {
	events := []cal.Event{}
	for _, k := range slices.Sorted(maps.Keys(s.Slots)) {
		b := s.Slots[k]
		if b.Cancelled {
			continue
		}
		event := cal.Event{ID: b.ID, CalendarID: "primary", Title: b.Title, Start: cal.Moment{DateTime: b.Start.Format(time.RFC3339), TimeZone: "UTC"}, End: cal.Moment{DateTime: b.End.Format(time.RFC3339), TimeZone: "UTC"}}
		if event.Validate() != nil {
			return nil, denied
		}
		events = append(events, event)
	}
	switch r.OperationKey {
	case "calendar_list":
		var q cal.PageRequest
		if json.Unmarshal(r.Payload, &q) != nil || q.Validate() != nil || q.Cursor != "" {
			return nil, denied
		}
		return cal.CalendarsPage{Items: []cal.Calendar{{ID: "primary", Name: "Primary", TimeZone: "UTC", Primary: true}}, Complete: true}, nil
	case "calendar_event":
		var q cal.EventRequest
		if json.Unmarshal(r.Payload, &q) != nil || q.Validate() != nil || q.CalendarID != "primary" {
			return nil, denied
		}
		for _, e := range events {
			if e.ID == q.EventID {
				return e, nil
			}
		}
	case "calendar_events":
		var q cal.EventsRequest
		if json.Unmarshal(r.Payload, &q) != nil || q.Validate() != nil || q.Cursor != "" || q.CalendarID != "primary" {
			return nil, denied
		}
		a, z, _ := q.Window.Instants()
		page := cal.EventsPage{Items: []cal.Event{}, Complete: true, TimeZone: q.TimeZone}
		for _, e := range events {
			b := s.Slots[e.ID]
			if b.Start.Before(z) && a.Before(b.End) {
				page.Items = append(page.Items, e)
			}
		}
		if q.Limit > 0 && len(page.Items) > q.Limit {
			return nil, denied
		}
		return page, nil
	case "calendar_availability":
		var q cal.AvailabilityRequest
		if json.Unmarshal(r.Payload, &q) != nil || q.Validate() != nil || !slices.Equal(q.CalendarIDs, []string{"primary"}) {
			return nil, denied
		}
		a, z, _ := q.Window.Instants()
		busy := cal.CalendarBusy{CalendarID: "primary", Complete: true, Busy: []cal.Window{}}
		for _, e := range events {
			b := s.Slots[e.ID]
			if b.Start.Before(z) && a.Before(b.End) {
				busy.Busy = append(busy.Busy, cal.Window{Start: e.Start.DateTime, End: e.End.DateTime})
			}
		}
		return cal.ResolveAvailability(q, []cal.CalendarBusy{busy})
	}
	return nil, denied
}
