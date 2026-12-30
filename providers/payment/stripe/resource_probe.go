package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	connector "github.com/domainry/domainry-connector-sdk"
)

// These settings describe administrator checks only. They never supply
// defaults for payment writes, subscription changes or inbound routing.
type probePlan struct {
	mode, price, priceType, endpoint, callback string
	events                                     []string
}

var (
	priceID    = regexp.MustCompile(`^price_[a-zA-Z0-9_]{1,240}$`)
	endpointID = regexp.MustCompile(`^we_[a-zA-Z0-9_]{1,240}$`)
	eventName  = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
)

func resourcePlan(c map[string]any) (probePlan, error) {
	p := probePlan{mode: configString(c, "probe_expected_mode"), price: configString(c, "probe_price_id"), priceType: configString(c, "probe_price_type"), endpoint: configString(c, "probe_webhook_id"), callback: configString(c, "probe_webhook_url")}
	events := configString(c, "probe_webhook_events")
	if p.mode != "" && p.mode != "live" && p.mode != "test" {
		return p, errors.New("invalid expected Stripe environment")
	}
	if p.price != "" && !priceID.MatchString(p.price) || p.priceType != "" && (p.price == "" || p.priceType != "recurring" && p.priceType != "one_time") {
		return p, errors.New("invalid Stripe probe price or type")
	}
	if p.endpoint != "" || p.callback != "" || events != "" {
		u, err := url.Parse(p.callback)
		if !endpointID.MatchString(p.endpoint) || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || events == "" || len(events) > 4096 {
			return p, errors.New("Stripe webhook checks require endpoint ID, HTTPS callback without credentials or query, and event types")
		}
		for _, name := range strings.Split(events, ",") {
			name = strings.TrimSpace(name)
			if !eventName.MatchString(name) {
				return p, errors.New("invalid Stripe probe event type")
			}
			p.events = append(p.events, name)
		}
	}
	if base := configString(c, "base_url"); (p.endpoint != "" || p.price != "" || p.mode != "") && base != "" && base != defaultBaseURL && base != defaultBaseURL+"/" {
		return p, errors.New("Stripe resource checks require the standard API endpoint")
	}
	return p, nil
}

func (a *provider) checkResources(ctx context.Context, call connector.CallRequest, p probePlan, balance json.RawMessage) (connector.TestConnectionResult, error) {
	var b struct {
		Live *bool `json:"livemode"`
	}
	if err := json.Unmarshal(balance, &b); err != nil || b.Live == nil {
		return connector.TestConnectionResult{}, connector.PermanentError("stripe.mode_unknown", errors.New("missing Stripe balance environment"))
	}
	facts := map[string]any{"livemode": *b.Live}
	finish := func(reason string) (connector.TestConnectionResult, error) {
		facts["connected"] = reason == ""
		if reason != "" {
			facts["check_failure"] = reason
		}
		raw, err := json.Marshal(facts)
		return connector.TestConnectionResult{Connected: reason == "", Details: raw}, err
	}
	if p.mode != "" && (p.mode == "live") != *b.Live {
		return finish("environment")
	}
	if p.price != "" {
		price, _, err := a.execute(ctx, call, http.MethodGet, "/v1/prices/"+p.price, nil)
		if err != nil {
			result, _ := finish("price_access")
			return result, err
		}
		if price["id"] != p.price || price["object"] != "price" || price["livemode"] != *b.Live || price["active"] != true || (p.priceType != "" && price["type"] != p.priceType) {
			return finish("price_mismatch")
		}
		facts["price_checked"] = true
	}
	if p.endpoint != "" {
		hook, _, err := a.execute(ctx, call, http.MethodGet, "/v1/webhook_endpoints/"+p.endpoint, nil)
		if err != nil {
			result, _ := finish("webhook_access")
			return result, err
		}
		if hook["id"] != p.endpoint || hook["object"] != "webhook_endpoint" || hook["livemode"] != *b.Live || hook["status"] != "enabled" || hook["url"] != p.callback {
			return finish("webhook_mismatch")
		}
		subscribed := map[string]bool{}
		events, _ := hook["enabled_events"].([]any)
		for _, raw := range events {
			if event, ok := raw.(string); ok {
				subscribed[event] = true
			}
		}
		// A wildcard alone cannot prove coverage for selection-required events.
		for _, event := range p.events {
			if !subscribed[event] {
				return finish("webhook_events")
			}
		}
		facts["webhook_checked"] = true
	}
	return finish("")
}
