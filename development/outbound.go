package development

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
	"github.com/domainry/domainry-connectors/internal/accounting/journal"
)

func outbound(pair, op string) bool {
	switch pair {
	case "collaboration/dingtalk", "collaboration/discord", "collaboration/enterprise_wechat", "collaboration/feishu", "collaboration/google_workspace", "collaboration/line", "collaboration/line_works", "collaboration/microsoft_365", "collaboration/teams", "social_message/facebook_messenger", "whatsapp/meta_cloud_api":
		return op == "send_message"
	case "feishu_collaboration/feishu":
		return op == "send_message" || op == "collaboration_message_send"
	case "accounting/quickbooks", "accounting/freee", "accounting/money_forward":
		return op == "create_journal_entry"
	case "email/ses":
		return op == "send_security_email"
	case "notification/fcm", "notification/apns":
		return op == "send_native"
	case "notification/web_push":
		return op == "send"
	case "telephony/twilio":
		return op == "send_sms"
	case "iot_telemetry/mqtt", "iot_telemetry/aws_iot", "iot_telemetry/datadog_metrics":
		return op == "publish_telemetry"
	}
	return false
}
func fingerprint(value string) string {
	if value == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))[:16]
}

// Compare the complete request without putting sensitive fields in the preview.
// Keep numeric identifiers intact, and ignore JSON key order and whitespace.
func captureDigest(raw []byte) (string, error) {
	in, err := readInput(raw)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func validEntry(raw []byte, pair string) (string, error) {
	var in struct {
		Batch    string `json:"batch_key"`
		Key      string `json:"entry_key"`
		Date     string `json:"transaction_date"`
		Currency string
		Lines    []struct {
			Side       string
			Amount     int64
			Account    string `json:"account_id"`
			Tax        string `json:"tax_code"`
			Department string `json:"department_id"`
		}
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", denied
	}
	e := journal.Entry{BatchKey: in.Batch, EntryKey: in.Key, TransactionDate: in.Date, Currency: in.Currency}
	for _, l := range in.Lines {
		e.Lines = append(e.Lines, journal.Line{Side: l.Side, Amount: l.Amount, AccountID: l.Account, TaxCode: l.Tax, DepartmentID: l.Department})
	}
	entry, err := journal.Validate(e)
	if err != nil {
		return "", err
	}
	for _, line := range entry.Lines {
		if !journalAccount(pair, line.AccountID) || !chartContains("TaxCode", line.TaxCode) {
			return "", denied
		}
		if pair == "accounting/freee" && line.DepartmentID != "" {
			if id, err := strconv.ParseInt(line.DepartmentID, 10, 64); err != nil || id <= 0 {
				return "", denied
			}
		}
	}
	return entry.EntryKey, nil
}

// Capture at the operation boundary for providers requiring credentials,
// device crypto or a default cloud credential chain. No network client here.
func (w *wire) outbound(r sdk.CallRequest) (sdk.CallResult, error) {
	var in map[string]any
	var empty sdk.CallResult
	if json.Unmarshal(r.Payload, &in) != nil || in == nil {
		return empty, denied
	}
	get := func(key string) string { v, _ := in[key].(string); return strings.TrimSpace(v) }
	dest := get("recipient")
	body := get("message")
	if body == "" {
		body = get("text")
	}
	n := len(r.Payload)
	id := fmt.Sprintf("dev_%s_%d", w.state.Namespace, w.captureSequence())
	var receipt any
	switch w.state.Pair {
	case "accounting/freee", "accounting/money_forward":
		key, err := validEntry(r.Payload, w.state.Pair)
		if err != nil {
			return empty, err
		}
		dest = key
	case "notification/web_push":
		dest = get("subscription_id")
		if in["payload"] == nil || get("auth") != "" || get("endpoint") != "" || get("p256dh") != "" {
			return empty, denied
		}
	case "notification/apns", "notification/fcm":
		dest = get("device_token")
		if get("body") == "" && get("title") == "" {
			return empty, denied
		}
	case "email/ses":
		to, _ := in["to"].([]any)
		if len(to) != 1 || get("subject") == "" || get("text") == "" {
			return empty, denied
		}
		addr, _ := to[0].(string)
		a, err := mail.ParseAddress(addr)
		if err != nil || !strings.HasSuffix(a.Address, "@example.invalid") {
			return empty, denied
		}
		dest = "security"
		n = 0
		receipt = map[string]any{"accepted": true, "message_id": id}
	case "iot_telemetry/mqtt", "iot_telemetry/aws_iot", "iot_telemetry/datadog_metrics":
		dest = get("device_id")
		metrics, _ := in["metrics"].(map[string]any)
		if get("event_id") == "" || len(metrics) == 0 {
			return empty, denied
		}
		receipt = map[string]any{"accepted": true, "packet_id": (w.captureSequence()-1)%65535 + 1}
		if w.state.Pair == "iot_telemetry/datadog_metrics" {
			for _, v := range metrics {
				if _, ok := v.(float64); !ok {
					return empty, denied
				}
			}
			receipt = map[string]any{"accepted": true, "provider_response": map[string]any{"errors": []string{}}}
		}
	case "telephony/twilio":
		dest = get("to")
		if get("body") == "" {
			return empty, denied
		}
		receipt = map[string]any{"sid": id, "status": "queued", "to": dest}
	case "social_message/facebook_messenger":
		dest = get("recipient_id")
		if get("message") == "" {
			return empty, denied
		}
		receipt = map[string]string{"recipient_id": dest, "message_id": id}
	default:
		if body == "" {
			return empty, denied
		}
		if w.state.Pair == "whatsapp/meta_cloud_api" {
			receipt = map[string]any{"messaging_product": "whatsapp", "messages": []map[string]string{{"id": id}}}
		}
		if r.OperationKey == "collaboration_message_send" {
			if get("text") == "" {
				return empty, denied
			}
			receipt = map[string]string{"request_ref": r.RequestRef, "status": "accepted", "message_id": id, "accepted_at": time.Unix(w.state.Clock, 0).UTC().Format(time.RFC3339), "delivery": "unknown"}
		}
	}
	if dest == "" {
		return empty, denied
	}
	text := ""
	if w.op == "send_message" || w.op == "collaboration_message_send" {
		text = safeReference(body)
	}
	w.record(fingerprint(dest), text, n)
	out := sdk.CallResult{ResponseRef: id}
	if receipt != nil {
		out.Payload, _ = json.Marshal(receipt)
	}
	return out, nil
}
