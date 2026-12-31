package development

import (
	"encoding/json"
	"fmt"
	"net/url"

	sdk "github.com/domainry/domainry-connector-sdk"
	"strconv"
	"strings"
	"time"
)

const eventTypePrefix = "https://api.calendly.com/event_types/"

type service struct {
	id, title, zone string
	minutes         int
	active          bool
}

func (p projectData) service(id string) (service, error) {
	f := p.facts.Fields
	s := service{id: id, title: p.label(0), zone: "UTC", minutes: 30, active: true}
	if v, ok := f["duration_minutes"]; ok {
		n, e := strconv.Atoi(fmt.Sprint(v))
		if e != nil || n < 1 || n > 1440 {
			return s, denied
		}
		s.minutes = n
	}
	for _, key := range []string{"time_zone", "timezone"} {
		if z := textField(f, key); z != "" {
			if _, err := time.LoadLocation(z); err != nil || z == "Local" {
				return s, denied
			}
			s.zone = z
			break
		}
	}
	if b, ok := f["active"].(bool); ok {
		s.active = b
	}
	switch strings.ToLower(textField(f, "status")) {
	case "inactive", "disabled", "archived", "cancelled":
		s.active = false
	}
	return s, nil
}
func (p projectData) eventTypes(pair, id string, in fields) (fields, error) {
	svc, e := p.service(id)
	if e != nil {
		return nil, e
	}
	rows := []fields{}
	if pair == calendly {
		if v, ok := in["count"]; ok {
			n, err := strconv.Atoi(fmt.Sprint(v))
			if err != nil || n < 0 || n > 100 {
				return nil, denied
			}
		}
		if textField(in, "page_token") != "" {
			return nil, denied
		}
		if active, ok := in["active"].(bool); !ok || active == svc.active {
			rows = append(rows, fields{"uri": eventTypePrefix + id, "name": svc.title, "active": svc.active, "duration": svc.minutes})
		}
		return fields{"collection": rows, "pagination": fields{"count": len(rows), "next_page": nil, "next_page_token": nil}}, nil
	}
	if v, ok := in["orgId"]; ok && strings.HasPrefix(fmt.Sprint(v), "-") {
		return nil, denied
	}
	switch textField(in, "sortCreatedAt") {
	case "", "asc", "desc":
	default:
		return nil, denied
	}
	slug := textField(in, "eventSlug")
	if slug != "" && textField(in, "username") == "" {
		return nil, denied
	}
	if slug == "" || slug == "service-"+id {
		rows = append(rows, fields{"id": json.Number(id), "title": svc.title, "slug": "service-" + id, "lengthInMinutes": svc.minutes, "hidden": !svc.active})
	}
	return fields{"status": "success", "data": rows}, nil
}

// A link is a single-use development resource. Confirmation, reservation
// and webhook enter the same scenario transaction.
func (s *state) confirmLink(key string, notify bool) error {
	link := s.collection("links")[key]
	if link == nil {
		return denied
	}
	if textField(link, "booking") != "" {
		return nil
	}
	zone, e := time.LoadLocation(textField(link, "zone"))
	if e != nil {
		return denied
	}
	minutes, e := strconv.Atoi(fmt.Sprint(link["minutes"]))
	if e != nil || minutes < 1 || minutes > 1440 {
		return denied
	}
	now := time.Unix(s.Clock, 0).In(zone)
	for day := 1; day <= 366; day++ {
		start := time.Date(now.Year(), now.Month(), now.Day()+day, 9, 0, 0, 0, zone).UTC()
		b := slot{ID: "booking_" + key, Title: textField(link, "title"), Start: start, End: start.Add(time.Duration(minutes) * time.Minute), Service: textField(link, "service")}
		if s.reserve(b) != nil {
			continue
		}
		link["booking"] = b.ID
		if !notify {
			return nil
		}
		event := b.native(calendly)
		return s.appendEvent(s.id("evt"), "invitee.created", fields{"event": "invitee.created", "created_at": stampAt(s.Clock), "payload": fields{"uri": fmt.Sprint(event["uri"]) + "/invitees/" + key, "event": event["uri"], "scheduled_event": event}})
	}
	return denied
}

func (w *wire) eventTypesRequest(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, e := url.Parse(r.URL)
	if e != nil || r.Method != "GET" || u.Scheme+"://"+u.Host != loopback || w.op != "list_event_types" {
		return sdk.HTTPResponse{}, denied
	}
	in := fields{}
	for key, values := range u.Query() {
		if len(values) != 1 {
			return sdk.HTTPResponse{}, denied
		}
		in[key] = values[0]
	}
	if w.state.Pair == calendly {
		owner := "https://api.calendly.com/users/" + w.state.Namespace
		if u.Path == "/users/me" {
			return reply(200, fields{"resource": fields{"uri": owner}})
		}
		if u.Path != "/event_types" {
			return sdk.HTTPResponse{}, denied
		}
		if in["user"] != owner || in["organization"] != nil {
			return reply(403, fields{})
		}
		if in["active"] != nil {
			in["active"], e = strconv.ParseBool(textField(in, "active"))
			if e != nil {
				return reply(400, fields{})
			}
		}
	} else {
		if u.Path != "/v2/event-types" {
			return sdk.HTTPResponse{}, denied
		}
		if in["orgId"] != nil || in["orgSlug"] != nil || in["usernames"] != nil || in["username"] != nil && in["username"] != w.state.Namespace {
			return reply(403, fields{})
		}
	}
	id := w.project.external
	if id == "" {
		id = strconv.FormatInt(w.state.Clock, 10)
	}
	out, e := w.project.eventTypes(w.state.Pair, id, in)
	if e != nil {
		return reply(400, fields{})
	}
	w.observed = true
	return reply(200, out)
}
