package development_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	feishucalendar "github.com/domainry/domainry-connectors/providers/appointment_scheduling/feishu_calendar"
	"net/url"
	"strings"
	"testing"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
)

type ownerWire struct {
	wireStub
	calls   []string
	missing bool
}

func (w *ownerWire) RoundTripHTTP(_ context.Context, r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, e := url.Parse(r.URL)
	if e != nil {
		return sdk.HTTPResponse{}, e
	}
	w.calls = append(w.calls, u.Path)
	body := `{"collection":[]}`
	if u.Path == "/users/me" {
		if !w.missing {
			body = `{"resource":{"uri":"https://api.calendly.com/users/owner"}}`
		}
	} else if u.Query().Get("user") != "https://api.calendly.com/users/owner" && u.Query().Get("organization") != "org" {
		return sdk.HTTPResponse{}, fmt.Errorf("missing user scope")
	}
	return sdk.HTTPResponse{StatusCode: 200, Body: []byte(body)}, nil
}

func TestCalendlyImplicitOwner(t *testing.T) {
	w := new(ownerWire)
	a, e := constructors["appointment_scheduling/calendly"](w)
	if e != nil {
		t.Fatal(e)
	}
	for _, o := range a.Descriptor().Operations {
		if o.Key != "list_event_types" && o.Key != "list_scheduled_events" {
			continue
		}
		for _, tc := range []struct {
			input, paths string
			missing      bool
		}{{"{}", "/users/me,/" + strings.TrimPrefix(o.Key, "list_"), false}, {`{"organization":"org"}`, "/" + strings.TrimPrefix(o.Key, "list_"), false}, {"{}", "/users/me", true}} {
			w.calls = nil
			w.missing = tc.missing
			_, err := a.Call(t.Context(), sdk.CallRequest{ConnectorKey: "appointment_scheduling", ProviderKey: "calendly", Connection: sdk.Connection{Config: map[string]any{"base_url": "http://localhost"}}, OperationKey: o.Key, ContractSHA256: o.ContractSHA256, Mode: o.Mode, Secrets: map[string]string{"access_token": "offline"}, Payload: []byte(tc.input)})
			if (err != nil) != tc.missing || strings.Join(w.calls, ",") != tc.paths {
				t.Fatal(w.calls, err)
			}
		}
	}
}

func TestProjectedSchedulingLink(t *testing.T) {
	const project = `{"demo":{"project":{"key":"studio","objects":[{"key":"service","name":"Class","fields":{"title":"text","duration_minutes":"integer","time_zone":"text","active":"boolean"}}]}}}`
	m := new(memory)
	a, e := dev.BindProject(constructors["appointment_scheduling/calendly"], "", project)(m)
	if e != nil {
		t.Fatal(e)
	}
	call := func(record, op, input string, valid bool) string {
		t.Helper()
		ctx, e := sdk.WithDevelopmentProjection(t.Context(), sdk.DevelopmentProjection{Action: "service.book", Object: "service", Record: record, Fields: map[string]any{"title": "潮汐观测", "duration_minutes": 75, "time_zone": "Asia/Shanghai", "active": true}})
		if e != nil {
			t.Fatal(e)
		}
		for _, o := range a.Descriptor().Operations {
			if o.Key != op {
				continue
			}
			c := sdk.Connection{ConnectorKey: "appointment_scheduling", ProviderKey: "calendly", TenantID: "tenant", Key: "demo", Config: map[string]any{"development_profile": "offline-v1"}}
			before := bytes.Clone(m.data)
			res, err := a.Call(ctx, sdk.CallRequest{Connection: c, ConnectorKey: c.ConnectorKey, ProviderKey: c.ProviderKey, Principal: sdk.Principal{TenantID: c.TenantID}, OperationKey: o.Key, ContractSHA256: o.ContractSHA256, Mode: o.Mode, RequestRef: "studio", Payload: []byte(input)})
			if (err == nil) != valid || err != nil && !bytes.Equal(before, m.data) {
				t.Fatal(op, err)
			}
			return string(res.Payload)
		}
		t.Fatal("operation missing")
		return ""
	}
	var catalog struct {
		Collection []struct {
			URI, Name string
			Duration  int
		}
	}
	out := call("first", "list_event_types", "{}", true)
	if json.Unmarshal([]byte(out), &catalog) != nil || len(catalog.Collection) != 1 || catalog.Collection[0].Duration != 75 || catalog.Collection[0].Name != "潮汐观测" {
		t.Fatal(out)
	}
	payload := fmt.Sprintf(`{"owner_type":"EventType","owner":%q}`, catalog.Collection[0].URI)
	call("second", "create_scheduling_link", payload, false)
	var link struct {
		Resource struct {
			URL string `json:"booking_url"`
		}
	}
	out = call("first", "create_scheduling_link", payload, true)
	if json.Unmarshal([]byte(out), &link) != nil || link.Resource.URL == "" {
		t.Fatal(out)
	}
	key := strings.TrimPrefix(link.Resource.URL, "https://capture.invalid/schedule/")
	for range 2 {
		if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(fmt.Sprintf(`{"action":"succeed","id":%q}`, key))); err != nil {
			t.Fatal(err)
		}
	}
	var state struct {
		Events []struct {
			Type string
			Body struct{ Payload struct{ Event string } }
		}
	}
	if json.Unmarshal(m.data, &state) != nil || len(state.Events) != 1 || state.Events[0].Type != "invitee.created" {
		t.Fatal(string(m.data))
	}
	events := call("first", "list_scheduled_events", "{}", true)
	var items struct {
		Collection []struct {
			URI, Name string
			Start     time.Time `json:"start_time"`
			End       time.Time `json:"end_time"`
		}
	}
	if json.Unmarshal([]byte(events), &items) != nil || len(items.Collection) != 1 {
		t.Fatal(events)
	}
	b := items.Collection[0]
	if b.URI != state.Events[0].Body.Payload.Event || b.Name != "潮汐观测" || b.Start.Hour() != 1 || b.End.Sub(b.Start) != 75*time.Minute {
		t.Fatal(b)
	}
	if other := call("second", "list_scheduled_events", "{}", true); !strings.Contains(other, `"collection":[]`) {
		t.Fatal(other)
	}
}

func TestFeishuMeetingOwnershipAndTranscript(t *testing.T) {
	const project = `{"demo":{"project":{"key":"studio","objects":[{"key":"course","name":"Class","fields":{"title":"text"}}]}}}`
	m := new(memory)
	a, e := dev.BindProject(constructors["appointment_scheduling/feishu_calendar"], "", project)(m)
	if e != nil {
		t.Fatal(e)
	}
	call := func(record, op, payload string, valid bool) string {
		t.Helper()
		ctx, err := sdk.WithDevelopmentProjection(t.Context(), sdk.DevelopmentProjection{Action: "course.meet", Object: "course", Record: record, Fields: map[string]any{"title": "Field trip"}})
		if err != nil {
			t.Fatal(err)
		}
		c := sdk.Connection{ConnectorKey: "appointment_scheduling", ProviderKey: "feishu_calendar", TenantID: "tenant", Key: "demo", Config: map[string]any{"development_profile": "offline-v1"}}
		for _, o := range a.Descriptor().Operations {
			if o.Key != op {
				continue
			}
			before := bytes.Clone(m.data)
			res, err := a.Call(ctx, sdk.CallRequest{Connection: c, ConnectorKey: c.ConnectorKey, ProviderKey: c.ProviderKey, Principal: sdk.Principal{TenantID: c.TenantID}, OperationKey: o.Key, ContractSHA256: o.ContractSHA256, Mode: o.Mode, RequestRef: "lesson", Payload: []byte(payload)})
			if (err == nil) != valid || err != nil && !bytes.Equal(before, m.data) {
				t.Fatal(op, record, err)
			}
			return string(res.Payload)
		}
		t.Fatal(op)
		return ""
	}
	const window = `"start":"2026-01-01T08:00:00Z","end":"2026-01-01T08:55:00Z"`
	out := call("one", "create_booking", `{`+window+`,"timeZone":"UTC","summary":"Field trip","attendee":{"email":"field@example.invalid"}}`, true)
	var b struct {
		ID   string `json:"event_id"`
		Join string `json:"join_url"`
	}
	if json.Unmarshal([]byte(out), &b) != nil || b.ID == "" || b.Join == "" {
		t.Fatal(out)
	}
	number := strings.TrimPrefix(b.Join, "https://capture.invalid/meeting/")
	query := fmt.Sprintf(`{%s,"calendar_event_id":%q,"meeting_no":%q}`, window, b.ID, number)
	const op = "fetch_meeting_content"
	if !strings.Contains(call("one", op, query, true), `"status":"pending"`) {
		t.Fatal("premature transcript")
	}
	if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"advance","seconds":32100}`)); err != nil {
		t.Fatal(err)
	}
	call("two", op, query, false)
	call("one", op, strings.Replace(query, "08:55", "08:50", 1), false)
	call("one", op, strings.Replace(query, b.ID, "other", 1), false)
	call("one", op, strings.Replace(query, number, "999999999", 1), false)
	ready := call("one", op, query, true)
	var v feishucalendar.FetchMeetingContentOutput
	if json.Unmarshal([]byte(ready), &v) != nil || v.Status != "ready" || v.RecordingStatus != "ready" || v.MinuteTitle != "Field trip" || v.DurationMS != "3300000" || v.TranscriptFormat != "srt" || !v.TimestampPreserved || !v.SpeakerPreserved || !strings.Contains(v.Transcript, v.MinuteTitle) || v.TranscriptSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(v.Transcript))) || v.MinuteToken == "" || v.RecordingID == "" {
		t.Fatal(ready)
	}
	noID := fmt.Sprintf(`{%s,"meeting_no":%q}`, window, number)
	if call("one", op, noID, true) != ready {
		t.Fatal("unstable minutes")
	}
	call("two", op, noID, false)
}
