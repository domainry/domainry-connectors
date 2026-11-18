package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"runtime"
	"strings"
	"time"

	connector "github.com/domainry/domainry-connector-sdk"
)

const (
	discordGatewayTaskKey      = "discord_gateway_messages"
	discordGatewayStateVersion = 1
	defaultGatewayIntents      = 512 | 4096 | 32768
	discordGatewayMessageLimit = 4 << 20
	discordGatewayResumeClose  = 4000
)

type discordGatewayState struct {
	SessionID        string `json:"session_id,omitempty"`
	Sequence         *int64 `json:"sequence,omitempty"`
	ResumeGatewayURL string `json:"resume_gateway_url,omitempty"`
	BotUserID        string `json:"bot_user_id,omitempty"`
	Processed        int64  `json:"processed"`
}

type discordGatewayEnvelope struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
	S  *int64          `json:"s"`
	T  string          `json:"t"`
}

func (*provider) Streams(connection connector.Connection) []connector.StreamDescriptor {
	if connection.Status != "active" || !discordConfigBool(connection.Config, "gateway_enabled", false) {
		return nil
	}
	return []connector.StreamDescriptor{{Key: discordGatewayTaskKey, StateVersion: discordGatewayStateVersion}}
}

func (p *provider) RunStream(ctx context.Context, request connector.StreamRequest, sink connector.StreamSink) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if sink == nil {
		return permanent("gateway.sink_required", "Discord Gateway stream sink is required")
	}
	if request.Connection.ConnectorKey != ConnectorKey || request.Connection.ProviderKey != ProviderKey || request.StreamKey != discordGatewayTaskKey || request.StateVersion != discordGatewayStateVersion {
		return permanent("gateway.request_invalid", "Discord Gateway stream request is invalid")
	}
	if err := p.ValidateConfig(request.Connection); err != nil {
		return err
	}
	webSockets, ok := p.transport.(connector.WebSocketTransport)
	if !ok {
		return permanent("gateway.transport_unavailable", "Runtime WebSocket transport is unavailable")
	}
	token := strings.TrimSpace(request.Secrets["bot_token"])
	if token == "" {
		return permanent("bot_token_required", "resolved Discord bot token is required")
	}
	state, err := decodeDiscordGatewayState(request.State)
	if err != nil {
		return err
	}
	gatewayURL := config(request.Connection, "gateway_url", defaultGateway)
	if state.ResumeGatewayURL != "" {
		gatewayURL = discordGatewayURL(state.ResumeGatewayURL)
	}
	if err := validateGatewayURL(gatewayURL); err != nil {
		state.SessionID, state.Sequence, state.ResumeGatewayURL = "", nil, ""
		gatewayURL = config(request.Connection, "gateway_url", defaultGateway)
		if err = validateGatewayURL(gatewayURL); err != nil {
			return err
		}
	}
	session, err := webSockets.OpenWebSocket(ctx, connector.WebSocketRequest{URL: gatewayURL, MaxMessageBytes: discordGatewayMessageLimit})
	if err != nil {
		return connector.RetryableError("discord.gateway_connect_failed", err)
	}
	sessionContext, cancelSession := context.WithCancel(ctx)
	receiveDone := make(chan struct{})
	messages := make(chan discordGatewayReceive, 1)
	receiverStarted := false
	defer func() {
		closeDiscordGateway(session, state.SessionID != "")
		cancelSession()
		if receiverStarted {
			<-receiveDone
		}
	}()

	helloContext, cancelHello := context.WithTimeout(ctx, 15*time.Second)
	hello, err := session.Receive(helloContext)
	cancelHello()
	if err != nil {
		return connector.RetryableError("discord.gateway_hello_failed", err)
	}
	heartbeatInterval, err := discordHeartbeatInterval(hello)
	if err != nil {
		return err
	}
	writeContext, cancelWrite := discordGatewayWriteContext(ctx, heartbeatInterval)
	err = sendDiscordGatewayStart(writeContext, session, state, token, intValue(request.Connection.Config["gateway_intents"], defaultGatewayIntents))
	cancelWrite()
	if err != nil {
		return connector.RetryableError("discord.gateway_start_failed", err)
	}

	receiverStarted = true
	go receiveDiscordGateway(sessionContext, session, messages, receiveDone)
	heartbeats := time.NewTimer(discordInitialHeartbeatDelay(heartbeatInterval, request.Connection.Key, request.Now))
	defer heartbeats.Stop()
	heartbeatAwaitingAcknowledgement := false
	sendHeartbeat := func() error {
		writeContext, cancelWrite := discordGatewayWriteContext(sessionContext, heartbeatInterval)
		err := sendDiscordHeartbeat(writeContext, session, state.Sequence)
		cancelWrite()
		if err != nil {
			return err
		}
		heartbeatAwaitingAcknowledgement = true
		resetDiscordHeartbeatTimer(heartbeats, heartbeatInterval)
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-heartbeats.C:
			if heartbeatAwaitingAcknowledgement {
				return connector.RetryableError("discord.gateway_heartbeat_timeout", fmt.Errorf("Discord Gateway heartbeat was not acknowledged"))
			}
			if err := sendHeartbeat(); err != nil {
				return connector.RetryableError("discord.gateway_heartbeat_failed", err)
			}
		case received := <-messages:
			if received.err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return connector.RetryableError("discord.gateway_receive_failed", received.err)
			}
			envelope, decodeErr := decodeDiscordGatewayEnvelope(received.message)
			if decodeErr != nil {
				return decodeErr
			}
			if envelope.S != nil {
				sequence := *envelope.S
				state.Sequence = &sequence
			}
			switch envelope.Op {
			case 0:
				events, dispatchErr := applyDiscordDispatch(&state, request.Connection.Key, envelope)
				if dispatchErr != nil {
					return dispatchErr
				}
				state.Processed += int64(len(events))
				if err := sink.Commit(ctx, discordGatewayCheckpoint(state, events)); err != nil {
					return err
				}
			case 1:
				// A server-requested heartbeat starts its own full acknowledgement
				// window. Reusing the old ticker boundary can otherwise declare a
				// timeout milliseconds after this heartbeat was sent.
				if err := sendHeartbeat(); err != nil {
					return connector.RetryableError("discord.gateway_heartbeat_failed", err)
				}
			case 7:
				return connector.RetryableError("discord.gateway_reconnect_requested", fmt.Errorf("Discord Gateway requested reconnect"))
			case 9:
				resumable := false
				if json.Unmarshal(envelope.D, &resumable) != nil {
					return permanent("gateway.invalid_session_payload", "Discord Gateway invalid-session payload is invalid")
				}
				if !resumable {
					state.SessionID, state.Sequence, state.ResumeGatewayURL, state.BotUserID = "", nil, "", ""
				}
				if err := sink.Commit(ctx, discordGatewayCheckpoint(state, nil)); err != nil {
					return err
				}
				return connector.RetryableError("discord.gateway_session_invalid", fmt.Errorf("Discord Gateway session is invalid"))
			case 11:
				heartbeatAwaitingAcknowledgement = false
			}
		}
	}
}

func discordGatewayWriteContext(parent context.Context, heartbeatInterval time.Duration) (context.Context, context.CancelFunc) {
	timeout := 10 * time.Second
	if half := heartbeatInterval / 2; half > 0 && half < timeout {
		timeout = half
	}
	if timeout < time.Second {
		timeout = time.Second
	}
	return context.WithTimeout(parent, timeout)
}

func discordInitialHeartbeatDelay(interval time.Duration, connectionKey string, now time.Time) time.Duration {
	// Discord requires jitter before the first heartbeat. A session-specific
	// deterministic value avoids a synchronized reconnect herd without relying
	// on package-global pseudo-random state.
	seed := uint64(now.UTC().UnixNano())
	for index := 0; index < len(connectionKey); index++ {
		seed = (seed ^ uint64(connectionKey[index])) * 1099511628211
	}
	permille := int64(50 + seed%900)
	return time.Duration(int64(interval) * permille / 1000)
}

func resetDiscordHeartbeatTimer(timer *time.Timer, interval time.Duration) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(interval)
}

type discordGatewayReceive struct {
	message connector.WebSocketMessage
	err     error
}

func receiveDiscordGateway(ctx context.Context, session connector.WebSocketSession, output chan<- discordGatewayReceive, done chan<- struct{}) {
	defer close(done)
	for {
		message, err := session.Receive(ctx)
		select {
		case output <- discordGatewayReceive{message: message, err: err}:
		case <-ctx.Done():
			return
		}
		if err != nil {
			return
		}
	}
}

func discordHeartbeatInterval(message connector.WebSocketMessage) (time.Duration, error) {
	envelope, err := decodeDiscordGatewayEnvelope(message)
	if err != nil || envelope.Op != 10 {
		return 0, permanent("gateway.hello_invalid", "Discord Gateway did not send a valid HELLO")
	}
	payload := struct {
		HeartbeatInterval int64 `json:"heartbeat_interval"`
	}{}
	if json.Unmarshal(envelope.D, &payload) != nil || payload.HeartbeatInterval < 1000 || payload.HeartbeatInterval > 120000 {
		return 0, permanent("gateway.heartbeat_invalid", "Discord Gateway heartbeat interval is invalid")
	}
	return time.Duration(payload.HeartbeatInterval) * time.Millisecond, nil
}

func sendDiscordGatewayStart(ctx context.Context, session connector.WebSocketSession, state discordGatewayState, token string, intents int) error {
	if state.SessionID != "" && state.Sequence != nil {
		return sendDiscordGatewayJSON(ctx, session, map[string]any{"op": 6, "d": map[string]any{"token": token, "session_id": state.SessionID, "seq": *state.Sequence}})
	}
	return sendDiscordGatewayJSON(ctx, session, map[string]any{"op": 2, "d": map[string]any{
		"token": token, "intents": intents, "properties": map[string]string{"os": runtime.GOOS, "browser": "domainry", "device": "domainry"},
	}})
}

func sendDiscordHeartbeat(ctx context.Context, session connector.WebSocketSession, sequence *int64) error {
	var value any
	if sequence != nil {
		value = *sequence
	}
	return sendDiscordGatewayJSON(ctx, session, map[string]any{"op": 1, "d": value})
}

func sendDiscordGatewayJSON(ctx context.Context, session connector.WebSocketSession, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return session.Send(ctx, connector.WebSocketMessage{Type: connector.WebSocketMessageText, Data: raw})
}

func decodeDiscordGatewayEnvelope(message connector.WebSocketMessage) (discordGatewayEnvelope, error) {
	if message.Type != connector.WebSocketMessageText || len(message.Data) == 0 {
		return discordGatewayEnvelope{}, permanent("gateway.message_invalid", "Discord Gateway message must be non-empty JSON text")
	}
	envelope := discordGatewayEnvelope{}
	decoder := json.NewDecoder(strings.NewReader(string(message.Data)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&envelope) != nil || decoder.Decode(&struct{}{}) != io.EOF || envelope.Op < 0 || len(envelope.D) == 0 {
		return discordGatewayEnvelope{}, permanent("gateway.message_invalid", "Discord Gateway message is invalid")
	}
	return envelope, nil
}

func decodeDiscordGatewayState(raw json.RawMessage) (discordGatewayState, error) {
	state := discordGatewayState{}
	if len(raw) == 0 || string(raw) == "null" {
		return state, nil
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&state) != nil || decoder.Decode(&struct{}{}) != io.EOF || state.Processed < 0 || (state.SessionID == "") != (state.Sequence == nil) {
		return discordGatewayState{}, permanent("gateway.state_invalid", "Discord Gateway state is invalid")
	}
	return state, nil
}

func applyDiscordDispatch(state *discordGatewayState, connectionKey string, envelope discordGatewayEnvelope) ([]connector.BackgroundEvent, error) {
	switch envelope.T {
	case "READY":
		ready := struct {
			SessionID        string `json:"session_id"`
			ResumeGatewayURL string `json:"resume_gateway_url"`
			User             struct {
				ID string `json:"id"`
			} `json:"user"`
		}{}
		if json.Unmarshal(envelope.D, &ready) != nil || strings.TrimSpace(ready.SessionID) == "" || strings.TrimSpace(ready.User.ID) == "" {
			return nil, permanent("gateway.ready_invalid", "Discord Gateway READY payload is invalid")
		}
		state.SessionID, state.ResumeGatewayURL, state.BotUserID = ready.SessionID, ready.ResumeGatewayURL, ready.User.ID
		return nil, nil
	case "RESUMED":
		return nil, nil
	case "MESSAGE_CREATE":
		event, keep, err := discordMessageEvent(connectionKey, state.BotUserID, envelope.D)
		if err != nil || !keep {
			return nil, err
		}
		return []connector.BackgroundEvent{event}, nil
	default:
		return nil, nil
	}
}

func discordMessageEvent(connectionKey, botUserID string, raw json.RawMessage) (connector.BackgroundEvent, bool, error) {
	payload := struct {
		ID        string `json:"id"`
		ChannelID string `json:"channel_id"`
		GuildID   string `json:"guild_id"`
		Content   string `json:"content"`
		Timestamp string `json:"timestamp"`
		WebhookID string `json:"webhook_id"`
		Author    struct {
			ID         string `json:"id"`
			Username   string `json:"username"`
			GlobalName string `json:"global_name"`
			Bot        bool   `json:"bot"`
		} `json:"author"`
		MessageReference struct {
			MessageID string `json:"message_id"`
			ChannelID string `json:"channel_id"`
		} `json:"message_reference"`
		Attachments []struct {
			ID       string `json:"id"`
			Filename string `json:"filename"`
			URL      string `json:"url"`
		} `json:"attachments"`
	}{}
	if json.Unmarshal(raw, &payload) != nil || payload.ID == "" || payload.ChannelID == "" || payload.Author.ID == "" {
		return connector.BackgroundEvent{}, false, permanent("gateway.message_create_invalid", "Discord MESSAGE_CREATE payload is invalid")
	}
	if payload.Author.Bot || payload.WebhookID != "" || payload.Author.ID == botUserID {
		return connector.BackgroundEvent{}, false, nil
	}
	body := strings.TrimSpace(payload.Content)
	if body == "" && len(payload.Attachments) != 0 {
		body = "[Discord attachment: " + strings.TrimSpace(payload.Attachments[0].Filename) + "]"
	}
	if body == "" {
		return connector.BackgroundEvent{}, false, nil
	}
	occurredAt := int64(0)
	if parsed, err := time.Parse(time.RFC3339Nano, payload.Timestamp); err == nil {
		occurredAt = parsed.UTC().UnixMilli()
	}
	tenantRef, threadKind := payload.GuildID, "public"
	if tenantRef == "" {
		tenantRef, threadKind = "direct", "direct"
	}
	normalized := map[string]any{
		"source": "gateway", "connection_key": connectionKey, "provider_tenant_ref": tenantRef, "message_id": payload.ID,
		"conversation_id": payload.ChannelID, "thread_id": payload.ChannelID, "parent_message_id": payload.MessageReference.MessageID,
		"thread_kind": threadKind, "external_user_ref": payload.Author.ID, "display_name": first(payload.Author.GlobalName, payload.Author.Username),
		"body": body, "provider_occurred_at": payload.Timestamp, "occurred_at": occurredAt, "guild_id": payload.GuildID,
		"channel_id": payload.ChannelID, "attachments": payload.Attachments,
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return connector.BackgroundEvent{}, false, permanent("gateway.message_create_invalid", "Discord MESSAGE_CREATE cannot be normalized")
	}
	return connector.BackgroundEvent{ExternalID: "discord:" + connectionKey + ":message:" + payload.ID, EventType: "discord.message.received", Payload: encoded}, true, nil
}

func discordGatewayCheckpoint(state discordGatewayState, events []connector.BackgroundEvent) connector.StreamCheckpoint {
	raw, _ := json.Marshal(state)
	phase := "connecting"
	if state.SessionID != "" {
		phase = "connected"
	}
	return connector.StreamCheckpoint{State: raw, Events: events, Progress: &connector.BackgroundProgress{
		Phase: phase, Unit: "message", CompletedUnits: state.Processed, InitializationComplete: state.SessionID != "",
	}}
}

func validateGatewayURL(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" || (parsed.Scheme != "ws" && parsed.Scheme != "wss") {
		return permanent("gateway_url_invalid", "valid Discord Gateway URL is required")
	}
	if parsed.Scheme == "ws" && isLoopback(parsed.Hostname()) {
		return nil
	}
	if parsed.Scheme != "wss" || !strings.EqualFold(parsed.Hostname(), "gateway.discord.gg") || strings.TrimRight(parsed.EscapedPath(), "/") != "" || parsed.Query().Get("v") != "10" || parsed.Query().Get("encoding") != "json" {
		return permanent("gateway_url_invalid", "official Discord Gateway v10 JSON endpoint or loopback WebSocket is required")
	}
	return nil
}

func discordGatewayURL(base string) string {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return base
	}
	query := parsed.Query()
	query.Set("v", "10")
	query.Set("encoding", "json")
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func closeDiscordGateway(session connector.WebSocketSession, resumable bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	close := connector.WebSocketClose{Code: 1000}
	if resumable {
		// Discord invalidates a resumable session on close codes 1000 and 1001.
		// An application code keeps the session available for the next fenced
		// generation to Resume from its last durable sequence.
		close = connector.WebSocketClose{Code: discordGatewayResumeClose, Reason: "resume"}
	}
	_ = session.Close(ctx, close)
}

func discordConfigBool(values map[string]any, key string, fallback bool) bool {
	value, ok := values[key]
	if !ok || value == nil {
		return fallback
	}
	parsed := strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
	if parsed == "true" || parsed == "1" {
		return true
	}
	if parsed == "false" || parsed == "0" {
		return false
	}
	return fallback
}

var _ connector.StreamProcessor = (*provider)(nil)
