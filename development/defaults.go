package development

import (
	"encoding/json"
	sdk "github.com/domainry/domainry-connector-sdk"
	"net/mail"
	"slices"
	"strings"
)

// Defaults are compiled into the offline binary per connection. They never
// enter production configuration, the provider catalog or credential stores.
type defaults struct {
	Project        *projectData     `json:"project,omitempty"`
	Prices         map[string]price `json:"prices,omitempty"`
	PreviewTargets []string         `json:"preview_targets,omitempty"`
}

func BindProject(build Constructor, console, raw string) Constructor {
	return func(t sdk.Transport) (sdk.Adapter, error) {
		var byKey map[string]defaults
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if len(raw) > 64<<10 || !json.Valid([]byte(raw)) || decoder.Decode(&byKey) != nil {
			return nil, denied
		}
		return bindConsole(build, console, byKey)(t)
	}
}

func (d defaults) valid(pair string) bool {
	if d.Project != nil && d.Project.FormKeys != nil && pair != "lead_source/tally" && pair != "website_form/tally" {
		return false
	}
	if d.Project != nil && !UsesBusinessContext(pair) || !d.Project.valid() || len(d.Prices) > 100 || len(d.PreviewTargets) > 32 {
		return false
	}
	for id, p := range d.Prices {
		if pair != stripe || !priceKey.MatchString(id) || !currencyCode.MatchString(p.Currency) || p.Amount < 1 || p.Amount > 99999999 {
			return false
		}
	}
	for _, target := range d.PreviewTargets {
		if target == "" || len(target) > 128 || strings.TrimSpace(target) != target {
			return false
		}
		switch pair {
		case smtp:
			addr, err := mail.ParseAddress(target)
			if err != nil || addr.Address != target || !strings.HasSuffix(target, "@example.invalid") {
				return false
			}
		case slack, "collaboration/feishu":
			if strings.ContainsAny(target, "@/\r\n ") {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (d defaults) seed(s *state) error {
	for id, p := range d.Prices {
		book := s.book()
		if prior, ok := book.Prices[id]; ok && prior != p {
			return denied
		}
		book.Prices[id] = p
	}
	return nil
}

// Only opted-in synthetic text messages are eligible. Never decode MIME,
// security mail, attachments or arbitrary operation bodies into a preview.
func (d defaults) preview(s *state, r sdk.CallRequest) {
	if len(d.PreviewTargets) == 0 || len(s.Inbox) == 0 {
		return
	}
	m := &s.Inbox[len(s.Inbox)-1]
	if m.Operation != r.OperationKey {
		return
	}
	var v struct {
		To                                []string
		Recipient, Subject, Text, Message string
	}
	if json.Unmarshal(r.Payload, &v) != nil {
		return
	}
	if s.Pair == "collaboration/feishu" && strings.TrimSpace(v.Message) != "" {
		v.Text = v.Message
	}
	if v.Text == "" || len(v.Text) > 8192 || len(v.Subject) > 256 {
		return
	}
	var target string
	switch {
	case s.Pair == smtp && m.Operation == "send_email" && len(v.To) == 1:
		target = v.To[0]
	case (s.Pair == slack || s.Pair == "collaboration/feishu") && m.Operation == "send_message":
		target = v.Recipient
	default:
		return
	}
	if !slices.Contains(d.PreviewTargets, target) {
		return
	}
	m.Detail = &messageDetail{Target: target, Subject: v.Subject, Body: v.Text}
}

type messageDetail struct {
	Target  string `json:"target"`
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body"`
}
