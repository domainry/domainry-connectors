package httpapi

import (
	"encoding/json"
	connector "github.com/domainry/domainry-connector-sdk"
	"strings"
	"testing"
)

func TestKnownServiceFailuresAreSafeAndActionable(t *testing.T) {
	for _, q := range []struct {
		code          int64
		message, want string
	}{
		{400, "private-key", "request_invalid"}, {403, "private-key", "access_denied"},
		{1001, "private-key", "tenant_not_configured"}, {1007, "private-key", "kb_not_found"},
		{-1, "push gateway not configured", "push_not_configured"},
		{1007, "api push source is not active", "source_inactive"},
		{400, "query param space_id is required and must be a safe ID", "namespace_required"},
		{1099, "private-key", "failed"},
	} {
		raw, _ := json.Marshal(q.message)
		err := serviceError(q.code, raw)
		code, ok := connector.ProviderErrorCodeOf(err)
		if !ok || code != "knowledge_api."+q.want || strings.Contains(err.Error(), q.message) {
			t.Fatal("unsafe or lost service diagnostic", code)
		}
	}
}
