package discord

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	connector "github.com/domainry/domainry-connector-sdk"
	"github.com/domainry/domainry-connector-sdk/contracttest"
)

type recordingTransport struct {
	requests          []connector.HTTPRequest
	responses         []connector.HTTPResponse
	errors            []error
	webSocketRequests []connector.WebSocketRequest
	session           connector.WebSocketSession
}

func (t *recordingTransport) RoundTripHTTP(_ context.Context, request connector.HTTPRequest) (connector.HTTPResponse, error) {
	t.requests = append(t.requests, request)
	i := len(t.requests) - 1
	var response connector.HTTPResponse
	if i < len(t.responses) {
		response = t.responses[i]
	}
	var err error
	if i < len(t.errors) {
		err = t.errors[i]
	}
	return response, err
}
func (*recordingTransport) ExecuteSQL(context.Context, connector.SQLRequest) (connector.SQLResult, error) {
	return connector.SQLResult{}, errors.New("unexpected SQL")
}
func (t *recordingTransport) OpenWebSocket(_ context.Context, request connector.WebSocketRequest) (connector.WebSocketSession, error) {
	t.webSocketRequests = append(t.webSocketRequests, request)
	if t.session == nil {
		return nil, errors.New("websocket fixture missing")
	}
	return t.session, nil
}

type gatewaySession struct {
	mu       sync.Mutex
	received []connector.WebSocketMessage
	sent     []connector.WebSocketMessage
	closed   bool
	close    connector.WebSocketClose
}

var errStopGatewayFixture = errors.New("stop gateway fixture")

type gatewayCaptureSink struct {
	checkpoints []connector.StreamCheckpoint
}

func (s *gatewayCaptureSink) Commit(_ context.Context, checkpoint connector.StreamCheckpoint) error {
	s.checkpoints = append(s.checkpoints, checkpoint)
	if len(checkpoint.Events) != 0 {
		return errStopGatewayFixture
	}
	return nil
}

func (s *gatewaySession) Send(_ context.Context, message connector.WebSocketMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, message)
	return nil
}
func (s *gatewaySession) Receive(ctx context.Context) (connector.WebSocketMessage, error) {
	for {
		s.mu.Lock()
		if len(s.received) != 0 {
			message := s.received[0]
			s.received = s.received[1:]
			s.mu.Unlock()
			return message, nil
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return connector.WebSocketMessage{}, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}
func (s *gatewaySession) Close(_ context.Context, close connector.WebSocketClose) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.close = close
	return nil
}

func TestDescriptorModeCredentialAndEndpointBoundary(t *testing.T) {
	adapter, err := New(&recordingTransport{})
	if err != nil {
		t.Fatal(err)
	}
	if err = contracttest.ValidateAdapter(adapter); err != nil {
		t.Fatal(err)
	}
	d := adapter.Descriptor()
	if d.ConnectorKey != ConnectorKey || d.ProviderKey != ProviderKey || len(d.Operations) != 2 || len(d.SecretFields) != 1 || d.SecretFields[0].Key != "bot_token" {
		t.Fatalf("descriptor=%+v", d)
	}
	modes := map[string]connector.OperationMode{}
	for _, operation := range d.Operations {
		modes[operation.Key] = operation.Mode
	}
	if modes[SendMessage.Key] != connector.ModeEnqueue || modes[TestConnection.Key] != connector.ModeCall {
		t.Fatalf("modes=%v", modes)
	}
	validator := adapter.(connector.ConfigValidator)
	for _, endpoint := range []string{defaultAPIBase, "https://discord.com/api/v10/", "http://localhost:8080"} {
		if err = validator.ValidateConfig(connection(endpoint)); err != nil {
			t.Fatalf("valid=%s err=%v", endpoint, err)
		}
	}
	for _, endpoint := range []string{"https://discord.com", "https://discord.com/api/v9", "https://discord.com/api/v10/custom", "https://discord.com.evil.test/api/v10", "http://discord.com/api/v10"} {
		if err = validator.ValidateConfig(connection(endpoint)); err == nil {
			t.Fatalf("invalid accepted=%s", endpoint)
		}
	}
}

func TestBotRequestsUseRuntimeOnlyAuthorizationAndNonce(t *testing.T) {
	transport := &recordingTransport{responses: []connector.HTTPResponse{{StatusCode: 200, Body: []byte(`{"id":"bot-1"}`)}, {StatusCode: 200, Body: []byte(`{"id":"message-1"}`)}}}
	adapter, _ := New(transport)
	testResult, err := adapter.Call(t.Context(), call(TestConnection.Key, TestConnection.ContractSHA256, connector.ModeCall, false, struct{}{}, ""))
	if err != nil || !strings.Contains(string(testResult.Payload), `"connected":true`) {
		t.Fatalf("test=%+v err=%v", testResult, err)
	}
	delivery, err := adapter.Call(t.Context(), call(SendMessage.Key, SendMessage.ContractSHA256, connector.ModeEnqueue, true, SendMessageInput{Recipient: "channel-1", Message: "Approved"}, "request-1"))
	if err != nil || delivery.ResponseRef != "discord:message-1" {
		t.Fatalf("delivery=%+v err=%v", delivery, err)
	}
	if transport.requests[0].URL != "http://localhost:8080/users/@me" || !strings.HasSuffix(transport.requests[1].URL, "/channels/channel-1/messages") {
		t.Fatalf("requests=%+v", transport.requests)
	}
	for _, request := range transport.requests {
		if request.SecretHeaders["Authorization"][0] != "Bot bot-secret" || strings.Contains(request.URL+string(request.Body), "bot-secret") {
			t.Fatalf("token leaked=%+v", request)
		}
	}
	body := string(transport.requests[1].Body)
	for _, want := range []string{`"content":"Approved"`, `"nonce":"request-1"`, `"enforce_nonce":true`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}
}

func TestWebhookVerifiesEd25519AndNormalizesIdentity(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	adapter, _ := New(&recordingTransport{})
	verifier := adapter.(connector.WebhookVerifier)
	verify := func(body string) (connector.VerifiedWebhook, error) {
		timestamp := "1780000000"
		signature := ed25519.Sign(privateKey, append([]byte(timestamp), []byte(body)...))
		return verifier.VerifyWebhook(t.Context(), connector.VerifyWebhookRequest{Connection: connector.Connection{Config: map[string]any{"application_public_key": hex.EncodeToString(publicKey)}}, Headers: map[string][]string{"X-Signature-Timestamp": {timestamp}, "X-Signature-Ed25519": {hex.EncodeToString(signature)}}, Body: []byte(body)})
	}
	event, err := verify(`{"id":"interaction-1","type":2,"member":{"user":{"id":"user-1","global_name":"Alice"}}}`)
	if err != nil || event.ExternalID != "discord:interaction-1" || event.ExternalIdentity == nil || event.ExternalIdentity.Subject != "user-1" || event.Security == nil || !event.Security.SignatureVerified {
		t.Fatalf("event=%+v err=%v", event, err)
	}
	ping, err := verify(`{"type":1}`)
	if err != nil || ping.EventType != "ping" || ping.Challenge != `{"type":1}` {
		t.Fatalf("ping=%+v err=%v", ping, err)
	}
	timestamp := "1780000000"
	bad := connector.VerifyWebhookRequest{Connection: connector.Connection{Config: map[string]any{"application_public_key": hex.EncodeToString(publicKey)}}, Headers: map[string][]string{"X-Signature-Timestamp": {timestamp}, "X-Signature-Ed25519": {hex.EncodeToString(make([]byte, ed25519.SignatureSize))}}, Body: []byte(`{"id":"x"}`)}
	if _, err = verifier.VerifyWebhook(t.Context(), bad); err == nil {
		t.Fatal("invalid signature accepted")
	}
}

func TestGatewayStreamIdentifiesFiltersBotsAndResumes(t *testing.T) {
	firstSession := &gatewaySession{received: []connector.WebSocketMessage{
		gatewayMessage(`{"op":10,"d":{"heartbeat_interval":45000},"s":null,"t":null}`),
		gatewayMessage(`{"op":0,"d":{"session_id":"session-1","resume_gateway_url":"ws://localhost:8081","user":{"id":"bot-1"}},"s":1,"t":"READY"}`),
		gatewayMessage(`{"op":0,"d":{"id":"message-bot","channel_id":"channel-1","guild_id":"guild-1","content":"ignore","timestamp":"2026-11-18T08:00:00Z","author":{"id":"bot-2","username":"Bot","bot":true}},"s":2,"t":"MESSAGE_CREATE"}`),
		gatewayMessage(`{"op":0,"d":{"id":"message-1","channel_id":"thread-1","guild_id":"guild-1","content":"Please help","timestamp":"2026-11-18T08:01:02.123Z","author":{"id":"user-1","username":"alice","global_name":"Alice"},"message_reference":{"message_id":"root-1","channel_id":"channel-1"}},"s":3,"t":"MESSAGE_CREATE"}`),
	}}
	transport := &recordingTransport{session: firstSession}
	adapter, err := New(transport)
	if err != nil {
		t.Fatal(err)
	}
	processor := adapter.(connector.StreamProcessor)
	current := gatewayConnection()
	if streams := processor.Streams(current); len(streams) != 1 || streams[0].Key != discordGatewayTaskKey || streams[0].StateVersion != discordGatewayStateVersion {
		t.Fatalf("streams=%+v", streams)
	}
	firstSink := &gatewayCaptureSink{}
	err = processor.RunStream(t.Context(), connector.StreamRequest{StreamKey: discordGatewayTaskKey, StateVersion: discordGatewayStateVersion, Connection: current, Secrets: map[string]string{"bot_token": "bot-secret"}, Now: time.Date(2026, 11, 18, 8, 1, 3, 0, time.UTC), Principal: connector.Principal{IsAuthenticated: true, WorkspaceID: "workspace-1"}}, firstSink)
	if !errors.Is(err, errStopGatewayFixture) {
		t.Fatalf("stream error=%v", err)
	}
	result := firstSink.checkpoints[len(firstSink.checkpoints)-1]
	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(result.Events) != 1 || result.Events[0].ExternalID != "discord:discord-primary:message:message-1" || result.Events[0].EventType != "discord.message.received" {
		t.Fatalf("events=%+v", result.Events)
	}
	var payload map[string]any
	if json.Unmarshal(result.Events[0].Payload, &payload) != nil || payload["thread_id"] != "thread-1" || payload["external_user_ref"] != "user-1" || payload["body"] != "Please help" || payload["provider_tenant_ref"] != "guild-1" {
		t.Fatalf("payload=%s", result.Events[0].Payload)
	}
	state, err := decodeDiscordGatewayState(result.State)
	if err != nil || state.SessionID != "session-1" || state.Sequence == nil || *state.Sequence != 3 || state.BotUserID != "bot-1" || state.Processed != 1 {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	if len(firstSession.sent) != 1 || !strings.Contains(string(firstSession.sent[0].Data), `"op":2`) || !strings.Contains(string(firstSession.sent[0].Data), `"token":"bot-secret"`) {
		t.Fatalf("identify=%+v", firstSession.sent)
	}
	if firstSession.close.Code != discordGatewayResumeClose || firstSession.close.Reason != "resume" {
		t.Fatalf("resumable Discord session closed with %+v", firstSession.close)
	}
	if len(transport.webSocketRequests) != 1 || strings.Contains(transport.webSocketRequests[0].URL, "bot-secret") || len(transport.webSocketRequests[0].SecretHeaders) != 0 {
		t.Fatalf("websocket request leaked token=%+v", transport.webSocketRequests)
	}

	secondSession := &gatewaySession{received: []connector.WebSocketMessage{
		gatewayMessage(`{"op":10,"d":{"heartbeat_interval":45000},"s":null,"t":null}`),
		gatewayMessage(`{"op":0,"d":{},"s":4,"t":"RESUMED"}`),
		gatewayMessage(`{"op":0,"d":{"id":"message-2","channel_id":"dm-1","content":"Still failing","timestamp":"2026-11-18T08:02:00Z","author":{"id":"user-1","username":"alice"}},"s":5,"t":"MESSAGE_CREATE"}`),
	}}
	transport.session = secondSession
	secondSink := &gatewayCaptureSink{}
	err = processor.RunStream(t.Context(), connector.StreamRequest{StreamKey: discordGatewayTaskKey, StateVersion: discordGatewayStateVersion, Connection: current, State: result.State, Secrets: map[string]string{"bot_token": "bot-secret"}, Now: time.Date(2026, 11, 18, 8, 2, 1, 0, time.UTC), Principal: connector.Principal{IsAuthenticated: true, WorkspaceID: "workspace-1"}}, secondSink)
	if !errors.Is(err, errStopGatewayFixture) || len(secondSink.checkpoints) == 0 {
		t.Fatalf("checkpoints=%+v err=%v", secondSink.checkpoints, err)
	}
	result = secondSink.checkpoints[len(secondSink.checkpoints)-1]
	if len(secondSession.sent) != 1 || !strings.Contains(string(secondSession.sent[0].Data), `"op":6`) || !strings.Contains(string(secondSession.sent[0].Data), `"session_id":"session-1"`) || !strings.Contains(string(secondSession.sent[0].Data), `"seq":3`) {
		t.Fatalf("resume=%+v", secondSession.sent)
	}
	if json.Unmarshal(result.Events[0].Payload, &payload) != nil || payload["provider_tenant_ref"] != "direct" || payload["thread_kind"] != "direct" {
		t.Fatalf("direct payload=%s", result.Events[0].Payload)
	}
}

func TestGatewayStreamRequiresActiveOptInAndRejectsUnsafeEndpoints(t *testing.T) {
	adapter, _ := New(&recordingTransport{})
	processor := adapter.(connector.StreamProcessor)
	connection := gatewayConnection()
	connection.Status = "inactive"
	if streams := processor.Streams(connection); len(streams) != 0 {
		t.Fatalf("inactive streams=%+v", streams)
	}
	connection.Status = "active"
	connection.Config["gateway_enabled"] = false
	if streams := processor.Streams(connection); len(streams) != 0 {
		t.Fatalf("disabled streams=%+v", streams)
	}
	validator := adapter.(connector.ConfigValidator)
	connection.Config["gateway_enabled"] = true
	for _, endpoint := range []string{"https://gateway.discord.gg", "ws://gateway.discord.gg/?v=10&encoding=json", "wss://discord.com/?v=10&encoding=json", "wss://gateway.discord.gg/?v=9&encoding=json"} {
		connection.Config["gateway_url"] = endpoint
		if err := validator.ValidateConfig(connection); err == nil {
			t.Fatalf("unsafe gateway accepted=%s", endpoint)
		}
	}
}

func TestGatewayStreamCancellationInterruptsReceiveAndClosesSession(t *testing.T) {
	session := &gatewaySession{received: []connector.WebSocketMessage{
		gatewayMessage(`{"op":10,"d":{"heartbeat_interval":45000},"s":null,"t":null}`),
	}}
	adapter, err := New(&recordingTransport{session: session})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- adapter.(connector.StreamProcessor).RunStream(ctx, connector.StreamRequest{
			StreamKey: discordGatewayTaskKey, StateVersion: discordGatewayStateVersion, Connection: gatewayConnection(),
			Secrets: map[string]string{"bot_token": "bot-secret"}, Now: time.Now().UTC(),
		}, &gatewayCaptureSink{})
	}()
	deadline := time.Now().Add(time.Second)
	for {
		session.mu.Lock()
		started := len(session.sent) != 0
		session.mu.Unlock()
		if started || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stream cancellation error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stream did not stop after cancellation")
	}
	session.mu.Lock()
	closed := session.closed
	session.mu.Unlock()
	if !closed {
		t.Fatal("gateway session was not closed")
	}
}

func TestGatewayHeartbeatUsesJitterAndAFullAcknowledgementWindow(t *testing.T) {
	interval := 45 * time.Second
	delay := discordInitialHeartbeatDelay(interval, "discord-primary", time.Date(2026, 11, 18, 8, 1, 3, 0, time.UTC))
	if delay < interval/20 || delay >= interval*19/20 {
		t.Fatalf("initial heartbeat delay=%s, want Discord jitter inside the interval", delay)
	}

	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	started := time.Now()
	resetDiscordHeartbeatTimer(timer, 20*time.Millisecond)
	select {
	case <-timer.C:
		if elapsed := time.Since(started); elapsed < 15*time.Millisecond {
			t.Fatalf("heartbeat acknowledgement window fired early after %s", elapsed)
		}
	case <-time.After(time.Second):
		t.Fatal("heartbeat acknowledgement window did not fire")
	}

	writeContext, cancel := discordGatewayWriteContext(t.Context(), interval)
	defer cancel()
	deadline, ok := writeContext.Deadline()
	if !ok || time.Until(deadline) > 10*time.Second || time.Until(deadline) < 9*time.Second {
		t.Fatalf("gateway write deadline=%v ok=%v", deadline, ok)
	}
}

func gatewayMessage(value string) connector.WebSocketMessage {
	return connector.WebSocketMessage{Type: connector.WebSocketMessageText, Data: []byte(value)}
}

func gatewayConnection() connector.Connection {
	return connector.Connection{Key: "discord-primary", ConnectorKey: ConnectorKey, ProviderKey: ProviderKey, Status: "active", Config: map[string]any{
		"api_base_url": "http://localhost:8080", "gateway_enabled": true, "gateway_url": "ws://localhost:8081", "gateway_intents": defaultGatewayIntents, "timeout_seconds": 15,
	}}
}

func TestValidationProviderPayloadAndFailureClassification(t *testing.T) {
	adapter, _ := New(&recordingTransport{})
	for _, input := range []SendMessageInput{{Message: "hello"}, {Recipient: "channel"}} {
		if _, err := adapter.Call(t.Context(), call(SendMessage.Key, SendMessage.ContractSHA256, connector.ModeEnqueue, true, input, "")); err == nil {
			t.Fatalf("invalid accepted=%+v", input)
		}
	}
	transport := &recordingTransport{responses: []connector.HTTPResponse{{StatusCode: 200, Body: []byte(`{"id":"custom"}`)}}}
	adapter, _ = New(transport)
	_, err := adapter.Call(t.Context(), call(SendMessage.Key, SendMessage.ContractSHA256, connector.ModeEnqueue, true, SendMessageInput{Recipient: "channel", Message: "fallback", ProviderPayload: map[string]any{"content": "custom", "flags": 4}}, ""))
	if err != nil || !strings.Contains(string(transport.requests[0].Body), `"flags":4`) {
		t.Fatalf("request=%+v err=%v", transport.requests, err)
	}
	for _, tc := range []struct {
		name         string
		response     connector.HTTPResponse
		transportErr error
		want         connector.ErrorClassification
	}{{"network", connector.HTTPResponse{}, errors.New("reset"), connector.ErrorUncertain}, {"server", connector.HTTPResponse{StatusCode: 502}, nil, connector.ErrorUncertain}, {"rate", connector.HTTPResponse{StatusCode: 429}, nil, connector.ErrorRetryable}, {"reject", connector.HTTPResponse{StatusCode: 400}, nil, connector.ErrorPermanent}, {"invalid", connector.HTTPResponse{StatusCode: 200, Body: []byte(`{`)}, nil, connector.ErrorUncertain}} {
		t.Run(tc.name, func(t *testing.T) {
			current, _ := New(&recordingTransport{responses: []connector.HTTPResponse{tc.response}, errors: []error{tc.transportErr}})
			_, err := current.Call(t.Context(), call(SendMessage.Key, SendMessage.ContractSHA256, connector.ModeEnqueue, true, SendMessageInput{Recipient: "channel", Message: "hello"}, ""))
			class, ok := connector.ErrorClassificationOf(err)
			if !ok || class != tc.want {
				t.Fatalf("err=%v class=%q want=%q", err, class, tc.want)
			}
		})
	}
}
func connection(endpoint string) connector.Connection {
	return connector.Connection{Config: map[string]any{"api_base_url": endpoint, "channel_id": "default-channel", "timeout_seconds": 15}}
}
func call(key, hash string, mode connector.OperationMode, delivery bool, payload any, ref string) connector.CallRequest {
	raw, _ := json.Marshal(payload)
	return connector.CallRequest{ConnectorKey: ConnectorKey, ProviderKey: ProviderKey, OperationKey: key, ContractSHA256: hash, Mode: mode, Delivery: delivery, RequestRef: ref, Connection: connection("http://localhost:8080"), Secrets: map[string]string{"bot_token": "bot-secret"}, Payload: raw}
}
