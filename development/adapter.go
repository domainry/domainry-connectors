// Package development binds selected provider contracts to an isolated,
// deterministic scenario. Production constructors never import this package.
package development

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	sdk "github.com/domainry/domainry-connector-sdk"
)

type Constructor = func(sdk.Transport) (sdk.Adapter, error)

// The host controls transaction, scope, retention, and replay. This interface
// intentionally cannot address a different tenant, installation or connection.
type session interface {
	RunScenario(context.Context, func([]byte) ([]byte, error)) error
	ProbeScenario(context.Context) error
}

const profile = "offline-v1"

type adapter struct {
	consolePath     string
	defaults        map[string]defaults
	notificationKey notificationKey
	wallet          *walletSigner
	sampled         map[string]bool
	build           Constructor
	descriptor      sdk.ProviderDescriptor
	session         session
	pair            string
}

var denied = errors.New("unsupported or invalid offline scenario")

// Bind keeps operation contracts intact but removes real credentials and
// network configuration. The base provider only receives a closed transport.
func Bind(build Constructor) Constructor { return BindConsole(build, "") }

// BindConsole receives a local path from project composition. No external
// redirect target or user-provided callback is followed.
func BindConsole(build Constructor, console string) Constructor {
	return bindConsole(build, console, nil)
}
func bindConsole(build Constructor, console string, config map[string]defaults) Constructor {
	return func(t sdk.Transport) (sdk.Adapter, error) {
		host, ok := t.(session)
		if !ok || build == nil || console != "" && (!strings.HasPrefix(console, "/") || strings.HasPrefix(console, "//") || strings.ContainsAny(console, "?#\\\r\n")) {
			return nil, denied
		}
		keys := notificationKeys()
		base, err := build(&wire{notificationKey: keys})
		if err != nil {
			return nil, err
		}
		d := base.Descriptor()
		pair := d.ConnectorKey + "/" + d.ProviderKey
		d.ConfigFields = []sdk.ConfigField{{Key: "development_profile", Name: "Development profile", Type: sdk.ConfigFieldText, Required: true}}
		d.SecretFields = nil
		d.StartupActivation = ""
		sampled := map[string]bool{}
		d.Operations = slices.DeleteFunc(slices.Clone(d.Operations), func(o sdk.OperationDescriptor) bool {
			if o.Key == "test_connection" || supports(pair, o.Key) {
				return false
			}
			if pair == "customer_feedback/delighted" {
				return true
			}
			switch d.ConnectorKey {
			case "mcp_tool", "web", "saas_tool", "openai", "expense_ocr":
				sampled[o.Key] = true
			default:
				sampled[o.Key] = o.Reliability.Effect == sdk.EffectRead && o.Mode == sdk.ModeCall
			}
			return !sampled[o.Key]
		})
		// Integration commits the simulated effect and its receipt atomically.
		// Provider lookup would cross the installation boundary.
		for i := range d.Operations {
			d.Operations[i].Reliability.Reconciliation = sdk.ReconciliationNone
		}
		if fixtureTypes[pair] == "" && !slices.ContainsFunc(d.Operations, func(o sdk.OperationDescriptor) bool { return o.Key != "test_connection" }) {
			return nil, fmt.Errorf("%w: %s", denied, pair)
		}
		if err := d.Validate(); err != nil {
			return nil, err
		}
		for key, d := range config {
			if key == "" || !d.valid(pair) {
				return nil, denied
			}
		}
		a := &adapter{defaults: config, consolePath: console, notificationKey: keys, sampled: sampled, build: build, descriptor: d, session: host, pair: pair}
		if v, ok := base.(sdk.WebhookVerifier); ok && (pair == stripe || pair == wechat || pair == alipay || fixtureTypes[pair] != "") {
			return newEventAdapter(a, v)
		}
		return a, nil
	}
}

func (a *adapter) Descriptor() sdk.ProviderDescriptor {
	d := a.descriptor
	d.Operations = slices.Clone(d.Operations)
	d.ConfigFields = slices.Clone(d.ConfigFields)
	return d
}

func (a *adapter) ValidateConfig(c sdk.Connection) error {
	if c.ConnectorKey+"/"+c.ProviderKey != a.pair || c.TenantID == "" || c.Key == "" || len(c.SecretRefs) > 0 || len(c.Config) != 1 || c.Config["development_profile"] != profile {
		return denied
	}
	return nil
}
func (a *adapter) TestConnection(ctx context.Context, r sdk.TestConnectionRequest) (sdk.TestConnectionResult, error) {
	if a.ValidateConfig(r.Connection) != nil || len(r.Secrets) != 0 {
		return sdk.TestConnectionResult{}, denied
	}
	if err := a.session.ProbeScenario(ctx); err != nil {
		return sdk.TestConnectionResult{}, err
	}
	return sdk.TestConnectionResult{Connected: true, Details: json.RawMessage(`{"capture":true,"external_verified":false}`)}, nil
}

func (a *adapter) Call(ctx context.Context, r sdk.CallRequest) (sdk.CallResult, error) {
	if r.Content != nil && (a.pair != knowledge || r.OperationKey != "put_document") || a.ValidateConfig(r.Connection) != nil || len(r.Secrets) > 0 || r.ConnectorKey+"/"+r.ProviderKey != a.pair || r.Principal.TenantID != r.Connection.TenantID || strings.TrimSpace(r.RequestRef) == "" || r.OperationKey == "test_connection" || !slices.ContainsFunc(a.descriptor.Operations, func(o sdk.OperationDescriptor) bool {
		return o.Key == r.OperationKey && o.Mode == r.Mode && o.ContractSHA256 == r.ContractSHA256
	}) {
		return sdk.CallResult{}, denied
	}
	if a.pair == stripe {
		var params map[string]any
		if json.Unmarshal(r.Payload, &params) != nil || params == nil {
			return sdk.CallResult{}, denied
		}
	} else if err := a.descriptor.ValidateOperationInput(r.OperationKey, r.Payload); err != nil {
		return sdk.CallResult{}, sdk.PermanentError("development.invalid_input", err)
	}
	var result sdk.CallResult
	err := a.session.RunScenario(ctx, func(before []byte) ([]byte, error) {
		st, err := decode(before, a.pair)
		if err != nil {
			return nil, err
		}
		st.initialize(r.Connection.Key)
		defaults := a.defaults[r.Connection.Key]
		if err := defaults.seed(st); err != nil {
			return nil, err
		}
		if st.Fault == "timeout" {
			// Inject the transport outcome without sleeping in a storage transaction.
			return nil, sdk.RetryableError("development.timeout", context.DeadlineExceeded)
		}
		if st.Fault == "unavailable" {
			return nil, sdk.RetryableError("development.unavailable", denied)
		}
		if st.Fault != "" {
			return nil, sdk.PermanentError("development."+st.Fault, denied)
		}
		p := defaults.projectFor(a.pair)
		if facts, ok := sdk.DevelopmentProjectionFromContext(ctx); ok && defaults.Project != nil {
			if a.pair == knowledge && (r.OperationKey == "search" || r.OperationKey == "fetch") {
				if e := resolveDocumentText(ctx, r.Connection, facts); e != nil {
					return nil, e
				}
			}
			if err := p.applyProjection(facts, r.Connection); err != nil {
				return nil, err
			}
		}
		if defaults.Project != nil && a.pair == "feishu_mail/feishu" && len(st.Mailbox) == 0 && r.OperationKey == "mail_list" {
			if err := st.inboundMail(st.id("mail"), p.label(0)); err != nil {
				return nil, err
			}
		}
		if defaults.Project != nil && a.pair == "whatsapp/meta_cloud_api" && r.OperationKey == "send_message" {
			in, e := readInput(r.Payload)
			if e != nil {
				return nil, e
			}
			if e := p.validateMessage(in); e != nil {
				return nil, e
			}
		}
		if projectOperation(a.pair, r.OperationKey) || contextRead(a.pair, r.OperationKey) {
			// An explicit sample set makes matching strict for that operation.
			strict := false
			for _, x := range st.Samples {
				if x.Operation == r.OperationKey && x.Contract == r.ContractSHA256 {
					strict = true
					break
				}
			}
			if !strict && nativeContextRead(a.pair, r.OperationKey) {
				// Keep authentication, input validation and the response decoder on the native path.
				w := &wire{state: st, op: r.OperationKey, project: p, scope: sdk.Connection{TenantID: r.Connection.TenantID, Key: r.Connection.Key}}
				r.Connection.Config, r.Secrets = settings(a.pair)
				if a.pair == knowledge && strings.HasPrefix(r.OperationKey, "analysis_table_") {
					if p.external == "" {
						return nil, denied
					}
					r.Connection.Config["analysis_document_ids"] = []string{p.external}
				}
				provider, e := a.build(w)
				if e != nil {
					return nil, e
				}
				result, err = provider.Call(ctx, r)
				if err == nil && (!w.observed || len(result.SecretUpdates) > 0) {
					return nil, denied
				}
			} else if strict {
				result, err = st.lookup(r)
			} else {
				if contextRead(a.pair, r.OperationKey) {
					var out fields
					out, err = st.contextRead(p, r)
					if err == nil {
						result.Payload, err = json.Marshal(out)
						result.ResponseRef = "dev_" + fingerprint(st.Namespace+"/"+r.OperationKey+"/"+r.RequestRef)
					}
				} else {
					result, err = st.projectCall(p, r)
				}
			}
			if err != nil {
				return nil, err
			}
			return json.Marshal(st)
		}
		if a.sampled[r.OperationKey] {
			result, err = st.lookup(r)
			if err != nil {
				return nil, err
			}
			return json.Marshal(st)
		}
		if recordOperation(a.pair, r.OperationKey) || mailboxOperation(a.pair, r.OperationKey) {
			var payload any
			if recordOperation(a.pair, r.OperationKey) {
				payload, err = st.scopedRecords(p, r)
			} else {
				payload, err = st.mail(r)
			}
			if err != nil {
				return nil, err
			}
			if r.Mode == sdk.ModeEnqueue {
				result.ResponseRef = "dev_" + fingerprint(r.RequestRef)
				return json.Marshal(st)
			}
			result.Payload, err = json.Marshal(payload)
			if err != nil {
				return nil, err
			}
			return json.Marshal(st)
		}
		w := &wire{project: p, console: a.consolePath, key: r.Connection.Key, state: st, op: r.OperationKey, source: fingerprint(r.RequestRef)}
		if DevelopmentPath(a.pair, r.OperationKey) == "capture" {
			w.digest, err = captureDigest(r.Payload)
			if err != nil {
				return nil, err
			}
			for i := range st.Inbox {
				old := &st.Inbox[i]
				if old.Source == w.source && old.Operation == w.op {
					w.duplicate = old
					break
				}
			}
		}
		if a.pair == graph && (r.OperationKey == "calendar_event_create" || r.OperationKey == "calendar_event_update") {
			w.graphZones = calendarZones(r.Payload)
		}
		if a.pair == "accounting/quickbooks" && r.OperationKey == "create_journal_entry" {
			w.journalKey, err = validEntry(r.Payload, a.pair)
			if err != nil {
				return nil, err
			}
		} else if outbound(a.pair, r.OperationKey) {
			result, err = w.outbound(r)
			if err != nil {
				return nil, err
			}
			if w.conflict {
				return nil, denied
			}
			if w.duplicate == nil {
				defaults.preview(st, r)
			}
			return json.Marshal(st)
		}
		r.Connection.Config, r.Secrets = settings(a.pair)
		if a.pair == wechat {
			w.wallet = a.wallet
			r.Secrets = a.wallet.merchantSecrets()
		}
		provider, err := a.build(w)
		if err != nil {
			return nil, err
		}
		result, err = provider.Call(ctx, r)
		if err != nil {
			return nil, err
		}
		if (!w.observed && a.pair != pdf) || len(result.SecretUpdates) > 0 {
			return nil, denied
		}
		if w.conflict {
			return nil, denied
		}
		if w.duplicate == nil {
			defaults.preview(st, r)
		}
		return json.Marshal(st)
	})
	if err != nil {
		return sdk.CallResult{}, err
	}
	return result, nil
}
