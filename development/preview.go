package development

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A preview can show synthetic business references, never arbitrary message
// bodies. Stable pseudonyms allow comparison without exposing addresses.
var referencePattern = regexp.MustCompile(`(?i)^(order|o|receipt|p-rcpt|invoice|inv|ticket|booking|demo|test)-[a-z0-9_-]{1,64}$`)

func safeReference(v string) string {
	if referencePattern.MatchString(v) {
		return v
	}
	return ""
}
func (s *state) trimInbox() {
	cutoff := time.Now().Add(-24 * time.Hour).UnixMilli()
	s.Inbox = slices.DeleteFunc(s.Inbox, func(m message) bool { return m.Created < cutoff })
}

func (s *state) resources() []fields {
	rows := []fields{}
	add := func(id, object, status, currency string, amount int64, actions ...string) {
		rows = append(rows, fields{"id": id, "object": object, "status": status, "currency": currency, "amount": amount, "actions": actions})
	}
	if s.Pair == calendly {
		for _, k := range slices.Sorted(maps.Keys(s.Records["links"])) {
			if textField(s.Records["links"][k], "booking") == "" {
				add(k, "scheduling_link", "open", "", 0, "succeed")
			} else {
				add(k, "scheduling_link", "booked", "", 0)
			}
		}
	}
	if s.Payments != nil {
		for _, k := range slices.Sorted(maps.Keys(s.Payments.Records)) {
			p := s.Payments.Records[k]
			var actions []string
			switch p.Object + "." + p.Status {
			case "payment_intent.requires_payment_method", "payment_intent.requires_action":
				actions = []string{"succeed", "fail", "cancel", "authorize"}
			case "payment_intent.requires_capture":
				actions = []string{"cancel"}
			case "payment_intent.succeeded":
				if p.Refunded == 0 {
					actions = []string{"dispute"}
				}
			case "checkout.session.open":
				actions = []string{"succeed", "fail", "expire"}
			case "subscription.incomplete", "subscription.past_due", "subscription.active":
				actions = []string{"cancel"}
				if p.Status != "active" || s.Clock >= p.PeriodEnd {
					actions = append(actions, "succeed", "fail")
				}
			case "account.onboarding", "payout.pending", "dispute.under_review":
				actions = []string{"succeed", "fail"}
			}
			add(k, p.Object, p.Status, p.Currency, max(p.Amount, p.Total, p.DueAmount), actions...)
			if p.Object == "subscription" && p.PeriodEnd > 0 {
				rows[len(rows)-1]["period_end"] = p.PeriodEnd
			}
			if p.Object == "checkout.session" && p.Status == "open" && (p.PaymentIntent != "" || p.Subscription != "") {
				rows[len(rows)-1]["retryable"] = true
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(s.Flows)) {
		f := s.Flows[k]
		actions := []string{}
		for _, action := range []string{"succeed", "fail", "cancel"} {
			clone := *f
			probe := state{Pair: s.Pair, Flows: map[string]*flow{k: &clone}}
			if probe.move(k, action) == nil {
				actions = append(actions, action)
			}
		}
		currency := ""
		if f.Object == "order" {
			currency = "CNY"
		}
		add(k, f.Object, f.Status, currency, f.Amount, actions...)
	}
	return rows
}

func (a *adapter) eventTypes() []string {
	switch a.pair {
	case stripe:
		return []string{"payment_intent.succeeded", "payment_intent.payment_failed", "payment_intent.canceled", "payment_intent.requires_action", "payment_intent.amount_capturable_updated", "checkout.session.completed", "checkout.session.expired", "customer.subscription.created", "customer.subscription.updated", "customer.subscription.deleted", "invoice.paid", "invoice.payment_failed", "invoice.created", "invoice.finalized", "invoice.voided", "refund.created", "charge.refunded", "charge.dispute.created", "charge.dispute.updated", "charge.dispute.closed", "payout.created", "payout.paid", "payout.failed"}
	case wechat:
		return []string{"TRANSACTION.SUCCESS"}
	case alipay:
		return []string{"TRADE_SUCCESS"}
	case "kyc_risk/persona":
		return []string{"inquiry.approved", "inquiry.declined"}
	case "esign/docusign":
		return []string{"envelope-completed", "envelope-declined", "envelope-voided"}
	}
	if kind := fixtureTypes[a.pair]; kind != "" {
		return []string{kind}
	}
	return []string{}
}
func (a *adapter) fixtureType() string {
	if strings.HasPrefix(a.pair, "kyc_") || strings.HasPrefix(a.pair, "esign/") {
		return ""
	}
	return fixtureTypes[a.pair]
}
