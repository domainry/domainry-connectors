package development

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	sdk "github.com/domainry/domainry-connector-sdk"
	"github.com/domainry/domainry-connector-sdk/mail"
	"github.com/domainry/domainry-connector-sdk/mailattachment"
	"github.com/domainry/domainry-connector-sdk/mailwrite"
)

// These adapters share the SDK mailbox contract, so exercise its actual
// validation and receipt rules without implementing three OAuth protocols.
var syntax = map[string]string{workspace: mail.GmailSyntax, "microsoft_365/microsoft": mail.GraphSyntax, "feishu_mail/feishu": mail.FeishuSyntax}

type letter struct {
	Message     mail.Message      `json:"message"`
	Attachments map[string]string `json:"attachments,omitempty"`
}

func mailboxOperation(pair, op string) bool {
	if syntax[pair] == "" {
		return false
	}
	switch op {
	case "mail_list", "mail_read", "mail_send", "mail_reply", "mail_search", "mail_attachment_download":
		return true
	}
	return false
}

func (s *state) findMail(id string) *letter {
	for i := range s.Mailbox {
		if s.Mailbox[i].Message.Summary.ID == id {
			return &s.Mailbox[i]
		}
	}
	return nil
}
func (s *state) receive(l letter) error {
	info := l.Message.Summary
	if s.findMail(info.ID) != nil || len(info.From) == 0 {
		return denied
	}
	if err := l.Message.Validate(mail.ReadRequest{MessageID: info.ID, MaxBodyBytes: mail.MaximumBodyBytes}); err != nil {
		return err
	}
	for key, raw := range l.Attachments {
		if err := (mailattachment.DownloadRequest{MessageID: info.ID, AttachmentID: key}).Validate(); err != nil {
			return err
		}
		if _, err := base64.StdEncoding.DecodeString(raw); err != nil {
			return denied
		}
	}
	s.Mailbox = append(s.Mailbox, l)
	return nil
}

func (s *state) mail(r sdk.CallRequest) (any, error) {
	switch r.OperationKey {
	case "mail_send", "mail_reply":
		return s.writeMail(r)
	case "mail_list", "mail_search":
		return s.listMail(r)
	case "mail_read":
		var req mail.ReadRequest
		if json.Unmarshal(r.Payload, &req) != nil || req.Validate() != nil {
			return nil, denied
		}
		l := s.findMail(req.MessageID)
		if l == nil {
			return nil, denied
		}
		msg := l.Message
		if limit := req.BodyLimit(); len(msg.Body.Text) > limit {
			for limit > 0 && !utf8.RuneStart(msg.Body.Text[limit]) {
				limit--
			}
			msg.Body = mail.Body{Text: msg.Body.Text[:limit], OmittedReasons: []string{"body_limit"}}
		}
		return msg, msg.Validate(req)
	case "mail_attachment_download":
		var req mailattachment.DownloadRequest
		if json.Unmarshal(r.Payload, &req) != nil || req.Validate() != nil {
			return nil, denied
		}
		l := s.findMail(req.MessageID)
		if l == nil {
			return nil, denied
		}
		content, ok := l.Attachments[req.AttachmentID]
		if !ok {
			return nil, denied
		}
		raw, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			return nil, denied
		}
		result := mailattachment.DownloadResult{MessageID: req.MessageID, AttachmentID: req.AttachmentID, Size: int64(len(raw)), DataBase64: content}
		_, err = result.Decode(req)
		return result, err
	}
	return nil, denied
}

func (s *state) listMail(r sdk.CallRequest) (mail.MessagesPage, error) {
	out := mail.MessagesPage{Items: []mail.Summary{}, QuerySyntax: syntax[s.Pair], MailboxScope: "development_mailbox"}
	var page mail.PageRequest
	term := ""
	if r.OperationKey == "mail_search" {
		var req mail.SearchRequest
		if json.Unmarshal(r.Payload, &req) != nil || req.Validate() != nil || req.QuerySyntax != out.QuerySyntax {
			return out, denied
		}
		page.Limit, page.Cursor = req.Limit, req.Cursor
		term = strings.ToLower(strings.TrimSpace(req.Query))
	} else if json.Unmarshal(r.Payload, &page) != nil || page.Validate() != nil {
		return out, denied
	}
	n := page.Limit
	if n == 0 {
		n = mail.DefaultPageSize
	}
	start := len(s.Mailbox) - 1
	if page.Cursor != "" {
		for start >= 0 && s.Mailbox[start].Message.Summary.ID != page.Cursor {
			start--
		}
		if start < 0 {
			return out, denied
		}
	}
	out.Complete = true
	for i := start; i >= 0; i-- {
		m := s.Mailbox[i].Message
		if term != "" && !strings.Contains(strings.ToLower(m.Summary.Subject+" "+m.Body.Text), term) {
			continue
		}
		if len(out.Items) == n {
			out.Complete = false
			out.NextCursor = m.Summary.ID
			break
		}
		out.Items = append(out.Items, m.Summary)
	}
	return out, out.Validate(n)
}
func (s *state) writeMail(r sdk.CallRequest) (any, error) {
	var msg mailwrite.Message
	var replyTo, thread string
	if r.OperationKey == "mail_reply" {
		var req mailwrite.ReplyRequest
		if json.Unmarshal(r.Payload, &req) != nil || req.Validate() != nil {
			return nil, denied
		}
		original := s.findMail(req.MessageID)
		if original == nil || req.ValidateAgainst(original.Message.Summary) != nil {
			return nil, denied
		}
		msg, replyTo, thread = req.Message, req.MessageID, original.Message.Summary.ThreadID
		if thread == "" {
			thread = replyTo
		}
	} else {
		var req mailwrite.SendRequest
		if json.Unmarshal(r.Payload, &req) != nil || req.Validate() != nil {
			return nil, denied
		}
		msg = req.Message
	}
	id := s.id("msg")
	if thread == "" {
		thread = id
	}
	at := time.Unix(s.Clock, 0).UTC().Format(time.RFC3339)
	summary := mail.Summary{ID: id, ThreadID: thread, InternetMessageID: "<" + id + "@example.invalid>", From: []mail.Address{{Address: "owner@example.invalid"}}, To: msg.To, CC: msg.CC, ReplyTo: []mail.Address{}, Subject: msg.Subject, SentAt: at, IsDraft: new(bool), MetadataComplete: true}
	if err := s.receive(letter{Message: mail.Message{Summary: summary, Body: mail.Body{Text: msg.Text, Complete: true, OmittedReasons: []string{}}}}); err != nil {
		return nil, err
	}
	result := mailwrite.Result{RequestRef: r.RequestRef, Status: "accepted", Delivery: "unknown", InReplyToMessageID: replyTo, AcceptedAt: at}
	if syntax[s.Pair] != mail.GraphSyntax {
		result.MessageID, result.ThreadID = id, thread
	}
	w := wire{state: s, op: r.OperationKey}
	w.record(fmt.Sprintf("%d recipients", len(msg.To)+len(msg.CC)+len(msg.BCC)), "", len(msg.Text))
	return result, result.Validate(r.OperationKey, r.RequestRef, replyTo)
}

func (s *state) inboundMail(id, subject string) error {
	if s.findMail(id) != nil {
		return nil
	}
	summary := mail.Summary{ID: id, ThreadID: id, InternetMessageID: "<" + fingerprint(id) + "@example.invalid>", From: []mail.Address{{Address: "sender@example.invalid"}}, To: []mail.Address{{Address: "owner@example.invalid"}}, CC: []mail.Address{}, ReplyTo: []mail.Address{}, Subject: subject, SentAt: stampAt(s.Clock), IsDraft: new(bool), MetadataComplete: true}
	return s.receive(letter{Message: mail.Message{Summary: summary, Body: mail.Body{Text: subject, Complete: true, OmittedReasons: []string{}}}})
}
