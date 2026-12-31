package development

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	sdk "github.com/domainry/domainry-connector-sdk"
)

const (
	slack   = "collaboration/slack"
	smtp    = "email/smtp"
	webhook = "webhook/http"
	s3      = "file_storage/s3"
	host    = "capture.invalid"
	origin  = "https://" + host
)

func supports(pair, op string) bool {
	if recordOperation(pair, op) || outbound(pair, op) || mailboxOperation(pair, op) {
		return true
	}
	switch pair {
	case graph, googleCalendar, workspace:
		return calendarOps[op] || pair == workspace && strings.HasPrefix(op, "gmail_")
	case stripe:
		return stripeOperations[op]
	case slack:
		return op == "send_message"
	case smtp:
		return op == "send_email" || op == "send_file_email" || op == "send_security_email"
	case webhook:
		return op == "send"
	case wechat:
		return op == "create_jsapi_payment_order"
	case knowledge:
		return op == "document_status" || op == "put_document" || op == "delete_document"
	case pdf:
		return op == "render_pdf"
	case localFiles, s3:
		return op == "put_text" || op == "get_text" || op == "delete"
	}
	return false
}

func settings(pair string) (map[string]any, map[string]string) {
	switch pair {
	case calCom, calendly:
		return fields{"base_url": loopback}, map[string]string{"access_token": "offline"}
	case "accounting/quickbooks":
		return fields{"base_url": loopback, "company_id": "local"}, map[string]string{"access_token": "offline"}
	case "logistics/dhl":
		return fields{"base_url": origin}, map[string]string{"api_key": "offline", "api_secret": "offline"}
	case "logistics/ups", "logistics/fedex":
		return fields{"base_url": origin}, map[string]string{"access_token": "offline"}
	case "logistics/shopify_fulfillment":
		return fields{"shop_domain": "127.0.0.1"}, map[string]string{"access_token": "offline"}
	case wechat:
		return map[string]any{"base_url": origin, "app_id": "local", "merchant_id": "local", "merchant_serial_no": "local", "notify_url": origin + "/notify", "currency": "CNY"}, nil
	case graph:
		return map[string]any{"tenant_id": "tenant", "graph_base_url": loopback + "/v1.0", "token_url": loopback + "/tenant/oauth2/v2.0/token", "timeout_seconds": 30}, map[string]string{"access_token": "offline", "channel_token": "offline"}
	case googleCalendar, workspace:
		return map[string]any{"calendar_id": "primary", "base_url": loopback, "api_base_url": loopback, "gmail_base_url": loopback, "token_url": loopback + "/token"}, map[string]string{"access_token": "offline", "channel_token": "offline"}
	case stripe:
		return map[string]any{"base_url": origin, "currency": "USD"}, map[string]string{"api_key": "offline"}
	case slack:
		return map[string]any{"api_base_url": "http://127.0.0.1/api"}, map[string]string{"bot_token": "offline"}
	case smtp:
		return map[string]any{"host": host, "from_email": "preview@example.invalid"}, nil
	case webhook:
		return map[string]any{"url": origin + "/outbound"}, nil
	case knowledge:
		return map[string]any{"base_url": origin, "team_id": "local", "kb_id": "local"}, map[string]string{"api_key": "offline"}
	case localFiles:
		return map[string]any{"storage_root": "/scenario", "allow_delete": true}, nil
	case s3:
		return map[string]any{"endpoint": origin, "region": "us-east-1", "bucket": "development", "path_style": true, "allow_delete": true}, map[string]string{"access_key_id": "offline", "secret_access_key": "offline"}
	}
	return nil, nil
}

type message struct {
	Digest      string         `json:"digest,omitempty"`
	Detail      *messageDetail `json:"detail,omitempty"`
	Source      string         `json:"source,omitempty"`
	Sequence    int64          `json:"sequence"`
	Operation   string         `json:"operation"`
	Destination string         `json:"destination,omitempty"`
	Text        string         `json:"text,omitempty"`
	Bytes       int            `json:"bytes"`
	Created     int64          `json:"created"`
}
type object struct {
	Content string `json:"content"`
	Type    string `json:"type"`
}
type state struct {
	FormSubmissions int                         `json:"form_submissions,omitempty"`
	SyncHistory     map[string][]string         `json:"sync_history,omitempty"`
	Slots           map[string]slot             `json:"slots,omitempty"`
	Watching        bool                        `json:"watching,omitempty"`
	Flows           map[string]*flow            `json:"flows,omitempty"`
	Records         map[string]collection       `json:"records,omitempty"`
	Fault           string                      `json:"fault,omitempty"`
	Samples         map[string]sample           `json:"samples,omitempty"`
	Mailbox         []letter                    `json:"mailbox,omitempty"`
	Calendars       map[string]map[string]entry `json:"calendars,omitempty"`
	Namespace       string                      `json:"namespace"`
	Clock           int64                       `json:"clock"`
	Payments        *ledger                     `json:"payments,omitempty"`
	Events          []event                     `json:"events,omitempty"`
	Version         int                         `json:"version"`
	Pair            string                      `json:"pair"`
	Sequence        int64                       `json:"sequence"`
	Inbox           []message                   `json:"inbox,omitempty"`
	Objects         map[string]object           `json:"objects,omitempty"`
}

func decode(data []byte, pair string) (*state, error) {
	s := &state{Version: 1, Pair: pair}
	if len(data) > 0 {
		*s = state{}
		if json.Unmarshal(data, s) != nil || s.Version != 1 || s.Pair != pair {
			return nil, denied
		}
	}
	s.trimInbox()
	return s, nil
}

// No client, endpoint resolver, AWS credential chain or underlying transport.
type wire struct {
	digest          string
	journalKey      string
	scope           sdk.Connection
	duplicate       *message
	conflict        bool
	project         projectData
	graphZones      []fields
	console, key    string
	notificationKey notificationKey
	wallet          *walletSigner
	source          string
	state           *state
	observed        bool
	op              string
}

func (w *wire) ExecuteSQL(context.Context, sdk.SQLRequest) (sdk.SQLResult, error) {
	return sdk.SQLResult{}, denied
}

// The bounded outbox is also the idempotency window. Revalidate every
// request through its regular adapter and never re-store a duplicate body.
func (w *wire) captureSequence() int64 {
	if w.duplicate != nil {
		return w.duplicate.Sequence
	}
	return w.state.Sequence + 1
}
func (w *wire) record(dest, text string, n int) {
	if old := w.duplicate; old != nil {
		w.observed = true
		w.conflict = old.Digest != w.digest || old.Destination != dest
		return
	}
	s := w.state
	s.Sequence++
	if len(dest) > 128 {
		dest = ""
	}
	if len(text) > 2048 || !utf8.ValidString(text) {
		text = ""
	}
	s.Inbox = append(s.Inbox, message{Digest: w.digest, Source: w.source, Sequence: s.Sequence, Operation: w.op, Destination: dest, Text: text, Bytes: n, Created: time.Now().UTC().UnixMilli()})
	if len(s.Inbox) > 100 {
		s.Inbox = s.Inbox[len(s.Inbox)-100:]
	}
	w.observed = true
}

func (w *wire) SendSMTP(ctx context.Context, r sdk.SMTPRequest) (sdk.SMTPResult, error) {
	if err := ctx.Err(); err != nil {
		return sdk.SMTPResult{}, err
	}
	if w.state == nil || w.state.Pair != smtp || w.observed || r.Host != host || r.Username != "" || r.SecretPassword != "" || r.ProbeOnly || len(r.Recipients) == 0 {
		return sdk.SMTPResult{}, denied
	}
	if w.op == "send_security_email" {
		addr, err := mail.ParseAddress(r.Recipients[0])
		if err != nil || len(r.Recipients) != 1 || !strings.HasSuffix(addr.Address, "@example.invalid") {
			return sdk.SMTPResult{}, denied
		}
		w.record("", "", 0)
	} else {
		w.record(fmt.Sprintf("%d recipients", len(r.Recipients)), "", len(r.Message))
	}
	return sdk.SMTPResult{Accepted: true, Connected: true}, nil
}

func (w *wire) RoundTripHTTP(ctx context.Context, r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	if err := ctx.Err(); err != nil {
		return sdk.HTTPResponse{}, err
	}
	if w.notificationKey != nil && r.Method == "GET" && r.URL == localJWKS {
		return w.notificationKey.document()
	}
	if w.state != nil && syncOperation(w.state.Pair, w.op) {
		return w.syncRequest(r)
	}
	if w.state != nil && w.state.Pair == graph {
		return w.graphRequest(r)
	}
	if w.state != nil && (w.state.Pair == googleCalendar || w.state.Pair == workspace) {
		return w.googleRequest(r)
	}
	if w.state == nil || w.observed {
		return sdk.HTTPResponse{}, denied
	}
	if logisticsRead(w.state.Pair, w.op) {
		return w.logisticsRequest(r)
	}
	switch w.state.Pair {
	case calCom, calendly:
		return w.eventTypesRequest(r)
	case "accounting/quickbooks":
		return w.bookRequest(r)
	case wechat:
		return w.jsapi(r)
	case knowledge:
		return w.document(r)
	case stripe:
		return w.stripeRequest(r)
	case slack:
		if r.Method != "POST" || r.URL != "http://127.0.0.1/api/chat.postMessage" || strings.Join(r.SecretHeaders["Authorization"], "") != "Bearer offline" {
			return sdk.HTTPResponse{}, denied
		}
		var m struct{ Channel, Text string }
		if json.Unmarshal(r.Body, &m) != nil || m.Channel == "" {
			return sdk.HTTPResponse{}, denied
		}
		seq := w.captureSequence()
		w.record(fingerprint(m.Channel), safeReference(m.Text), len(r.Body))
		return sdk.HTTPResponse{StatusCode: 200, Body: []byte(fmt.Sprintf(`{"ok":true,"ts":"1700000000.%06d"}`, seq))}, nil
	case webhook:
		if r.Method != "POST" || r.URL != origin+"/outbound" || len(r.SecretHeaders) != 0 {
			return sdk.HTTPResponse{}, denied
		}
		w.record("", "", len(r.Body))
		return sdk.HTTPResponse{StatusCode: 204}, nil
	case s3:
		return w.storage(r)
	}
	return sdk.HTTPResponse{}, denied
}
func (w *wire) storage(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "https" || u.Host != host && u.Host != "development."+host || u.Path == "" {
		return sdk.HTTPResponse{}, denied
	}
	if w.state.Objects == nil {
		w.state.Objects = map[string]object{}
	}
	w.observed = true
	switch r.Method {
	case "PUT":
		if !utf8.Valid(r.Body) {
			return sdk.HTTPResponse{}, errors.New("only text objects are supported")
		}
		w.state.Objects[u.Path] = object{string(r.Body), strings.Join(r.Headers["Content-Type"], "")}
	case "GET":
		v, ok := w.state.Objects[u.Path]
		if !ok {
			return sdk.HTTPResponse{StatusCode: 404}, nil
		}
		return sdk.HTTPResponse{StatusCode: 200, Body: []byte(v.Content), Headers: map[string][]string{"Content-Type": {v.Type}}}, nil
	case "DELETE":
		delete(w.state.Objects, u.Path)
	default:
		return sdk.HTTPResponse{}, denied
	}
	return sdk.HTTPResponse{StatusCode: 200}, nil
}
