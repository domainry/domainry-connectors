package development

import (
	"encoding/json"
	"net/url"
	"strings"

	sdk "github.com/domainry/domainry-connector-sdk"
)

func syncOperation(pair, op string) bool {
	return (pair == workspace || pair == graph) && contextRead(pair, op)
}

var graphResources = map[string]string{
	"sync_calendar": "events", "sync_contacts": "contacts", "sync_outlook_mail": "messages", "sync_onedrive_file_refs": "drive/root/children",
}

// Read the request built by the production adapter. Tenant and connection
// identity come only from the host, never from the provider URL.
func (w *wire) syncRequest(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, err := url.Parse(r.URL)
	if err != nil || r.Method != "GET" || u.Scheme+"://"+u.Host != loopback || w.observed || u.User != nil || u.Fragment != "" {
		return sdk.HTTPResponse{}, denied
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return sdk.HTTPResponse{}, denied
	}
	in := fields{}
	limit := "maxResults"
	take := func(native, key string) {
		if q.Has(native) {
			in[key] = q.Get(native)
			q.Del(native)
		}
	}
	if w.state.Pair == graph {
		if u.Path != "/v1.0/me/"+graphResources[w.op] {
			return sdk.HTTPResponse{}, denied
		}
		limit = "$top"
		take("$skiptoken", "skip_token")
	} else {
		take("pageToken", "page_token")
		switch w.op {
		case "sync_calendar":
			id, ok := strings.CutPrefix(u.EscapedPath(), "/calendar/v3/calendars/")
			id, events := strings.CutSuffix(id, "/events")
			if !ok || !events || id == "" || strings.Contains(id, "/") {
				return sdk.HTTPResponse{}, denied
			}
			in["calendar_id"], err = url.PathUnescape(id)
			if err != nil {
				return sdk.HTTPResponse{}, denied
			}
			take("syncToken", "sync_token")
			take("updatedMin", "updated_min")
		case "sync_drive_file_refs":
			if u.Path != "/drive/v3/files" || q.Get("fields") != "nextPageToken,files(id,name,mimeType,modifiedTime,webViewLink)" {
				return sdk.HTTPResponse{}, denied
			}
			q.Del("fields")
			limit = "pageSize"
			take("q", "query")
		case "sync_email_history":
			if u.Path != "/gmail/v1/users/me/history" || !q.Has("startHistoryId") || strings.Join(q["historyTypes"], ",") != "messageAdded,labelAdded" {
				return sdk.HTTPResponse{}, denied
			}
			q.Del("historyTypes")
			take("labelId", "label_id")
			take("startHistoryId", "start_history_id")
		default:
			return sdk.HTTPResponse{}, denied
		}
	}
	if !q.Has(limit) {
		return sdk.HTTPResponse{}, denied
	}
	in["limit"] = json.Number(q.Get(limit))
	q.Del(limit)
	if len(q) != 0 {
		return sdk.HTTPResponse{}, denied
	}
	out, err := w.state.syncResources(w.project, w.op, in, w.scope)
	if err != nil {
		return sdk.HTTPResponse{}, err
	}
	w.observed = true
	return reply(200, out)
}
