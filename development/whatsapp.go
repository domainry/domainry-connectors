package development

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/domainry/domainry-connectors/internal/notificationmessage"
)

var (
	templateName   = regexp.MustCompile("^[a-z0-9_]{1,512}$")
	templateLocale = regexp.MustCompile("^[a-z]{2,3}(_[A-Z]{2})?$")
	positional     = regexp.MustCompile(`\{\{([1-9][0-9]*)\}\}`)
)

// The template is scoped to the authorized business projection. Never infer
// approval from an unrelated order's status or use its title as a lookup key.
type messageTemplate struct {
	name, language, status, body, category string
	variables                              int
}

func (p projectData) messageTemplate() (messageTemplate, error) {
	f := p.facts.Fields
	get := func(key, fallback string) string {
		if _, ok := f[key]; ok {
			return textField(f, key)
		}
		return fallback
	}
	t := messageTemplate{
		name:     get("template_name", p.Objects[0].Key+"_notice"),
		language: get("template_language", "en_US"),
		status:   strings.ToUpper(get("template_status", "APPROVED")),
		category: strings.ToUpper(get("template_category", "UTILITY")),
		body:     get("template_body", p.label(0)+" {{1}}"),
	}
	if !templateName.MatchString(t.name) || !templateLocale.MatchString(t.language) || t.body == "" {
		return t, denied
	}
	switch t.status {
	case "APPROVED", "PENDING", "PAUSED", "REJECTED", "DISABLED", "IN_APPEAL", "PENDING_DELETION", "DELETED", "LIMIT_EXCEEDED":
	default:
		return t, denied
	}
	switch t.category {
	case "UTILITY", "MARKETING", "AUTHENTICATION":
	default:
		return t, denied
	}
	rest := positional.ReplaceAllString(t.body, "")
	if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		return t, denied
	}
	for _, m := range positional.FindAllStringSubmatch(t.body, -1) {
		t.variables++
		if m[1] != fmt.Sprint(t.variables) {
			return t, denied
		}
	}
	return t, nil
}

func (p projectData) listTemplates(in fields, id string) (fields, error) {
	t, err := p.messageTemplate()
	if err != nil {
		return nil, err
	}
	rows := []fields{}
	if status := strings.ToUpper(textField(in, "status")); status == "" || status == t.status {
		rows = append(rows, fields{"id": id, "name": t.name, "language": t.language, "category": t.category, "status": t.status, "components": []fields{{"type": "BODY", "text": t.body}}})
	}
	// Keep the response normalized exactly as the production adapter does.
	return fields{"templates": rows, "paging": nil}, nil
}

func (p projectData) validateMessage(in fields) error {
	payload, err := notificationmessage.ResolveProviderPayload("meta_cloud_api", objectField(in, "notification_content"), objectField(in, "provider_payload"))
	if err != nil {
		return err
	}
	if _, ok := payload["template"]; !ok && textField(payload, "type") != "template" {
		return nil
	}
	tpl := objectField(payload, "template")
	t, err := p.messageTemplate()
	if err != nil || textField(payload, "type") != "template" || t.status != "APPROVED" || textField(tpl, "name") != t.name || textField(objectField(tpl, "language"), "code") != t.language {
		return denied
	}
	components, ok := tpl["components"].([]any)
	if !ok && tpl["components"] != nil {
		return denied
	}
	if len(components) == 0 && t.variables == 0 {
		return nil
	}
	if len(components) != 1 {
		return denied
	}
	body, _ := components[0].(fields)
	args, ok := body["parameters"].([]any)
	if !strings.EqualFold(textField(body, "type"), "body") || !ok || len(args) != t.variables {
		return denied
	}
	for _, arg := range args {
		parameter, _ := arg.(fields)
		if textField(parameter, "type") != "text" || textField(parameter, "text") == "" {
			return denied
		}
	}
	return nil
}
