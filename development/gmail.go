package development

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"mime"
	internet "net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
	"github.com/domainry/domainry-connector-sdk/mail"
)

func (w *wire) gmail(u *url.URL, body fields) (sdk.HTTPResponse, error) {
	s := w.state
	path := strings.TrimPrefix(u.Path, "/gmail/v1/users/me/")
	history := s.gmailHistory(len(s.Mailbox))
	switch path {
	case "watch":
		s.Watching = true
		return reply(200, fields{"historyId": history, "expiration": strconv.FormatInt((s.Clock+7*86400)*1000, 10)})
	case "stop":
		s.Watching = false
		return reply(200, fields{})
	case "profile":
		return reply(200, fields{"emailAddress": "owner@example.invalid", "historyId": history, "messagesTotal": len(s.Mailbox)})
	case "messages/send":
		raw, err := base64.RawURLEncoding.DecodeString(textField(body, "raw"))
		if err != nil {
			return sdk.HTTPResponse{}, err
		}
		msg, err := internet.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			return sdk.HTTPResponse{}, err
		}
		to, err := msg.Header.AddressList("To")
		if err != nil {
			return sdk.HTTPResponse{}, err
		}
		text, err := io.ReadAll(msg.Body)
		if err != nil {
			return sdk.HTTPResponse{}, err
		}
		subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
		if err != nil {
			return sdk.HTTPResponse{}, err
		}
		id := s.id("msg")
		thread := textField(body, "threadId")
		if thread == "" {
			thread = id
		}
		info := mail.Summary{ID: id, ThreadID: thread, InternetMessageID: msg.Header.Get("Message-ID"), From: []mail.Address{{Address: "owner@example.invalid"}}, To: []mail.Address{}, CC: []mail.Address{}, ReplyTo: []mail.Address{}, Subject: subject, SentAt: time.Unix(s.Clock, 0).UTC().Format(time.RFC3339), IsDraft: new(bool), MetadataComplete: true}
		for _, v := range to {
			info.To = append(info.To, mail.Address{Address: v.Address})
		}
		if err := s.receive(letter{Message: mail.Message{Summary: info, Body: mail.Body{Text: string(text), Complete: true, OmittedReasons: []string{}}}}); err != nil {
			return sdk.HTTPResponse{}, err
		}
		w.record(fmt.Sprintf("%d recipients", len(to)), "", len(text))
		return reply(200, fields{"id": id, "threadId": thread, "labelIds": []string{"SENT"}})
	case "messages":
		q := u.Query()
		if q.Get("pageToken") != "" {
			return sdk.HTTPResponse{}, denied
		}
		list := []fields{}
		limit, _ := strconv.Atoi(q.Get("maxResults"))
		for i := len(s.Mailbox) - 1; i >= 0; i-- {
			m := s.Mailbox[i].Message
			v := m.Summary
			if q.Get("labelIds") != "" && q.Get("labelIds") != gmailLabel(v) {
				continue
			}
			if !strings.Contains(strings.ToLower(v.Subject+" "+m.Body.Text), strings.ToLower(q.Get("q"))) {
				continue
			}
			list = append(list, fields{"id": v.ID, "threadId": v.ThreadID})
			if len(list) == limit {
				break
			}
		}
		return reply(200, fields{"messages": list, "resultSizeEstimate": len(list)})
	}
	if strings.HasPrefix(path, "messages/") {
		item := s.findMail(strings.TrimPrefix(path, "messages/"))
		if item == nil || u.Query().Get("format") == "raw" {
			return sdk.HTTPResponse{}, denied
		}
		m := item.Message
		v := m.Summary
		return reply(200, fields{"id": v.ID, "threadId": v.ThreadID, "labelIds": []string{gmailLabel(v)}, "payload": fields{"mimeType": "text/plain", "headers": []fields{{"name": "Subject", "value": v.Subject}, {"name": "Message-ID", "value": v.InternetMessageID}}, "body": fields{"size": len(m.Body.Text), "data": base64.RawURLEncoding.EncodeToString([]byte(m.Body.Text))}}})
	}
	return sdk.HTTPResponse{}, denied
}
func gmailLabel(v mail.Summary) string {
	if len(v.From) > 0 && v.From[0].Address == "owner@example.invalid" {
		return "SENT"
	}
	return "INBOX"
}

// Gmail uses decimal watermarks, not positional offsets. Integration assigns
// a fresh namespace on bootstrap and reset. The same mailbox revision must
// appear in watch, profile, push and history, even across process restarts.
func (s *state) gmailBaseRevision() uint64 {
	sum := sha256.Sum256([]byte("gmail.history/" + s.Namespace))
	return (binary.BigEndian.Uint64(sum[:8]) >> 2) + 1
}
func (s *state) gmailHistory(position int) string {
	return strconv.FormatUint(s.gmailBaseRevision()+uint64(position), 10)
}
