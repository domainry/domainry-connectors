package development

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

const (
	googleCalendar = "appointment_scheduling/google_calendar"
	workspace      = "google_workspace/google"
	loopback       = "http://127.0.0.1"
)

var calendarOps = map[string]bool{
	"create_booking": true, "enqueue_booking": true, "list_scheduled_events": true, "reschedule_scheduled_event": true, "cancel_scheduled_event": true, "watch_scheduled_events": true,
	"calendar_list": true, "calendar_events": true, "calendar_availability": true, "calendar_event": true, "calendar_event_inspect": true, "calendar_event_create": true, "calendar_event_update": true,
}

type entry map[string]any

func reply(code int, data any) (sdk.HTTPResponse, error) {
	raw, err := json.Marshal(data)
	return sdk.HTTPResponse{StatusCode: code, Body: raw}, err
}
func asTime(v any) (time.Time, error) {
	m, _ := v.(map[string]any)
	if date, ok := m["date"].(string); ok && date != "" {
		return time.Parse(time.DateOnly, date)
	}
	t, _ := m["dateTime"].(string)
	return time.Parse(time.RFC3339, t)
}
func eventRange(e entry) (time.Time, time.Time, error) {
	a, err := asTime(e["start"])
	if err != nil {
		return a, a, err
	}
	b, err := asTime(e["end"])
	if err != nil || !a.Before(b) {
		return a, b, denied
	}
	return a, b, nil
}
func (s *state) calendar(id string) map[string]entry {
	if s.Calendars == nil {
		s.Calendars = map[string]map[string]entry{}
	}
	if s.Calendars[id] == nil {
		s.Calendars[id] = map[string]entry{}
	}
	return s.Calendars[id]
}
func (w *wire) googleRequest(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Host != "127.0.0.1" || u.Scheme != "http" {
		return sdk.HTTPResponse{}, denied
	}
	s := w.state
	w.observed = true
	var body map[string]any
	if len(r.Body) > 0 && json.Unmarshal(r.Body, &body) != nil {
		return sdk.HTTPResponse{}, denied
	}
	if strings.HasPrefix(u.Path, "/gmail/v1/users/me/") {
		return w.gmail(u, body)
	}
	switch u.Path {
	case "/calendar/v3/users/me/calendarList":
		s.calendar("primary")
		items := []entry{}
		for _, id := range slices.Sorted(maps.Keys(s.Calendars)) {
			items = append(items, entry{"id": id, "summary": id, "timeZone": "UTC", "primary": id == "primary", "accessRole": "owner"})
		}
		return reply(200, entry{"kind": "calendar#calendarList", "items": items})
	case "/calendar/v3/freeBusy":
		return s.freeBusy(body)
	}
	path := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/calendar/v3/calendars/"), "/")
	if len(path) < 2 || len(path) > 3 || path[1] != "events" {
		return sdk.HTTPResponse{}, denied
	}
	cal, err := url.PathUnescape(path[0])
	if err != nil || cal == "" {
		return sdk.HTTPResponse{}, denied
	}
	events := s.calendar(cal)
	id := ""
	if len(path) == 3 {
		id, err = url.PathUnescape(path[2])
		if err != nil {
			return sdk.HTTPResponse{}, denied
		}
	}
	switch r.Method {
	case "GET":
		if id == "" {
			return eventPage(events, u.Query())
		}
		if events[id] == nil {
			return reply(404, entry{})
		}
		return reply(200, events[id])
	case "DELETE":
		if events[id] == nil {
			return reply(404, entry{})
		}
		delete(events, id)
		return sdk.HTTPResponse{StatusCode: 204}, nil
	case "POST":
		if id == "watch" {
			if body["id"] == nil {
				return reply(400, entry{})
			}
			return reply(200, entry{"kind": "api#channel", "id": body["id"], "resourceId": s.id("channel"), "resourceUri": origin + "/calendar", "expiration": body["expiration"]})
		}
		if id != "" {
			return sdk.HTTPResponse{}, denied
		}
		id, _ = body["id"].(string)
		if id == "" {
			id = s.id("meeting")
		}
		if events[id] != nil {
			return reply(409, entry{})
		}
	case "PATCH":
		old := events[id]
		if old == nil {
			return reply(404, entry{})
		}
		if condition := strings.Join(r.Headers["If-Match"], ""); condition != "" && condition != old["etag"] {
			return reply(412, entry{})
		}
		merged := maps.Clone(old)
		maps.Copy(merged, body)
		body = merged
	default:
		return sdk.HTTPResponse{}, denied
	}
	return s.saveCalendarEvent(events, id, body)
}
func (s *state) saveCalendarEvent(events map[string]entry, id string, body entry) (sdk.HTTPResponse, error) {
	start, end, err := eventRange(body)
	if err != nil {
		return reply(400, entry{})
	}
	// A scheduling connection models exclusive appointment slots. A workspace
	// calendar allows overlaps, as distinct events may share the same window.
	if s.Pair == googleCalendar {
		for k, e := range events {
			a, b, err := eventRange(e)
			if err != nil {
				return sdk.HTTPResponse{}, err
			}
			if k != id && start.Before(b) && a.Before(end) {
				return reply(409, entry{"error": "slot_busy"})
			}
		}
	}
	body["id"], body["kind"], body["status"] = id, "calendar#event", "confirmed"
	body["htmlLink"] = origin + "/events/" + url.PathEscape(id)
	body["updated"] = stampAt(s.Clock)
	body["etag"] = fmt.Sprintf("%q", s.id("revision"))
	body["organizer"] = entry{"self": true, "email": "owner@example.invalid"}
	if body["conferenceData"] != nil {
		body["hangoutLink"] = origin + "/meet/" + url.PathEscape(id)
	}
	events[id] = body
	return reply(200, body)
}
func eventPage(events map[string]entry, q url.Values) (sdk.HTTPResponse, error) {
	if q.Has("syncToken") || q.Has("updatedMin") {
		return reply(400, entry{"error": "unsupported_filter"})
	}
	rows := []entry{}
	for _, e := range events {
		a, b, err := eventRange(e)
		if err != nil {
			return sdk.HTTPResponse{}, err
		}
		if from, err := time.Parse(time.RFC3339, q.Get("timeMin")); err == nil && !b.After(from) {
			continue
		}
		if to, err := time.Parse(time.RFC3339, q.Get("timeMax")); err == nil && !a.Before(to) {
			continue
		}
		if term := strings.ToLower(q.Get("q")); term != "" && !strings.Contains(strings.ToLower(fmt.Sprint(e["summary"], e["description"])), term) {
			continue
		}
		rows = append(rows, e)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, _, _ := eventRange(rows[i])
		b, _, _ := eventRange(rows[j])
		if a.Equal(b) {
			return fmt.Sprint(rows[i]["id"]) < fmt.Sprint(rows[j]["id"])
		}
		return a.Before(b)
	})
	start := 0
	if q.Has("pageToken") {
		var err error
		start, err = strconv.Atoi(q.Get("pageToken"))
		if err != nil || start < 0 || start > len(rows) {
			return reply(400, entry{})
		}
	}
	n, _ := strconv.Atoi(q.Get("maxResults"))
	if n <= 0 || n > 2500 {
		n = 250
	}
	end := min(start+n, len(rows))
	page := entry{"kind": "calendar#events", "items": rows[start:end], "timeZone": "UTC"}
	if end < len(rows) {
		page["nextPageToken"] = strconv.Itoa(end)
	}
	return reply(200, page)
}

func (s *state) freeBusy(body map[string]any) (sdk.HTTPResponse, error) {
	start, e1 := time.Parse(time.RFC3339, fmt.Sprint(body["timeMin"]))
	end, e2 := time.Parse(time.RFC3339, fmt.Sprint(body["timeMax"]))
	items, ok := body["items"].([]any)
	if e1 != nil || e2 != nil || !ok {
		return reply(400, entry{})
	}
	calendars := entry{}
	for _, item := range items {
		row, _ := item.(map[string]any)
		id, _ := row["id"].(string)
		busy := []entry{}
		for _, key := range slices.Sorted(maps.Keys(s.calendar(id))) {
			e := s.calendar(id)[key]
			a, b, err := eventRange(e)
			if err != nil {
				return sdk.HTTPResponse{}, err
			}
			if !a.Before(end) || !b.After(start) || e["transparency"] == "transparent" {
				continue
			}
			if a.Before(start) {
				a = start
			}
			if b.After(end) {
				b = end
			}
			busy = append(busy, entry{"start": a.UTC().Format(time.RFC3339), "end": b.UTC().Format(time.RFC3339)})
		}
		calendars[id] = entry{"busy": busy}
	}
	return reply(200, entry{"kind": "calendar#freeBusy", "calendars": calendars, "timeMin": body["timeMin"], "timeMax": body["timeMax"]})
}
