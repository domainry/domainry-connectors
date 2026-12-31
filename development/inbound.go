package development

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

// One supported event family per explicit fixture. Only the fields below
// can be provided by the actor, never a signing envelope or endpoint.
type inbound struct {
	newSubmission bool
	Reference     string   `json:"reference"`
	Text          string   `json:"text,omitempty"`
	Answers       []fields `json:"answers,omitempty"`
}

var fixtureTypes = map[string]string{
	workspace: "gmail.notification", "collaboration/teams": "created", "collaboration/microsoft_365": "created",
	"lead_source/tally": "form_response", "website_form/tally": "form_response", "customer_feedback/typeform": "form_response",
	slack: "message", "collaboration/discord": "interaction", "collaboration/feishu": "im.message.receive_v1", "feishu_collaboration/feishu": "im.message.receive_v1",
	"feishu_mail/feishu": "feishu_mail.message.notification", feishuCalendar: "feishu.calendar.event.created",
	"ecommerce/shopify": "orders.create", "logistics/shopify_fulfillment": "fulfillments.create",
	"delivery_operations/linear": "issue.create", "accounting/quickbooks": "data_change.invoice.create", "support/zendesk": "ticket.created",
	"social_message/facebook_messenger": "message", "whatsapp/meta_cloud_api": "message", "telephony/twilio": "message.status.delivered",
	"event_webinar/zoom_webinar": "webinar.started", calCom: "booking_created", calendly: "invitee.created", googleCalendar: "calendar_events.exists",
	"kyc_risk/persona": "inquiry.approved", "esign/docusign": "envelope-completed",
}

func (s *state) fixture(seed inbound) error {
	ref := strings.TrimSpace(seed.Reference)
	kind := fixtureTypes[s.Pair]
	if ref == "" || len(ref) > 128 || len(seed.Text) > 4096 || kind == "" {
		return denied
	}
	var appointment slot
	switch s.Pair {
	case calCom, calendly, feishuCalendar, googleCalendar:
		var err error
		appointment, err = s.incomingAppointment(ref, seed.Text)
		if err != nil {
			return err
		}
	}
	id := s.id("evt")
	stamp := time.Unix(s.Clock, 0).UTC().Format(time.RFC3339)
	var body fields
	switch s.Pair {
	case workspace:
		if err := s.inboundMail(id, seed.Text); err != nil {
			return err
		}
		data, _ := json.Marshal(fields{"emailAddress": "owner@example.invalid", "historyId": json.Number(s.gmailHistory(len(s.Mailbox)))})
		body = fields{"subscription": localSubscription, "message": fields{"messageId": id, "publishTime": stamp, "data": base64.StdEncoding.EncodeToString(data)}}
	case "collaboration/teams", "collaboration/microsoft_365":
		body = fields{"changeType": "created", "id": id, "resource": ref, "subscriptionId": "local"}
	case "lead_source/tally", "website_form/tally":
		// The form response identity is the selected development target's
		// external reference. The event envelope keeps its own generated ID.
		// This lets Integration resolve the event back to the same business
		// record instead of leaving it in resource_link_pending.
		response := ref
		if seed.newSubmission {
			response = s.id("submission")
		}
		data := fields{"responseId": response, "formId": ref, "fields": seed.Answers}
		if s.Pair == "website_form/tally" {
			data["submissionId"] = response
		}
		body = fields{"eventId": id, "eventType": "FORM_RESPONSE", "createdAt": stamp, "data": data}
	case "customer_feedback/typeform":
		body = fields{"event_id": id, "event_type": kind, "form_response": fields{"form_id": ref, "token": id, "submitted_at": stamp, "answers": seed.Answers}}
	case slack:
		body = fields{"type": "event_callback", "event_id": id, "event": fields{"type": kind, "channel": ref, "user": "U_LOCAL", "text": seed.Text, "ts": fmt.Sprintf("%d.000001", s.Clock)}}
	case "collaboration/discord":
		body = fields{"id": id, "type": 2, "channel_id": ref, "data": fields{"name": seed.Text}}
	case "collaboration/feishu", "feishu_collaboration/feishu", feishuCalendar, "feishu_mail/feishu":
		content, _ := json.Marshal(fields{"text": seed.Text})
		payload := fields{"message": fields{"message_id": id, "chat_id": ref, "message_type": "text", "content": string(content)}}
		native := kind
		if s.Pair == feishuCalendar {
			native = "calendar.calendar.event.changed_v4"
			payload = fields{"calendar_id": "primary", "calendar_event_id": ref, "change_type": "create", "user_id_list": []fields{{"open_id": "local"}}}
		}
		if s.Pair == "feishu_mail/feishu" {
			if err := s.inboundMail(ref, seed.Text); err != nil {
				return err
			}
			native = "mail.user_mailbox.event.message_received_v1"
			payload = fields{"mail_address": "owner@example.invalid", "message_id": ref}
		}
		body = fields{"schema": "2.0", "header": fields{"event_id": id, "event_type": native}, "event": payload}
	case "ecommerce/shopify", "logistics/shopify_fulfillment":
		body = fields{"id": ref, "created_at": stamp, "name": seed.Text}
	case "delivery_operations/linear":
		if row := s.collection("tasks")[ref]; row == nil {
			s.collection("tasks")[ref] = fields{"id": ref, "identifier": "DEV-" + ref, "title": seed.Text}
		} else {
			seed.Text = textField(row, "title")
		}
		body = fields{"action": "create", "type": "Issue", "data": fields{"id": ref, "title": seed.Text}}
	case "support/zendesk":
		// Unlinked browser events carry a client-generated correlation key.
		// Allocate a numeric Zendesk ticket once without exposing that key.
		tickets := s.collection("tickets")
		n, err := strconv.ParseInt(ref, 10, 64)
		if err != nil || n <= 0 || n > 9007199254740991 || strconv.FormatInt(n, 10) != ref {
			links := s.collection("ticket_refs")
			key := fingerprint(ref)
			ref = textField(links[key], "id")
			if ref == "" {
				ref = s.newRecordNumber(tickets)
				links[key] = fields{"id": ref}
			}
			n, err = strconv.ParseInt(ref, 10, 64)
			if err != nil {
				return denied
			}
		}
		ticket := tickets[ref]
		if ticket == nil {
			ticket = fields{"id": n, "subject": seed.Text, "status": "new"}
			tickets[ref] = ticket
		}
		body = fields{"id": id, "type": kind, "detail": fields{"id": ticket["id"], "subject": ticket["subject"], "status": ticket["status"]}}
	case "accounting/quickbooks":
		body = fields{"eventNotifications": []fields{{"realmId": "local", "dataChangeEvent": fields{"entities": []fields{{"name": "Invoice", "operation": "Create", "id": ref, "lastUpdated": stamp}}}}}}
	case "kyc_risk/persona", "esign/docusign":
		return denied // generated only from a workflow transition
	case "social_message/facebook_messenger":
		body = fields{"object": "page", "entry": []fields{{"messaging": []fields{{"sender": fields{"id": ref}, "message": fields{"mid": id, "text": seed.Text}}}}}}
	case "whatsapp/meta_cloud_api":
		body = fields{"object": "whatsapp_business_account", "entry": []fields{{"changes": []fields{{"field": "messages", "value": fields{"messages": []fields{{"from": ref, "id": id, "type": "text", "text": fields{"body": seed.Text}}}}}}}}}
	case "telephony/twilio":
		body = fields{"sid": ref}
	case "event_webinar/zoom_webinar":
		body = fields{"event": kind, "payload": fields{"object": fields{"id": ref, "topic": seed.Text}}}
	case calCom:
		payload := appointment.native(calCom)
		payload["title"] = appointment.Title
		body = fields{"triggerEvent": "BOOKING_CREATED", "createdAt": stamp, "payload": payload}
	case calendly:
		event := appointment.native(calendly)
		body = fields{"event": kind, "created_at": stamp, "payload": fields{"uri": fmt.Sprint(event["uri"]) + "/invitees/" + url.PathEscape(ref), "event": event["uri"], "scheduled_event": event}}
	case googleCalendar:
		body = fields{"resource": ref}
	default:
		return denied
	}
	return s.appendEvent(id, kind, body)
}
func (s *state) appendEvent(id, kind string, value fields) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	s.Events = append(s.Events, event{ID: id, Type: kind, Body: raw})
	return nil
}

func (s *state) workflowEvent(f *flow) error {
	switch s.Pair {
	case "kyc_risk/persona":
		id := s.id("evt")
		kind := "inquiry." + f.Status
		return s.appendEvent(id, kind, fields{"data": fields{"type": kind, "id": id, "attributes": fields{"payload": fields{"data": fields{"type": "inquiry", "id": f.ID, "attributes": fields{"status": f.Status, "reference-id": f.Reference}}}}}})
	case "esign/docusign":
		kind := "envelope-" + f.Status
		return s.appendEvent(s.id("evt"), kind, fields{"event": kind, "data": fields{"envelopeId": f.ID}})
	}
	return nil
}

func (a *eventAdapter) signInbound(e event, at time.Time) ([]byte, map[string][]string, error) {
	body := e.Body
	headers := map[string][]string{}
	put := func(k, v string) { headers[k] = []string{v} }
	ts := strconv.FormatInt(at.Unix(), 10)
	digest := func(prefix string) []byte {
		mac := hmac.New(sha256.New, []byte(a.secret))
		mac.Write([]byte(prefix))
		mac.Write(body)
		return mac.Sum(nil)
	}
	base := func(prefix string) string { return base64.StdEncoding.EncodeToString(digest(prefix)) }
	hx := func(prefix string) string { return hex.EncodeToString(digest(prefix)) }
	switch a.pair {
	case workspace, "collaboration/teams", "collaboration/microsoft_365":
		return a.notification(e, at)
	case "customer_feedback/typeform":
		put("Typeform-Signature", "sha256="+base(""))
	case "lead_source/tally", "website_form/tally":
		put("Tally-Signature", base(""))
	case "accounting/quickbooks":
		put("intuit-signature", base(""))
	case "esign/docusign":
		put("X-DocuSign-Signature-1", base(""))
	case "support/zendesk":
		put("X-Zendesk-Webhook-Signature-Timestamp", ts)
		put("X-Zendesk-Webhook-Signature", base(ts))
	case "collaboration/discord":
		key := ed25519.NewKeyFromSeed([]byte(a.secret[:32]))
		put("X-Signature-Timestamp", ts)
		put("X-Signature-Ed25519", hex.EncodeToString(ed25519.Sign(key, append([]byte(ts), body...))))
	case slack:
		put("X-Slack-Request-Timestamp", ts)
		put("X-Slack-Signature", "v0="+hx("v0:"+ts+":"))
	case "event_webinar/zoom_webinar":
		put("X-Zm-Request-Timestamp", ts)
		put("X-Zm-Signature", "v0="+hx("v0:"+ts+":"))
	case "ecommerce/shopify", "logistics/shopify_fulfillment":
		put("X-Shopify-Topic", strings.ReplaceAll(e.Type, ".", "/"))
		put("X-Shopify-Webhook-Id", e.ID)
		put("X-Shopify-Shop-Domain", "local.myshopify.com")
		put("X-Shopify-Hmac-Sha256", base(""))
	case "whatsapp/meta_cloud_api", "social_message/facebook_messenger":
		put("X-Hub-Signature-256", "sha256="+hx(""))
	case "delivery_operations/linear":
		data, err := readInput(body)
		if err != nil {
			return nil, nil, err
		}
		data["webhookTimestamp"] = at.UnixMilli()
		body, _ = json.Marshal(data)
		put("Linear-Delivery", e.ID)
		put("Linear-Signature", hx(""))
	case calCom:
		put("x-cal-signature-256", hx(""))
	case "kyc_risk/persona", calendly:
		key := "Persona-Signature"
		if a.pair == calendly {
			key = "Calendly-Webhook-Signature"
		}
		put(key, "t="+ts+",v1="+hx(ts+"."))
	case googleCalendar:
		data, err := readInput(body)
		if err != nil {
			return nil, nil, err
		}
		put("X-Goog-Channel-Token", a.secret)
		put("X-Goog-Channel-ID", "local")
		put("X-Goog-Message-Number", e.ID)
		put("X-Goog-Resource-ID", textField(data, "resource"))
		put("X-Goog-Resource-State", "exists")
	case "telephony/twilio":
		data, err := readInput(body)
		if err != nil {
			return nil, nil, err
		}
		id := textField(data, "sid")
		form := url.Values{"MessageSid": {id}, "MessageStatus": {"delivered"}}
		body = []byte(form.Encode())
		mac := hmac.New(sha1.New, []byte(a.secret))
		mac.Write([]byte(origin + "/notify" + "MessageSid" + id + "MessageStatusdelivered"))
		put("X-Twilio-Signature", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	case "collaboration/feishu", "feishu_collaboration/feishu", feishuCalendar, "feishu_mail/feishu":
		key := sha256.Sum256([]byte(a.secret))
		block, err := aes.NewCipher(key[:])
		if err != nil {
			return nil, nil, err
		}
		iv := make([]byte, aes.BlockSize)
		if _, err := rand.Read(iv); err != nil {
			return nil, nil, err
		}
		padding := aes.BlockSize - len(body)%aes.BlockSize
		padded := append(bytes.Clone(body), bytes.Repeat([]byte{byte(padding)}, padding)...)
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(padded, padded)
		body, _ = json.Marshal(fields{"encrypt": base64.StdEncoding.EncodeToString(append(iv, padded...))})
		nonce := hex.EncodeToString(iv)
		sum := sha256.Sum256(append([]byte(ts+nonce+a.secret), body...))
		put("X-Lark-Request-Timestamp", ts)
		put("X-Lark-Request-Nonce", nonce)
		put("X-Lark-Signature", hex.EncodeToString(sum[:]))
	default:
		return nil, nil, denied
	}
	return body, headers, nil
}
func (a *eventAdapter) inboundSettings(r *sdk.VerifyWebhookRequest) {
	key := "webhook_secret"
	switch a.pair {
	case workspace:
		r.Connection.Config = fields{"gmail_pubsub_oidc_audience": localAudience, "gmail_pubsub_service_account": "local@example.invalid", "gmail_pubsub_subscription": localSubscription, "gmail_pubsub_jwks_url": localJWKS}
	case "collaboration/teams", "collaboration/microsoft_365":
		key = "client_state"
		r.Connection.Config = fields{"notification_jwks_url": localJWKS, "notification_audience": localAudience, "notification_issuer": origin}
	case slack:
		key = "signing_secret"
	case "collaboration/discord":
		priv := ed25519.NewKeyFromSeed([]byte(a.secret[:32]))
		r.Connection.Config = fields{"application_public_key": hex.EncodeToString(priv.Public().(ed25519.PublicKey))}
	case "accounting/quickbooks":
		key = "webhook_verifier_token"
	case calCom, calendly:
		key = "webhook_signing_key"
	case googleCalendar:
		key = "channel_token"
	case "whatsapp/meta_cloud_api", "social_message/facebook_messenger":
		key = "app_secret"
	case "telephony/twilio":
		key = "auth_token"
		r.Connection.Config = fields{"webhook_url": origin + "/notify"}
	case "collaboration/feishu", "feishu_collaboration/feishu", feishuCalendar, "feishu_mail/feishu":
		key = "encrypt_key"
	case "ecommerce/shopify", "logistics/shopify_fulfillment":
		r.Connection.Config = fields{"shop_domain": "local.myshopify.com"}
	}
	r.Secrets = map[string]string{key: a.secret}
}
