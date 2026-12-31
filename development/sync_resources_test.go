package development

import (
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"testing"
)

func TestSyncCalendarBoundedReplay(t *testing.T) {
	s := state{Pair: workspace}
	s.initialize("a")
	events := map[string]entry{"a": {"id": "a", "updated": "2026-06-01T00:00:00Z"}, "b": {"id": "b", "updated": "2026-06-02T00:00:00Z"}}
	s.Calendars = map[string]map[string]entry{"primary": events}
	c := sdk.Connection{TenantID: "t", Key: "a"}
	p := projectData{external: "rec"}
	read := func(in fields, ok bool) fields {
		t.Helper()
		out, e := s.syncResources(p, "sync_calendar", in, c)
		if (e == nil) != ok {
			t.Fatal(in, e, out)
		}
		return out
	}
	page := read(fields{"limit": json.Number("1")}, true)
	token := fields{"page_token": page["nextPageToken"]}
	if page["nextSyncToken"] != nil || page["items"].([]fields)[0]["id"] != "a" {
		t.Fatal(page)
	}
	c.TenantID = "other"
	read(token, false)
	c.TenantID = "t"
	c.Key = "other"
	read(token, false)
	c.Key = "a"
	p.external = "other"
	read(token, false)
	p.external = "rec"
	last := read(token, true)
	if last["items"].([]fields)[0]["id"] != "b" || last["nextSyncToken"] == nil {
		t.Fatal(last)
	}
	filtered := read(fields{"updated_min": "2026-06-01T12:00:00Z"}, true)
	if rows := filtered["items"].([]fields); len(rows) != 1 || rows[0]["id"] != "b" {
		t.Fatal(filtered)
	}
	delta := fields{"sync_token": last["nextSyncToken"]}
	if len(read(delta, true)["items"].([]fields)) != 0 {
		t.Fatal("unchanged calendar")
	}
	delete(events, "a")
	events["b"]["summary"] = "moved"
	read(token, false)
	change := read(delta, true)
	if digestValue(read(delta, true)) != digestValue(change) {
		t.Fatal("unstable replay")
	}
	rows := change["items"].([]fields)
	if len(rows) != 2 || rows[0]["summary"] != "moved" || rows[1]["id"] != "a" || rows[1]["status"] != "cancelled" {
		t.Fatal(change)
	}
	for i := range 40 {
		events["b"]["summary"] = fmt.Sprint(i)
		read(fields{}, true)
	}
	read(delta, false)
	fresh := read(fields{}, true)
	if len(read(fields{"sync_token": fresh["nextSyncToken"]}, true)["items"].([]fields)) != 0 {
		t.Fatal(fresh)
	}
}

func TestSyncIndependentResources(t *testing.T) {
	s := state{Pair: graph}
	s.initialize("demo")
	c := sdk.Connection{TenantID: "t", Key: "demo"}
	p := projectData{external: "north", facts: sdk.DevelopmentProjection{Fields: fields{"contact_name": "Fern", "contact_email": "fern@example.invalid", "file_name": "plan.pdf", "file_mime_type": "application/pdf", "file_modified_at": "2026-07-01T12:00:00Z"}}}
	read := func(op string, in fields, key string) []fields {
		t.Helper()
		out, e := s.syncResources(p, op, in, c)
		if e != nil {
			t.Fatal(e)
		}
		return out[key].([]fields)
	}
	contacts := func() []fields { return read("sync_contacts", fields{}, "value") }
	if rows := contacts(); len(rows) != 1 || rows[0]["displayName"] != "Fern" || rows[0]["emailAddresses"].([]fields)[0]["address"] != "fern@example.invalid" {
		t.Fatal(rows)
	}
	p.facts.Fields["contact_email"] = "moss@example.invalid"
	if row := contacts()[0]; row["id"] != "north" || row["emailAddresses"].([]fields)[0]["address"] != "moss@example.invalid" {
		t.Fatal(row)
	}
	delete(p.facts.Fields, "contact_email")
	if len(contacts()) != 0 {
		t.Fatal("stale contact")
	}
	p.facts.Fields["recipient"] = "bad"
	if _, e := s.syncResources(p, "sync_contacts", fields{}, c); e == nil {
		t.Fatal("bad address")
	}
	row := read("sync_onedrive_file_refs", fields{}, "value")[0]
	if row["name"] != "plan.pdf" || row["file"].(fields)["mimeType"] != "application/pdf" || row["lastModifiedDateTime"] != "2026-07-01T12:00:00Z" || row["mimeType"] != nil {
		t.Fatal(row)
	}
	s.Pair = workspace
	files := func(q string) []fields { return read("sync_drive_file_refs", fields{"query": q}, "files") }
	if len(files("name = 'other'")) != 0 || files("name contains 'plan'")[0]["mimeType"] != "application/pdf" {
		t.Fatal("filter ignored")
	}
	if _, e := s.syncResources(p, "sync_drive_file_refs", fields{"query": "unsupported"}, c); e == nil {
		t.Fatal("ignored filter")
	}
}
