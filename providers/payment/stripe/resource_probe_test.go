package stripe

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	connector "github.com/domainry/domainry-connector-sdk"
)

type checkTransport struct {
	transportStub
	t         *testing.T
	responses []string
	calls     int
}

func (s *checkTransport) RoundTripHTTP(_ context.Context, r connector.HTTPRequest) (connector.HTTPResponse, error) {
	paths := []string{"/v1/balance", "/v1/prices/price_123", "/v1/webhook_endpoints/we_a"}
	if s.calls >= len(s.responses) || r.Method != "GET" || r.URL != defaultBaseURL+paths[s.calls] || len(r.Body) != 0 || len(r.Headers["Authorization"]) != 0 || strings.Join(r.SecretHeaders["Authorization"], "") != "Bearer fixture" {
		s.t.Fatal("unexpected probe request")
	}
	body := s.responses[s.calls]
	s.calls++
	status := 200
	if body == "denied" {
		status = 403
		body = `{"error":{"message":"private"}}`
	}
	return connector.HTTPResponse{StatusCode: status, Body: []byte(body)}, nil
}
func (s *checkTransport) run(config map[string]any) (connector.TestConnectionResult, error) {
	a, err := New(s)
	if err != nil {
		s.t.Fatal(err)
	}
	reg := connector.NewRegistry()
	if err = reg.Register(a); err != nil {
		s.t.Fatal(err)
	}
	reg.Freeze()
	a, _ = reg.Provider(ConnectorKey, ProviderKey)
	return a.(connector.ConnectionTester).TestConnection(s.t.Context(), connector.TestConnectionRequest{ConnectorKey: ConnectorKey, ProviderKey: ProviderKey, Connection: connector.Connection{Config: config}, Secrets: map[string]string{"api_key": "fixture"}})
}
func TestResourceChecks(t *testing.T) {
	const balance = `{"livemode":true}`
	const price = `{"object":"price","id":"price_123","livemode":true,"type":"recurring","active":true}`
	const hook = `{"object":"webhook_endpoint","id":"we_a","livemode":true,"status":"enabled","url":"https://private.invalid/pay","enabled_events":["invoice.paid","checkout.session.completed"]}`
	config := map[string]any{"probe_expected_mode": "live", "probe_price_id": "price_123", "probe_price_type": "recurring", "probe_webhook_id": "we_a", "probe_webhook_url": "https://private.invalid/pay", "probe_webhook_events": "invoice.paid, checkout.session.completed"}
	for _, tc := range []struct {
		name, reason string
		responses    []string
	}{
		{"success", "", []string{balance, price, hook}},
		{"wrong mode", "environment", []string{`{"livemode":false}`}},
		{"price denied", "price_access", []string{balance, "denied"}},
		{"inactive", "price_mismatch", []string{balance, strings.Replace(price, "active\":true", "active\":false", 1)}},
		{"wrong type", "price_mismatch", []string{balance, strings.Replace(price, "recurring", "one_time", 1)}},
		{"endpoint denied", "webhook_access", []string{balance, price, "denied"}},
		{"wrong URL", "webhook_mismatch", []string{balance, price, strings.Replace(hook, "private", "other", 1)}},
		{"disabled", "webhook_mismatch", []string{balance, price, strings.Replace(hook, "enabled", "disabled", 1)}},
		{"missing event", "webhook_events", []string{balance, price, strings.Replace(hook, "invoice.paid", "*", 1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &checkTransport{t: t, responses: tc.responses}
			result, err := s.run(config)
			var facts struct {
				Failure string `json:"check_failure"`
				Price   bool   `json:"price_checked"`
				Hook    bool   `json:"webhook_checked"`
			}
			if strings.HasSuffix(tc.reason, "_access") {
				if code, _ := connector.ProviderErrorCodeOf(err); code != "stripe.http_403" {
					t.Fatal(err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if json.Unmarshal(result.Details, &facts) != nil || facts.Failure != tc.reason || facts.Price != (len(tc.responses) == 3) || facts.Hook != (tc.reason == "") || result.Connected != (tc.reason == "") || s.calls != len(tc.responses) {
				t.Fatalf("bad result %s", result.Details)
			}
			for _, private := range []string{"private", "we_a", "price_123", "fixture", "invoice.paid"} {
				if strings.Contains(string(result.Details), private) {
					t.Fatal("unsafe diagnostics")
				}
			}
		})
	}
	s := &checkTransport{t: t, responses: []string{balance}}
	if r, e := s.run(nil); e != nil || !r.Connected || s.calls != 1 {
		t.Fatal("unexpected default probe", e)
	}
}
func TestResourceChecksRejectBeforeIO(t *testing.T) {
	for _, c := range []map[string]any{{"probe_price_id": "price_a/../bad"}, {"probe_price_type": "recurring"}, {"probe_webhook_url": "https://private.invalid"}, {"probe_expected_mode": "prod"}, {"probe_price_id": "price_123", "base_url": "https://private.invalid"}, {"probe_webhook_id": "we_a", "probe_webhook_url": "https://a.invalid/?secret=x", "probe_webhook_events": "invoice.paid"}} {
		s := &checkTransport{t: t}
		if _, e := s.run(c); e == nil || s.calls != 0 {
			t.Fatal("accepted invalid config")
		}
	}
}

func TestMissingBalanceModeCannotPass(t *testing.T) {
	s := &checkTransport{t: t, responses: []string{"{}"}}
	if result, err := s.run(nil); err == nil || result.Connected {
		t.Fatal("malformed balance was accepted")
	}
}
