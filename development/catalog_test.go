package development_test

import (
	"context"
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	p0 "github.com/domainry/domainry-connectors/providers/accounting/freee"
	p1 "github.com/domainry/domainry-connectors/providers/accounting/money_forward"
	p2 "github.com/domainry/domainry-connectors/providers/accounting/quickbooks"
	p3 "github.com/domainry/domainry-connectors/providers/ads_audience/meta_ads"
	p4 "github.com/domainry/domainry-connectors/providers/analytics_warehouse/bigquery"
	p5 "github.com/domainry/domainry-connectors/providers/analytics_warehouse/snowflake"
	p6 "github.com/domainry/domainry-connectors/providers/app_review/google_play_console"
	p7 "github.com/domainry/domainry-connectors/providers/appointment_scheduling/cal_com"
	p8 "github.com/domainry/domainry-connectors/providers/appointment_scheduling/calendly"
	p9 "github.com/domainry/domainry-connectors/providers/appointment_scheduling/feishu_calendar"
	p10 "github.com/domainry/domainry-connectors/providers/appointment_scheduling/google_calendar"
	p11 "github.com/domainry/domainry-connectors/providers/appointment_scheduling/microsoft_booking"
	p12 "github.com/domainry/domainry-connectors/providers/bank_reconciliation/plaid"
	p13 "github.com/domainry/domainry-connectors/providers/calendar/holidays_jp"
	p14 "github.com/domainry/domainry-connectors/providers/collaboration/dingtalk"
	p15 "github.com/domainry/domainry-connectors/providers/collaboration/discord"
	p16 "github.com/domainry/domainry-connectors/providers/collaboration/enterprise_wechat"
	p17 "github.com/domainry/domainry-connectors/providers/collaboration/feishu"
	p18 "github.com/domainry/domainry-connectors/providers/collaboration/google_workspace"
	p19 "github.com/domainry/domainry-connectors/providers/collaboration/line"
	p20 "github.com/domainry/domainry-connectors/providers/collaboration/line_works"
	p21 "github.com/domainry/domainry-connectors/providers/collaboration/microsoft_365"
	p22 "github.com/domainry/domainry-connectors/providers/collaboration/slack"
	p23 "github.com/domainry/domainry-connectors/providers/collaboration/teams"
	p24 "github.com/domainry/domainry-connectors/providers/customer_feedback/delighted"
	p25 "github.com/domainry/domainry-connectors/providers/customer_feedback/surveymonkey"
	p26 "github.com/domainry/domainry-connectors/providers/customer_feedback/trustpilot"
	p27 "github.com/domainry/domainry-connectors/providers/customer_feedback/typeform"
	p28 "github.com/domainry/domainry-connectors/providers/delivery_operations/asana"
	p29 "github.com/domainry/domainry-connectors/providers/delivery_operations/jira"
	p30 "github.com/domainry/domainry-connectors/providers/delivery_operations/linear"
	p31 "github.com/domainry/domainry-connectors/providers/delivery_operations/monday"
	p32 "github.com/domainry/domainry-connectors/providers/delivery_operations/netsuite"
	p33 "github.com/domainry/domainry-connectors/providers/delivery_operations/odoo"
	p34 "github.com/domainry/domainry-connectors/providers/delivery_operations/sap_business_one"
	p35 "github.com/domainry/domainry-connectors/providers/document_generation/pdf"
	p36 "github.com/domainry/domainry-connectors/providers/ecommerce/shopify"
	p37 "github.com/domainry/domainry-connectors/providers/email/ses"
	p38 "github.com/domainry/domainry-connectors/providers/email/smtp"
	p39 "github.com/domainry/domainry-connectors/providers/esign/adobe_sign"
	p40 "github.com/domainry/domainry-connectors/providers/esign/docusign"
	p41 "github.com/domainry/domainry-connectors/providers/esign/fadada"
	p42 "github.com/domainry/domainry-connectors/providers/esign/signnow"
	p43 "github.com/domainry/domainry-connectors/providers/event_webinar/zoom_webinar"
	p44 "github.com/domainry/domainry-connectors/providers/expense_ocr/llm_proxy"
	p45 "github.com/domainry/domainry-connectors/providers/external_database/bigquery"
	p46 "github.com/domainry/domainry-connectors/providers/external_database/mysql"
	p47 "github.com/domainry/domainry-connectors/providers/external_database/postgres"
	p48 "github.com/domainry/domainry-connectors/providers/external_database/snowflake"
	p49 "github.com/domainry/domainry-connectors/providers/external_database/sqlserver"
	p50 "github.com/domainry/domainry-connectors/providers/feishu_collaboration/feishu"
	p51 "github.com/domainry/domainry-connectors/providers/feishu_mail/feishu"
	p52 "github.com/domainry/domainry-connectors/providers/file_storage/local"
	p53 "github.com/domainry/domainry-connectors/providers/file_storage/s3"
	p54 "github.com/domainry/domainry-connectors/providers/google_workspace/google"
	p55 "github.com/domainry/domainry-connectors/providers/help_center/confluence"
	p56 "github.com/domainry/domainry-connectors/providers/help_center/gitbook"
	p57 "github.com/domainry/domainry-connectors/providers/help_center/help_scout_docs"
	p58 "github.com/domainry/domainry-connectors/providers/help_center/intercom_articles"
	p59 "github.com/domainry/domainry-connectors/providers/help_center/notion_docs"
	p60 "github.com/domainry/domainry-connectors/providers/help_center/readme"
	p61 "github.com/domainry/domainry-connectors/providers/help_center/zendesk_guide"
	p62 "github.com/domainry/domainry-connectors/providers/iot_telemetry/aws_iot"
	p63 "github.com/domainry/domainry-connectors/providers/iot_telemetry/datadog_metrics"
	p64 "github.com/domainry/domainry-connectors/providers/iot_telemetry/mqtt"
	p65 "github.com/domainry/domainry-connectors/providers/knowledge_base/http_api"
	p66 "github.com/domainry/domainry-connectors/providers/kyc_risk/persona"
	p67 "github.com/domainry/domainry-connectors/providers/lead_source/tally"
	p68 "github.com/domainry/domainry-connectors/providers/lms/moodle"
	p69 "github.com/domainry/domainry-connectors/providers/lms/talentlms"
	p70 "github.com/domainry/domainry-connectors/providers/logistics/authorized_carrier_gateway"
	p71 "github.com/domainry/domainry-connectors/providers/logistics/dhl"
	p72 "github.com/domainry/domainry-connectors/providers/logistics/fedex"
	p73 "github.com/domainry/domainry-connectors/providers/logistics/freightos"
	p74 "github.com/domainry/domainry-connectors/providers/logistics/sf_express"
	p75 "github.com/domainry/domainry-connectors/providers/logistics/shopify_fulfillment"
	p76 "github.com/domainry/domainry-connectors/providers/logistics/ups"
	p77 "github.com/domainry/domainry-connectors/providers/map_address/nominatim"
	p78 "github.com/domainry/domainry-connectors/providers/marketplace/etsy"
	p79 "github.com/domainry/domainry-connectors/providers/mcp_tool/mcp"
	p80 "github.com/domainry/domainry-connectors/providers/microsoft_365/microsoft"
	p81 "github.com/domainry/domainry-connectors/providers/notification/apns"
	p82 "github.com/domainry/domainry-connectors/providers/notification/fcm"
	p83 "github.com/domainry/domainry-connectors/providers/notification/web_push"
	p84 "github.com/domainry/domainry-connectors/providers/observability_compliance/prometheus"
	p85 "github.com/domainry/domainry-connectors/providers/openai/openai"
	p86 "github.com/domainry/domainry-connectors/providers/payment/alipay"
	p87 "github.com/domainry/domainry-connectors/providers/payment/stripe"
	p88 "github.com/domainry/domainry-connectors/providers/payment/wechat_pay"
	p89 "github.com/domainry/domainry-connectors/providers/product_event/posthog"
	p90 "github.com/domainry/domainry-connectors/providers/saas_tool/composio"
	p91 "github.com/domainry/domainry-connectors/providers/social_message/facebook_messenger"
	p92 "github.com/domainry/domainry-connectors/providers/sso/oidc"
	p93 "github.com/domainry/domainry-connectors/providers/support/zendesk"
	p94 "github.com/domainry/domainry-connectors/providers/tariff_classification/brazil_portal_unico_classif"
	p95 "github.com/domainry/domainry-connectors/providers/tariff_classification/china_hs_bianma"
	p96 "github.com/domainry/domainry-connectors/providers/telephony/twilio"
	p97 "github.com/domainry/domainry-connectors/providers/trade_statistics/comex_stat"
	p98 "github.com/domainry/domainry-connectors/providers/weather/open_meteo"
	p99 "github.com/domainry/domainry-connectors/providers/web/llm_proxy"
	p100 "github.com/domainry/domainry-connectors/providers/webhook/http"
	p101 "github.com/domainry/domainry-connectors/providers/website_form/tally"
	p102 "github.com/domainry/domainry-connectors/providers/whatsapp/meta_cloud_api"
	"strings"
	"testing"
)

var constructors = map[string]dev.Constructor{
	"accounting/freee":                                  p0.New,
	"accounting/money_forward":                          p1.New,
	"accounting/quickbooks":                             p2.New,
	"ads_audience/meta_ads":                             p3.New,
	"analytics_warehouse/bigquery":                      p4.New,
	"analytics_warehouse/snowflake":                     p5.New,
	"app_review/google_play_console":                    p6.New,
	"appointment_scheduling/cal_com":                    p7.New,
	"appointment_scheduling/calendly":                   p8.New,
	"appointment_scheduling/feishu_calendar":            p9.New,
	"appointment_scheduling/google_calendar":            p10.New,
	"appointment_scheduling/microsoft_booking":          p11.New,
	"bank_reconciliation/plaid":                         p12.New,
	"calendar/holidays_jp":                              p13.New,
	"collaboration/dingtalk":                            p14.New,
	"collaboration/discord":                             p15.New,
	"collaboration/enterprise_wechat":                   p16.New,
	"collaboration/feishu":                              p17.New,
	"collaboration/google_workspace":                    p18.New,
	"collaboration/line":                                p19.New,
	"collaboration/line_works":                          p20.New,
	"collaboration/microsoft_365":                       p21.New,
	"collaboration/slack":                               p22.New,
	"collaboration/teams":                               p23.New,
	"customer_feedback/delighted":                       p24.New,
	"customer_feedback/surveymonkey":                    p25.New,
	"customer_feedback/trustpilot":                      p26.New,
	"customer_feedback/typeform":                        p27.New,
	"delivery_operations/asana":                         p28.New,
	"delivery_operations/jira":                          p29.New,
	"delivery_operations/linear":                        p30.New,
	"delivery_operations/monday":                        p31.New,
	"delivery_operations/netsuite":                      p32.New,
	"delivery_operations/odoo":                          p33.New,
	"delivery_operations/sap_business_one":              p34.New,
	"document_generation/pdf":                           p35.New,
	"ecommerce/shopify":                                 p36.New,
	"email/ses":                                         p37.New,
	"email/smtp":                                        p38.New,
	"esign/adobe_sign":                                  p39.New,
	"esign/docusign":                                    p40.New,
	"esign/fadada":                                      p41.New,
	"esign/signnow":                                     p42.New,
	"event_webinar/zoom_webinar":                        p43.New,
	"expense_ocr/llm_proxy":                             p44.New,
	"external_database/bigquery":                        p45.New,
	"external_database/mysql":                           p46.New,
	"external_database/postgres":                        p47.New,
	"external_database/snowflake":                       p48.New,
	"external_database/sqlserver":                       p49.New,
	"feishu_collaboration/feishu":                       p50.New,
	"feishu_mail/feishu":                                p51.New,
	"file_storage/local":                                p52.New,
	"file_storage/s3":                                   p53.New,
	"google_workspace/google":                           p54.New,
	"help_center/confluence":                            p55.New,
	"help_center/gitbook":                               p56.New,
	"help_center/help_scout_docs":                       p57.New,
	"help_center/intercom_articles":                     p58.New,
	"help_center/notion_docs":                           p59.New,
	"help_center/readme":                                p60.New,
	"help_center/zendesk_guide":                         p61.New,
	"iot_telemetry/aws_iot":                             p62.New,
	"iot_telemetry/datadog_metrics":                     p63.New,
	"iot_telemetry/mqtt":                                p64.New,
	"knowledge_base/http_api":                           p65.New,
	"kyc_risk/persona":                                  p66.New,
	"lead_source/tally":                                 p67.New,
	"lms/moodle":                                        p68.New,
	"lms/talentlms":                                     p69.New,
	"logistics/authorized_carrier_gateway":              p70.New,
	"logistics/dhl":                                     p71.New,
	"logistics/fedex":                                   p72.New,
	"logistics/freightos":                               p73.New,
	"logistics/sf_express":                              p74.New,
	"logistics/shopify_fulfillment":                     p75.New,
	"logistics/ups":                                     p76.New,
	"map_address/nominatim":                             p77.New,
	"marketplace/etsy":                                  p78.New,
	"mcp_tool/mcp":                                      p79.New,
	"microsoft_365/microsoft":                           p80.New,
	"notification/apns":                                 p81.New,
	"notification/fcm":                                  p82.New,
	"notification/web_push":                             p83.New,
	"observability_compliance/prometheus":               p84.New,
	"openai/openai":                                     p85.New,
	"payment/alipay":                                    p86.New,
	"payment/stripe":                                    p87.New,
	"payment/wechat_pay":                                p88.New,
	"product_event/posthog":                             p89.New,
	"saas_tool/composio":                                p90.New,
	"social_message/facebook_messenger":                 p91.New,
	"sso/oidc":                                          p92.New,
	"support/zendesk":                                   p93.New,
	"tariff_classification/brazil_portal_unico_classif": p94.New,
	"tariff_classification/china_hs_bianma":             p95.New,
	"telephony/twilio":                                  p96.New,
	"trade_statistics/comex_stat":                       p97.New,
	"weather/open_meteo":                                p98.New,
	"web/llm_proxy":                                     p99.New,
	"webhook/http":                                      p100.New,
	"website_form/tally":                                p101.New,
	"whatsapp/meta_cloud_api":                           p102.New,
}

type preview interface{ PreviewScenario([]byte) ([]byte, error) }

func TestCoverage(t *testing.T) {
	count, events := 0, 0
	for pair, build := range constructors {
		real, e := build(&wireStub{})
		if e != nil {
			t.Fatal(pair, e)
		}
		m := new(memory)
		a, e := dev.Bind(build)(m)
		if pair == "customer_feedback/delighted" {
			if e == nil {
				t.Error("excluded provider")
			}
			continue
		}
		if e != nil {
			t.Error(pair, e)
			continue
		}
		if _, ok := real.(sdk.WebhookVerifier); ok {
			events++
			if _, ok := a.(sdk.WebhookVerifier); !ok {
				t.Error(pair, "missing verifier")
			}
		}
		modes := map[string]string{}
		for _, op := range a.Descriptor().Operations {
			modes[op.Key] = string(op.Mode) + ":" + op.ContractSHA256
		}
		data, e := a.(preview).PreviewScenario(nil)
		if e != nil {
			t.Fatal(e)
		}
		var view struct {
			Operations []struct{ Operation, Kind string }
			Types      []string `json:"event_types"`
		}
		if json.Unmarshal(data, &view) != nil {
			t.Fatal("projection")
		}
		kinds := map[string]string{}
		for _, op := range view.Operations {
			kinds[op.Operation] = op.Kind
		}
		t.Log("inbound-types", pair, strings.Join(view.Types, ","))
		for _, op := range real.Descriptor().Operations {
			if op.Key == "test_connection" {
				continue
			}
			count++
			if modes[op.Key] != string(op.Mode)+":"+op.ContractSHA256 || kinds[op.Key] == "" {
				t.Error(pair, op.Key)
			}
			t.Log("coverage", pair, op.Key, kinds[op.Key], op.Mode, op.ContractSHA256)
			if kinds[op.Key] != "sample" && dev.DevelopmentPath(pair, op.Key) != "project" && !dev.UsesProjectData(pair) {
				continue
			}
			// This exercises matching only. The fixture is a marker, not an assertion
			// about the third-party response schema or business semantics.
			raw := fmt.Sprintf(`{"action":"sample","sample":{"operation":%q,"contract_sha256":%q,"input":{},"output":{"marker":"matched"}}}`, op.Key, op.ContractSHA256)
			if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(raw)); err != nil {
				t.Error(pair, op.Key, err)
				continue
			}
			out, e := m.call(t, build, op.Key, `{}`)
			if e != nil || string(out.Payload) != `{"marker":"matched"}` {
				t.Error(pair, op.Key, e)
			}
			if _, e = m.call(t, build, op.Key, `{"case":"B"}`); e == nil {
				t.Error(pair, "unregistered sample")
			}
		}
	}
	if len(constructors) != 103 || count != 353 || events != 29 {
		t.Fatal(len(constructors), count, events)
	}
}
func TestOutbound(t *testing.T) {
	pending := map[string]bool{}
	for pair, build := range constructors {
		a, err := build(&wireStub{})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range a.Descriptor().Operations {
			if dev.DevelopmentPath(pair, o.Key) == "capture" {
				pending[pair+"/"+o.Key] = true
			}
		}
	}
	for _, tc := range []struct{ pair, op, input string }{
		{"accounting/quickbooks", "create_journal_entry", `{"batch_key":"b","entry_key":"e","currency":"JPY","transaction_date":"2026-01-01","lines":[{"side":"debit","amount":1000,"account_id":"101","tax_code":"2"},{"side":"credit","amount":1000,"account_id":"102","tax_code":"2"}]}`},
		{"email/smtp", "send_file_email", `{"to":["buyer@example.invalid"],"subject":"private-subject","text":"private-body","_runtime_attachment_base64":"cHJpdmF0ZS1maWxl","_runtime_attachment_filename":"private-report.txt","_runtime_attachment_content_type":"text/plain"}`},
		{"email/smtp", "send_email", `{"to":["buyer@example.invalid"],"subject":"private-subject","text":"private-body"}`},
		{"email/smtp", "send_security_email", `{"to":["buyer@example.invalid"],"subject":"private-subject","text":"private-body"}`},
		{"collaboration/slack", "send_message", `{"recipient":"orders","message":"private-body"}`},
		{"webhook/http", "send", `{"order":"private-body"}`},
		{"accounting/freee", "create_journal_entry", `{"batch_key": "b", "entry_key": "e", "currency": "JPY", "transaction_date": "2026-01-01", "lines": [{"side": "debit", "amount": 1000, "account_id": "1", "tax_code": "2"}, {"side": "credit", "amount": 1000, "account_id": "2", "tax_code": "2"}]}`},
		{"accounting/money_forward", "create_journal_entry", `{"batch_key": "b", "entry_key": "e", "currency": "JPY", "transaction_date": "2026-01-01", "lines": [{"side": "debit", "amount": 1000, "account_id": "1", "tax_code": "2"}, {"side": "credit", "amount": 1000, "account_id": "2", "tax_code": "2"}]}`},
		{"collaboration/dingtalk", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"collaboration/discord", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"collaboration/enterprise_wechat", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"collaboration/feishu", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"collaboration/google_workspace", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"collaboration/line", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"collaboration/line_works", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"collaboration/microsoft_365", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"collaboration/teams", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"email/ses", "send_security_email", `{"to": ["test@example.invalid"], "subject": "private-subject", "text": "private-body"}`},
		{"feishu_collaboration/feishu", "collaboration_message_send", `{"recipient": "room", "text": "private-body"}`},
		{"feishu_collaboration/feishu", "send_message", `{"recipient": "room", "message": "private-body"}`},
		{"iot_telemetry/aws_iot", "publish_telemetry", `{"device_id": "meter", "event_id": "e1", "metrics": {"temperature": 20}}`},
		{"iot_telemetry/datadog_metrics", "publish_telemetry", `{"device_id": "meter", "event_id": "e1", "metrics": {"temperature": 20}}`},
		{"iot_telemetry/mqtt", "publish_telemetry", `{"device_id": "meter", "event_id": "e1", "metrics": {"temperature": 20}}`},
		{"notification/apns", "send_native", `{"device_token": "dev-device", "body": "private-body"}`},
		{"notification/fcm", "send_native", `{"device_token": "dev-device", "body": "private-body"}`},
		{"notification/web_push", "send", `{"subscription_id": "dev-sub", "payload": {"body": "private-body"}}`},
		{"social_message/facebook_messenger", "send_message", `{"recipient_id": "room", "message": "private-body"}`},
		{"telephony/twilio", "send_sms", `{"to": "+15550100000", "body": "private-body"}`},
		{"whatsapp/meta_cloud_api", "send_message", `{"recipient": "room", "message": "private-body"}`},
	} {
		t.Run(tc.pair+"/"+tc.op, func(t *testing.T) {
			key := tc.pair + "/" + tc.op
			if !pending[key] {
				t.Fatal("unlisted or repeated capture", key)
			}
			delete(pending, key)
			m := new(memory)
			build := constructors[tc.pair]
			if _, err := m.call(t, build, tc.op, "{}"); (tc.pair == "webhook/http") != (err == nil) {
				t.Fatal("unexpected empty delivery behavior", err)
			}
			m = new(memory)
			a, e := dev.Bind(build)(m)
			if e != nil {
				t.Fatal(e)
			}
			set := func(f string) {
				if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"fault","id":"`+f+`"}`)); err != nil {
					t.Fatal(err)
				}
			}
			for _, fault := range []string{"timeout", "rejected", "unavailable"} {
				set(fault)
				before := string(m.data)
				if _, err := m.call(t, build, tc.op, tc.input); err == nil || before != string(m.data) {
					t.Fatal("fault committed state", fault)
				}
			}
			set("")
			first, err := m.call(t, build, tc.op, tc.input)
			if err != nil {
				t.Fatal(err)
			}
			before := string(m.data)
			again, err := m.call(t, build, tc.op, tc.input)
			if err != nil || again.ResponseRef != first.ResponseRef || string(again.Payload) != string(first.Payload) || before != string(m.data) {
				t.Fatal("unstable retry", err)
			}
			different := strings.NewReplacer("private-body", "private-data", "1000", "2000", `"temperature": 20`, `"temperature": 21`).Replace(tc.input)
			if different == tc.input || len(different) != len(tc.input) {
				t.Fatal("invalid conflict fixture")
			}
			if _, err = m.call(t, build, tc.op, different); err == nil || before != string(m.data) {
				t.Fatal("same-length conflict applied")
			}
			redacted, err := a.(interface {
				PreviewGranted([]byte, map[string]string) ([]byte, error)
			}).PreviewGranted(m.data, map[string]string{})
			if err != nil || !strings.Contains(string(redacted), `"inbox":[]`) {
				t.Fatal("capture visible without operation grant", err)
			}
			view, err := a.(preview).PreviewScenario(m.data)
			var snapshot struct {
				Operations []struct {
					Operation string
					Targets   map[string][]struct{ Value, Label string } `json:"target_choices"`
				}
			}
			if json.Unmarshal(view, &snapshot) != nil || strings.Contains(string(redacted), "target_choices") {
				t.Fatal("invalid target grants")
			}
			found := false
			for _, o := range snapshot.Operations {
				if o.Operation != tc.op {
					continue
				}
				found = true
				if (tc.pair == "webhook/http") != (len(o.Targets) == 0) {
					t.Fatal("missing or unexpected choices", o)
				}
				for _, options := range o.Targets {
					if len(options) == 0 {
						t.Fatal("empty choices")
					}
					for _, option := range options {
						if option.Value == "" || option.Label == "" {
							t.Fatal("invalid choice")
						}
					}
				}
			}
			if !found {
				t.Fatal("missing operation")
			}
			if err != nil || strings.Contains(string(view), `"digest"`) || strings.Contains(string(view), "private-") || !strings.Contains(string(view), `"sequence":1`) {
				t.Fatal("invalid redacted preview", err)
			}
			if !strings.Contains(string(m.data), `"sequence":1`) || strings.Contains(string(m.data), "private-") || strings.Contains(string(m.data), "cHJpdmF0ZS1maWxl") {
				t.Fatal("invalid capture")
			}
		})
	}
	if len(pending) != 0 {
		t.Fatal("missing captures", pending)
	}
}

// Decode with the same bound DTOs on both sides. No transport is invoked.
func TestAllOperationInputParity(t *testing.T) {
	count, dispatched, probes := 0, 0, 0
	for pair, build := range constructors {
		official, err := build(&wireStub{})
		if err != nil {
			t.Fatal(err)
		}
		simulated, err := dev.Bind(build)(new(memory))
		if pair != "customer_feedback/delighted" && err != nil {
			t.Fatal(pair, err)
		}
		for _, op := range official.Descriptor().Operations {
			count++
			if op.Key == "test_connection" {
				probes++
				tester, ok := simulated.(interface {
					TestConnection(context.Context, sdk.TestConnectionRequest) (sdk.TestConnectionResult, error)
				})
				if !ok {
					t.Fatal(pair, "missing scenario tester")
				}
				d := official.Descriptor()
				probe := sdk.TestConnectionRequest{ConnectorKey: d.ConnectorKey, ProviderKey: d.ProviderKey, Connection: sdk.Connection{Key: "demo", TenantID: "t", ConnectorKey: d.ConnectorKey, ProviderKey: d.ProviderKey, Config: map[string]any{"development_profile": "offline-v1"}}}
				result, err := tester.TestConnection(t.Context(), probe)
				var summary map[string]any
				if err != nil || !result.Connected || json.Unmarshal(result.Details, &summary) != nil || summary["external_verified"] != false || summary["capture"] != true {
					t.Fatal(pair, err, result)
				}
				probe.Secrets = map[string]string{"invalid": "offline"}
				if _, err := tester.TestConnection(t.Context(), probe); err == nil {
					t.Fatal(pair, "accepted secret")
				}
			}
			// Exercise actual adapter entry points. Invalid JSON must be rejected
			// before transport, even by map-backed operations.
			if op.Key != "test_connection" {
				d := official.Descriptor()
				req := sdk.CallRequest{ConnectorKey: d.ConnectorKey, ProviderKey: d.ProviderKey, OperationKey: op.Key, Mode: op.Mode, ContractSHA256: op.ContractSHA256, RequestRef: "offline-contract", Principal: sdk.Principal{TenantID: "t"}, Connection: sdk.Connection{Key: "demo", TenantID: "t", ConnectorKey: d.ConnectorKey, ProviderKey: d.ProviderKey}, Delivery: op.Mode != sdk.ModeCall}
				invalid := []string{"[", "{} {}", "[]", "null", "  null\n", ""}
				for _, payload := range invalid {
					req.Payload = json.RawMessage(payload)
					if _, err := official.Call(t.Context(), req); err == nil {
						t.Errorf("official accepted %s/%s %s", pair, op.Key, payload)
					}
					if pair != "customer_feedback/delighted" {
						m := new(memory)
						if _, err := m.call(t, build, op.Key, payload); err == nil || len(m.data) != 0 {
							t.Errorf("development accepted %s/%s %s", pair, op.Key, payload)
						}
					}
				}
				dispatched++
			}
			mode := "typed"
			if pair == "payment/stripe" {
				mode = "provider_map"
			} else if pair == "customer_feedback/delighted" {
				mode = "excluded"
			} else {
				for _, payload := range []string{"{}", "[]", "{} {}", `{"_unknown":true}`} {
					a := official.Descriptor().ValidateOperationInput(op.Key, []byte(payload))
					b := simulated.Descriptor().ValidateOperationInput(op.Key, []byte(payload))
					if (a == nil) != (b == nil) || a != nil && a.Error() == "missing bound operation input type" || payload == "{} {}" && a == nil {
						t.Errorf("%s/%s decoder mismatch: %s %v %v", pair, op.Key, payload, a, b)
					}
				}
			}
			t.Log("parity", pair, op.Key, op.Mode, op.ContractSHA256, mode)
		}
	}
	if probes != 71 {
		t.Fatal(probes)
	}
	if dispatched != 354 {
		t.Fatal(dispatched)
	}
	if count != 425 {
		t.Fatalf("operation inventory %d", count)
	}
}
