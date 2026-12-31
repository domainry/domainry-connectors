package development_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	dev "github.com/domainry/domainry-connectors/development"
	"reflect"
	"testing"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

// Inject a storage failure after the adapter has prepared its result. This
// exercises a different branch from a rejected request or simulated timeout.
var errCommit = errors.New("scenario commit refused")

func (m *memory) checkedRead(t *testing.T, ctx context.Context, a sdk.Adapter, r sdk.CallRequest) (sdk.CallResult, error) {
	t.Helper()
	switch r.OperationKey {
	case "list_delivery_projects", "list_collections", "list_event_types", "fetch_meeting_content", "list_templates", "list_balance_transactions", "cdc_sync", "list_accounts", "list_tax_codes", "quote_rates", "list_fulfillment_orders", "sync_calendar", "sync_drive_file_refs", "sync_email_history", "sync_contacts", "sync_onedrive_file_refs", "sync_outlook_mail", "analysis_table_catalog", "analysis_table_read", "fetch", "search":
	default:
		return a.Call(ctx, r)
	}
	if r.Connection.Config["development_profile"] != "offline-v1" {
		return a.Call(ctx, r)
	}
	initial := bytes.Clone(m.data)
	out, err := a.Call(ctx, r)
	if err != nil {
		if !bytes.Equal(m.data, initial) || !reflect.DeepEqual(out, sdk.CallResult{}) {
			t.Fatalf("%s returned data or committed after failure", r.OperationKey)
		}
		return out, err
	}
	committed := bytes.Clone(m.data)
	defer func() { m.data = committed; m.rejectCommit = false }()
	for _, name := range []string{"null", "malformed", "wrong contract", "wrong tenant", "missing reference", "commit rollback"} {
		bad := r
		m.data = bytes.Clone(initial)
		switch name {
		case "null":
			bad.Payload = []byte("null")
		case "malformed":
			bad.Payload = []byte("{")
		case "wrong contract":
			bad.ContractSHA256 = "foreign"
		case "wrong tenant":
			bad.Principal.TenantID += ":other"
		case "missing reference":
			bad.RequestRef = ""
		case "commit rollback":
			m.rejectCommit = true
		}
		got, e := a.Call(ctx, bad)
		if e == nil || !reflect.DeepEqual(got, sdk.CallResult{}) || !bytes.Equal(initial, m.data) || m.rejectCommit && !errors.Is(e, errCommit) {
			t.Fatalf("%s/%s %s: err=%v, empty=%t unchanged=%t", r.ProviderKey, r.OperationKey, name, e, reflect.DeepEqual(got, sdk.CallResult{}), bytes.Equal(initial, m.data))
		}
	}
	m.rejectCommit = false
	for _, phase := range []string{"retry after rollback", "duplicate after commit"} {
		got, e := a.Call(ctx, r)
		if e != nil || !reflect.DeepEqual(got, out) || !bytes.Equal(m.data, committed) {
			t.Fatalf("%s/%s %s: err=%v identical response=%t identical snapshot=%t", r.ProviderKey, r.OperationKey, phase, e, reflect.DeepEqual(got, out), bytes.Equal(m.data, committed))
		}
	}
	t.Logf("read-boundary %s/%s %s", r.ConnectorKey, r.ProviderKey, r.OperationKey)
	return out, nil
}

func TestFormTransactionBoundary(t *testing.T) {
	for _, pair := range []string{"lead_source/tally", "website_form/tally"} {
		t.Run(pair, func(t *testing.T) {
			b := business{t: t, pair: pair}
			a, e := dev.BindProject(constructors[pair], "", academy)(&b.m)
			if e != nil {
				t.Fatal(e)
			}
			change := a.(interface {
				ChangeGranted(context.Context, string, []byte, map[string]string) error
			})
			grants := map[string]string{"event/form_response": "create"}
			create := []byte(`{"action":"receive","inbound":{}}`)
			for _, bad := range [][]byte{nil, []byte("null"), []byte(`{"action":"receive","inbound":null}`), []byte(`{"action":"receive","inbound":{"invalid":true}}`)} {
				if e := change.ChangeGranted(t.Context(), "demo", bad, grants); e == nil || len(b.m.data) != 0 {
					t.Fatal("invalid input committed", string(bad))
				}
			}
			if e := change.ChangeGranted(t.Context(), "demo", create, map[string]string{"event/other": "create"}); e == nil || len(b.m.data) != 0 {
				t.Fatal("wrong grant committed")
			}
			b.m.rejectCommit = true
			if e := change.ChangeGranted(t.Context(), "demo", create, grants); !errors.Is(e, errCommit) || len(b.m.data) != 0 {
				t.Fatal("rollback leaked submission", e)
			}
			b.m.rejectCommit = false
			if e := change.ChangeGranted(t.Context(), "demo", create, grants); e != nil {
				t.Fatal(e)
			}
			before := bytes.Clone(b.m.data)
			if _, _, e := a.(controller).SignScenarioEvent(t.Context(), before, "other", time.Now()); e == nil {
				t.Fatal("signed unknown submission")
			}
			first := verifyEvent(t, &b, "form_response")
			again := verifyEvent(t, &b, "form_response")
			if first.ExternalID != again.ExternalID || !bytes.Equal(first.Payload, again.Payload) || !bytes.Equal(before, b.m.data) {
				t.Fatal("replaying the same event changed its identity or data")
			}
			if e := change.ChangeGranted(t.Context(), "demo", create, grants); e != nil {
				t.Fatal(e)
			}
			var snapshot struct {
				Events []struct {
					ID   string
					Body struct {
						Data struct {
							FormID, ResponseID, SubmissionID string
							Fields                           []struct {
								Key   string
								Value any
							}
						}
					}
				}
			}
			if json.Unmarshal(b.m.data, &snapshot) != nil || len(snapshot.Events) != 2 {
				t.Fatal("lost event")
			}
			ids := map[string]bool{}
			for i, event := range snapshot.Events {
				data := event.Body.Data
				if event.ID == "" || data.FormID != "course" || data.ResponseID == "" || ids[data.ResponseID] || pair == "website_form/tally" && data.SubmissionID != data.ResponseID {
					t.Fatal(data)
				}
				ids[data.ResponseID] = true
				found := false
				for _, answer := range data.Fields {
					if answer.Key == "title" && answer.Value == fmt.Sprintf("Robotics %d", i+1) {
						found = true
					}
				}
				if !found {
					t.Fatal("title changed", data)
				}
			}
			t.Logf("read-boundary %s form_response", pair)
		})
	}
}
