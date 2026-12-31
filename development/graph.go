package development

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
	"github.com/domainry/domainry-connector-sdk/calendar"
)

const graph = "microsoft_365/microsoft"

// Advertise the subset of installed IANA zones required by this write.
// The production adapter still checks offsets and resolves DST folds.
func calendarZones(payload []byte) []fields {
	req, _ := readInput(payload)
	seen := map[string]bool{"UTC": true}
	zones := []fields{{"alias": "UTC"}}
	for _, k := range []string{"event", "changes"} {
		obj := objectField(req, k)
		for _, key := range []string{"start", "end"} {
			zone := textField(objectField(obj, key), "time_zone")
			if zone == "" || zone == "Local" || seen[zone] {
				continue
			}
			if _, err := time.LoadLocation(zone); err == nil {
				seen[zone] = true
				zones = append(zones, fields{"alias": zone})
			}
		}
	}
	return zones
}

// Calendar writes request outlook.timezone="UTC". Store and compare instants,
// never wall-clock strings from different zones.
func graphUTC(input fields) error {
	for _, key := range []string{"start", "end"} {
		moment := objectField(input, key)
		if moment == nil {
			continue
		}
		zone := textField(moment, "timeZone")
		raw := textField(moment, "dateTime")
		stamp, err := calendar.LocalDateTime(raw, zone)
		if err != nil {
			return denied
		}
		t, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return denied
		}
		input[key] = fields{"timeZone": "UTC", "dateTime": t.UTC().Format("2006-01-02T15:04:05.999999999")}
	}
	return nil
}

// Graph native payloads remain behind the production SDK adapter.
func (w *wire) graphRequest(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Host != "127.0.0.1" {
		return sdk.HTTPResponse{}, denied
	}
	w.observed = true
	s := w.state
	path := strings.TrimPrefix(u.Path, "/v1.0/me/")
	if strings.HasPrefix(path, "outlook/supportedTimeZones") {
		return reply(200, fields{"value": w.graphZones})
	}
	if path == "calendars" {
		s.calendar("primary")
		items := []fields{}
		for _, k := range slices.Sorted(maps.Keys(s.Calendars)) {
			items = append(items, fields{"id": k, "name": k, "isDefaultCalendar": k == "primary"})
		}
		return reply(200, fields{"value": items})
	}
	parts := strings.Split(path, "/")
	if len(parts) < 3 || parts[0] != "calendars" || parts[1] == "" {
		return sdk.HTTPResponse{}, denied
	}
	events := s.calendar(parts[1])
	if parts[2] == "calendarView" {
		start, err := time.Parse(time.RFC3339, u.Query().Get("startDateTime"))
		if err != nil {
			return sdk.HTTPResponse{}, denied
		}
		end, err := time.Parse(time.RFC3339, u.Query().Get("endDateTime"))
		if err != nil {
			return sdk.HTTPResponse{}, denied
		}
		items := []entry{}
		for _, id := range slices.Sorted(maps.Keys(events)) {
			e := events[id]
			a, b, err := graphRange(e)
			if err != nil {
				return sdk.HTTPResponse{}, err
			}
			if a.Before(end) && start.Before(b) {
				items = append(items, e)
			}
		}
		return reply(200, fields{"value": items})
	}
	if parts[2] != "events" {
		return sdk.HTTPResponse{}, denied
	}
	id := ""
	if len(parts) == 4 {
		id = parts[3]
	}
	e := events[id]
	if r.Method == "GET" && e != nil {
		return reply(200, e)
	}
	body, err := readInput(r.Body)
	if err != nil {
		return sdk.HTTPResponse{}, err
	}
	code := 200
	switch r.Method {
	case "POST":
		if id != "" {
			return sdk.HTTPResponse{}, denied
		}
		id = s.id("graph")
		code = 201
		e = entry{"id": id, "type": "singleInstance", "showAs": "busy", "isAllDay": false, "isCancelled": false, "hideAttendees": false, "isOrganizer": true, "isOnlineMeeting": false, "attendees": []any{}, "body": fields{"contentType": "text", "content": ""}}
	case "PATCH":
		if e == nil || strings.Join(r.Headers["If-Match"], "") != e["@odata.etag"] {
			return reply(412, fields{})
		}
	default:
		return sdk.HTTPResponse{}, denied
	}
	if err := graphUTC(body); err != nil {
		return sdk.HTTPResponse{}, err
	}
	maps.Copy(e, body)
	a, b, err := graphRange(e)
	if err != nil {
		return sdk.HTTPResponse{}, err
	}
	for k, v := range events {
		if k != id {
			start, end, err := graphRange(v)
			if err != nil || start.Before(b) && a.Before(end) {
				return sdk.HTTPResponse{}, denied
			}
		}
	}
	e["@odata.etag"] = fmt.Sprintf(`W/"%s"`, s.id("etag"))
	events[id] = e
	return reply(code, e)
}
func graphRange(e entry) (time.Time, time.Time, error) {
	normalized := entry{}
	for _, key := range []string{"start", "end"} {
		m := objectField(e, key)
		if m["timeZone"] != "UTC" {
			return time.Time{}, time.Time{}, denied
		}
		normalized[key] = fields{"dateTime": strings.TrimSuffix(textField(m, "dateTime"), "Z") + "Z"}
	}
	return eventRange(normalized)
}
