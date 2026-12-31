package development

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

// Controls are local to the host. They are not business operations and never
// appear in the provider operation list or a generated business client.
type command struct {
	Inbound   *inbound `json:"inbound,omitempty"`
	Booking   *slot    `json:"booking,omitempty"`
	Review    fields   `json:"review,omitempty"`
	Sample    *sample  `json:"sample,omitempty"`
	Letter    *letter  `json:"letter,omitempty"`
	Action    string   `json:"action"`
	ID        string   `json:"id,omitempty"`
	Amount    int64    `json:"amount,omitempty"`
	Currency  string   `json:"currency,omitempty"`
	Recurring bool     `json:"recurring,omitempty"`
	Seconds   int64    `json:"seconds,omitempty"`
}

type event struct {
	Accepted bool            `json:"accepted,omitempty"`
	ID       string          `json:"id"`
	Type     string          `json:"type"`
	Body     json.RawMessage `json:"body"`
}

func (s *state) initialize(key string) {
	if s.Namespace == "" {
		sum := sha256.Sum256([]byte(key))
		s.Namespace = hex.EncodeToString(sum[:8])
	}
	if s.Clock == 0 {
		s.Clock = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	}
}
func (s *state) id(prefix string) string {
	s.Sequence++
	return fmt.Sprintf("%s_%s%012d", prefix, s.Namespace, s.Sequence)
}
func (s *state) emit(kind string, v any) {
	if s.Pair == stripe {
		s.post(kind, v)
	}
	id := s.id("evt")
	body, _ := json.Marshal(map[string]any{"id": id, "object": "event", "type": kind, "created": s.Clock, "livemode": false, "data": map[string]any{"object": v}})
	s.Events = append(s.Events, event{ID: id, Type: kind, Body: body})
}

var priceKey = regexp.MustCompile(`^price_[a-zA-Z0-9_]{1,100}$`)
var currencyCode = regexp.MustCompile(`^[a-z]{3}$`)

func (a *adapter) ChangeScenario(ctx context.Context, key string, input []byte) error {
	return a.ChangeGranted(ctx, key, input, nil)
}
func (a *adapter) ChangeGranted(ctx context.Context, key string, input []byte, grants map[string]string) error {
	var cmd command
	d := json.NewDecoder(bytes.NewReader(input))
	d.DisallowUnknownFields()
	if key == "" || !json.Valid(input) || d.Decode(&cmd) != nil {
		return denied
	}
	return a.session.RunScenario(ctx, func(before []byte) ([]byte, error) {
		s, err := decode(before, a.pair)
		if err != nil {
			return nil, err
		}
		s.initialize(key)
		if cmd.Action != "reset" {
			if err := a.defaults[key].seed(s); err != nil {
				return nil, err
			}
		}
		switch cmd.Action {
		case "reset":
			var generation [12]byte
			if _, err := rand.Read(generation[:]); err != nil {
				return nil, err
			}
			s = &state{Version: 1, Pair: a.pair, Namespace: hex.EncodeToString(generation[:])}
			s.initialize(key)
		case "fault":
			switch cmd.ID {
			case "", "rejected", "timeout", "unavailable", "subscription_expired":
				s.Fault = cmd.ID
			default:
				return nil, denied
			}
		case "sample":
			if cmd.Sample == nil || grants != nil && grants["op/"+cmd.Sample.Operation] == "" {
				return nil, denied
			}
			if err := a.registerSample(s, *cmd.Sample); err != nil {
				return nil, err
			}
		case "receive":
			if cmd.Inbound != nil && UsesBusinessContext(a.pair) {
				project := a.defaults[key].projectFor(a.pair)
				project.seedInbound(s, cmd.Inbound)
				if err := project.mapForm(cmd.Inbound); err != nil {
					return nil, err
				}
			}
			if cmd.Inbound == nil || grants != nil && grants["event/"+a.fixtureType()] == "" || s.fixture(*cmd.Inbound) != nil {
				return nil, denied
			}
		case "booking":
			b := cmd.Booking
			if s.Pair != calendly || b == nil || b.Cancelled || s.Slots[b.ID].ID != "" || s.reserve(*b) != nil {
				return nil, denied
			}
		case "review":
			id := textField(cmd.Review, "reviewId")
			if a.pair != "app_review/google_play_console" || id == "" || s.collection("reviews")[id] != nil {
				return nil, denied
			}
			s.collection("reviews")[id] = cmd.Review
		case "receive_mail":
			if !mailboxOperation(a.pair, "mail_read") || cmd.Letter == nil {
				return nil, denied
			}
			if err := s.receive(*cmd.Letter); err != nil {
				return nil, err
			}
		case "advance":
			if cmd.Seconds < 1 || cmd.Seconds > 366*86400 {
				return nil, denied
			}
			s.Clock += cmd.Seconds
			for id, f := range s.Flows {
				if f.Object == "order" && f.Expires != 0 && f.Expires <= s.Clock && (f.Status == "wait_buyer_pay" || f.Status == "notpay") {
					if err := s.move(id, "cancel"); err != nil {
						return nil, err
					}
					f.Changed = f.Expires
				}
			}
		case "price":
			code := strings.ToLower(cmd.Currency)
			if s.Pair != stripe || !priceKey.MatchString(cmd.ID) || !currencyCode.MatchString(code) || cmd.Amount <= 0 || cmd.Amount > 99999999 {
				return nil, denied
			}
			value := price{cmd.Amount, code, cmd.Recurring}
			if prev, ok := s.book().Prices[cmd.ID]; ok && prev != value {
				return nil, denied
			}
			s.book().Prices[cmd.ID] = value
		case "succeed", "fail", "cancel", "expire", "authorize", "dispute":
			if s.Pair == calendly {
				if cmd.Action != "succeed" || grants != nil && grants["op/create_scheduling_link"] == "" {
					return nil, denied
				}
				if err := s.confirmLink(cmd.ID, grants == nil || grants["event/invitee.created"] != ""); err != nil {
					return nil, err
				}
				break
			}
			if s.Pair != stripe {
				if err := s.move(cmd.ID, cmd.Action); err != nil {
					return nil, err
				}
				break
			}
			p := s.book().Records[cmd.ID]
			if p == nil {
				return nil, denied
			}
			if p.Object == "account" && grants != nil && grants["op/create_connect_account_link"] == "" {
				return nil, denied
			}
			if err := s.transition(p, cmd.Action); err != nil {
				return nil, err
			}
		default:
			return nil, denied
		}
		return json.Marshal(s)
	})
}

type eventAdapter struct {
	*adapter
	verifier sdk.WebhookVerifier
	secret   string
}

func newEventAdapter(a *adapter, v sdk.WebhookVerifier) (sdk.Adapter, error) {
	if a.pair == wechat || a.pair == alipay {
		keys, err := newWalletSigner(a.pair)
		if err != nil {
			return nil, err
		}
		a.wallet = keys
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, err
	}
	return &eventAdapter{a, v, hex.EncodeToString(key[:])}, nil
}

// A replay signs the immutable stored event with this process's ephemeral
// secret. Callers cannot supply a payload, destination or signature material.
func (a *eventAdapter) SignScenarioEvent(ctx context.Context, raw []byte, id string, at time.Time) ([]byte, map[string][]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	st, err := decode(raw, a.pair)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range st.Events {
		if e.ID != id {
			continue
		}
		if a.wallet != nil {
			return a.walletEvent(e, at)
		}
		if a.pair != stripe {
			return a.signInbound(e, at)
		}
		mac := hmac.New(sha256.New, []byte(a.secret))
		fmt.Fprintf(mac, "%d.%s", at.Unix(), e.Body)
		return e.Body, map[string][]string{"Stripe-Signature": {fmt.Sprintf("t=%d,v1=%x", at.Unix(), mac.Sum(nil))}}, nil
	}
	return nil, nil, denied
}

func (a *eventAdapter) VerifyWebhook(ctx context.Context, r sdk.VerifyWebhookRequest) (sdk.VerifiedWebhook, error) {
	if a.ValidateConfig(r.Connection) != nil || len(r.Secrets) > 0 {
		return sdk.VerifiedWebhook{}, denied
	}
	a.inboundSettings(&r)
	if a.wallet != nil {
		r.Connection.Config = map[string]any{"merchant_id": "local", "app_id": "local"}
		r.Secrets = map[string]string{"platform_public_key": a.wallet.public, "api_v3_key": a.secret[:32]}
	}
	v, err := a.verifier.VerifyWebhook(ctx, r)
	if err == nil && (a.pair == "collaboration/teams" || a.pair == "collaboration/microsoft_365") {
		return scrubNotification(v)
	}
	return v, err
}

// PreviewScenario is the only public projection of a snapshot. Neither raw
// webhook bodies nor stored object contents are returned to the console.
func (a *adapter) PreviewScenario(raw []byte) ([]byte, error) {
	return a.PreviewGranted(raw, nil)
}
func (a *adapter) PreviewGranted(raw []byte, grants map[string]string) ([]byte, error) {
	return a.PreviewConnection("", raw, grants)
}

// PreviewConnection also checks the current per-connection opt-in. Revoking
// preview eligibility hides retained details without waiting for TTL.
func (a *adapter) PreviewConnection(key string, raw []byte, grants map[string]string) ([]byte, error) {
	allowed := func(name string) bool { return grants == nil || grants[name] != "" }
	kinds := []string{}
	for _, kind := range a.eventTypes() {
		if allowed("event/" + kind) {
			kinds = append(kinds, kind)
		}
	}
	inbound := a.fixtureType()
	if !allowed("event/" + inbound) {
		inbound = ""
	}
	st, err := decode(raw, a.pair)
	if err != nil {
		return nil, err
	}
	if st.Clock == 0 {
		st.initialize("preview")
	}
	summaries := []map[string]string{}
	for _, e := range st.Events {
		if !allowed("event/" + e.Type) {
			continue
		}
		summaries = append(summaries, map[string]string{"id": e.ID, "type": e.Type})
	}
	inbox := []message{}
	for _, m := range st.Inbox {
		if allowed("op/"+m.Operation) && time.Since(time.UnixMilli(m.Created)) < 24*time.Hour {
			if m.Detail != nil && !slices.Contains(a.defaults[key].PreviewTargets, m.Detail.Target) {
				m.Detail = nil
			}
			m.Digest = ""
			inbox = append(inbox, m)
		}
	}
	operations := []map[string]any{}
	for _, o := range a.descriptor.Operations {
		if o.Key == "test_connection" || !allowed("op/"+o.Key) {
			continue
		}
		kind := "scenario"
		if a.sampled[o.Key] && !projectOperation(a.pair, o.Key) && !contextRead(a.pair, o.Key) {
			kind = "sample"
		}
		count := 0
		for _, x := range st.Samples {
			if x.Operation == o.Key && x.Contract == o.ContractSHA256 {
				count++
			}
		}
		capability := Describe(a.pair, o.Key)
		path := capability.Path
		if count > 0 && (kind == "sample" || path == "project") {
			path = "replay"
		}
		item := map[string]any{"operation": o.Key, "mode": o.Mode, "contract_sha256": o.ContractSHA256, "kind": kind, "path": path, "resource": capability.Resource, "faults": capability.Faults, "examples": count}
		if choices := a.defaults[key].choices(a.pair, o.Key, st.Flows); len(choices) > 0 {
			item["target_choices"] = choices
		}
		if capability.Query != nil {
			item["query"] = capability.Query
		}
		if capability.Reference != nil {
			item["reference"] = capability.Reference
		}
		operations = append(operations, item)
	}
	resources := st.resources()
	if st.Pair == stripe && !allowed("op/create_connect_account_link") {
		resources = slices.DeleteFunc(resources, func(row fields) bool {
			if row["object"] != "account" {
				return false
			}
			row["actions"] = []string{}
			return !allowed("op/retrieve_connect_account")
		})
	}
	return json.Marshal(map[string]any{"resources": resources, "event_types": kinds, "inbound": inbound, "targeted": EventTarget(a.pair) != nil, "fault": st.Fault, "operations": operations, "provider": a.pair, "clock": st.Clock, "inbox": inbox, "events": summaries})
}

// DrainScenarioEvents advances a private acknowledgement only after normal
// webhook ingress commits. Interrupted drains retry the same external ID.
func (a *eventAdapter) DrainScenarioEvents(raw []byte, accept func(id, kind string) (bool, error)) ([]byte, error) {
	s, err := decode(raw, a.pair)
	if err != nil {
		return nil, err
	}
	changed := false
	for i, e := range s.Events {
		if e.Accepted {
			continue
		}
		ok, err := accept(e.ID, e.Type)
		if err != nil {
			return nil, err
		}
		if ok {
			s.Events[i].Accepted = true
			changed = true
		}
	}
	if !changed {
		return nil, nil
	}
	return json.Marshal(s)
}
