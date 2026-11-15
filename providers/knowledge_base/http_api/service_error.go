package httpapi

import "encoding/json"

// Match only known static service diagnostics. Never return arbitrary err_msg:
// it may contain customer content, credentials or internal infrastructure data.
func serviceError(code int64, raw json.RawMessage) error {
	var message string
	if len(raw) <= 512 {
		_ = json.Unmarshal(raw, &message)
	}
	switch message {
	case "push gateway not configured":
		return permanent("push_not_configured")
	case "upload gateway unreachable":
		return retryable("upload_unreachable")
	case "invalid upload gateway response":
		return permanent("upload_response_invalid")
	case "api push source is not active":
		return permanent("source_inactive")
	case "query param space_id is required and must be a safe ID":
		return permanent("namespace_required")
	case "invalid or missing permission request id":
		return permanent("request_id_invalid")
	}
	switch code {
	case 400:
		return permanent("request_invalid")
	case 401, 403:
		return permanent("access_denied")
	case 1001:
		return permanent("tenant_not_configured")
	case 1002:
		return retryable("search_unavailable")
	case 1005:
		return retryable("kb_provisioning")
	case 1006:
		return permanent("kb_provision_failed")
	case 1007:
		return permanent("kb_not_found")
	case 1008:
		return retryable("permission_unavailable")
	default:
		return permanent("failed")
	}
}
