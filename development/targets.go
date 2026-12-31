package development

import "fmt"

// Target choices are only returned by the authorized scenario inspector.
// They are never embedded in generated products or in live connection config.
type targetOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

func (d defaults) choices(pair, op string, flows map[string]*flow) map[string][]targetOption {
	// Only offer new synthetic resources. Existing document and appointment IDs
	// must come from the authorized business record, never the connection history.
	switch {
	case pair == "esign/signnow" && op == "send_envelope":
		n := len(flows) + 1
		for flows[fmt.Sprintf("dev-document-%d", n)] != nil {
			n++
		}
		return map[string][]targetOption{"envelope_id": {{fmt.Sprintf("dev-document-%d", n), "新建测试签署文档"}}}
	case pair == "kyc_risk/persona" && op == "create_inquiry":
		return map[string][]targetOption{"inquiry_template_id": {{"itmpl_dev_identity", "身份核验"}, {"itmpl_dev_business", "企业核验"}}}
	case pair == microsoftBooking && op == "create_booking":
		services := []targetOption{{"dev-consultation", "首次咨询"}, {"dev-followup", "复诊预约"}}
		return map[string][]targetOption{"service_id": services, "serviceId": services}
	}

	if DevelopmentPath(pair, op) != "capture" {
		return nil
	}
	options := map[string][]targetOption{}
	add := func(field, value, label string) { options[field] = append(options[field], targetOption{value, label}) }
	switch pair {
	case smtp, "email/ses":
		targets := d.PreviewTargets
		if len(targets) == 0 || op == "send_security_email" {
			targets = []string{"buyer@example.invalid", "support@example.invalid"}
		}
		for _, email := range targets {
			for _, field := range []string{"email", "to", "recipient"} {
				add(field, email, email)
			}
		}
	case "accounting/quickbooks", "accounting/freee", "accounting/money_forward":
		for i, row := range chart["Account"] {
			id := textField(row, "Id")
			if pair != "accounting/quickbooks" {
				id = fmt.Sprint(i + 1)
			}
			for _, field := range []string{"account_id", "debit_account_id", "credit_account_id"} {
				add(field, id, textField(row, "Name"))
			}
		}
		for _, row := range chart["TaxCode"] {
			add("tax_code", textField(row, "Id"), textField(row, "Name"))
		}
	case "notification/apns", "notification/fcm":
		add("device_token", "dev-device", "测试手机")
		add("device_token", "dev-tablet", "测试平板")
	case "notification/web_push":
		add("subscription_id", "dev-sub", "测试浏览器")
		add("subscription_id", "dev-sub-mobile", "测试移动浏览器")
	case "iot_telemetry/mqtt", "iot_telemetry/aws_iot", "iot_telemetry/datadog_metrics":
		add("device_id", "dev-meter-a", "测试仪表 A")
		add("device_id", "dev-meter-b", "测试仪表 B")
	case "telephony/twilio":
		add("to", "+12025550101", "测试手机 A")
		add("to", "+12025550102", "测试手机 B")
	case webhook:
		return nil
	default:
		if op != "send_message" && op != "collaboration_message_send" {
			return nil
		}
		field := "recipient"
		if pair == "social_message/facebook_messenger" {
			field = "recipient_id"
		}
		targets := d.PreviewTargets
		if len(targets) == 0 {
			targets = []string{"domainry-development", "domainry-support"}
		}
		for _, target := range targets {
			add(field, target, target)
		}
	}
	return options
}
