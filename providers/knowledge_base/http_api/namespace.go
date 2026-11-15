package httpapi

import connector "github.com/domainry/domainry-connector-sdk"

// A workspace-level key is not tied to one ingestion namespace. The host must
// select it in the Connection; model/browser operation input never selects it.
// A space-bound key may omit this configuration and let the service enforce
// its existing credential scope. No default space is invented here.
func spaceScope(c connector.Connection) (string, error) {
	v, present := c.Config["space_id"]
	if !present {
		return "", nil
	}
	space, ok := v.(string)
	if !ok || !documentWriteIDPattern.MatchString(space) {
		return "", permanent("request_invalid")
	}
	return space, nil
}
