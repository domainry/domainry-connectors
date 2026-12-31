package development

import (
	"context"
	"crypto/sha256"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// Long text stays on the call stack. The normal scalar projection carries
// a content digest, so Integration binds retries to the exact text revision.
type textKey struct{}
type documentText struct{ tenant, connection, action, object, record, text string }

const textPrefix = "document-sha256:"

func WithDocumentText(ctx context.Context, tenant, connection, text string) (context.Context, error) {
	f, ok := sdk.DevelopmentProjectionFromContext(ctx)
	if !ok || tenant == "" || connection == "" || f.Record == "" || len(text) == 0 || len(text) > 256<<10 || !utf8.ValidString(text) || f.Fields["document_text"] != fmt.Sprintf("%s%x", textPrefix, sha256.Sum256([]byte(text))) {
		return nil, denied
	}
	return context.WithValue(ctx, textKey{}, documentText{tenant, connection, f.Action, f.Object, f.Record, text}), nil
}

func resolveDocumentText(ctx context.Context, c sdk.Connection, f sdk.DevelopmentProjection) error {
	tag, _ := f.Fields["document_text"].(string)
	if !strings.HasPrefix(tag, textPrefix) {
		return nil
	}
	v, ok := ctx.Value(textKey{}).(documentText)
	if !ok || v.tenant != c.TenantID || v.connection != c.Key || v.action != f.Action || v.object != f.Object || v.record != f.Record || tag != fmt.Sprintf("%s%x", textPrefix, sha256.Sum256([]byte(v.text))) {
		return denied
	}
	f.Fields["document_text"] = v.text
	return nil
}

// The index stores a digest, never the attachment. A read must supply the
// matching text through the current action's authorized projection again.
func (w *wire) queryDocuments(body []byte) (sdk.HTTPResponse, error) {
	in, err := readInput(body)
	if err != nil || in["record_kinds"] != nil || in["mode"] != nil || in["rerank"] != nil {
		return reply(400, fields{})
	}
	p := w.project
	title := textField(p.facts.Fields, "document_title")
	if title == "" {
		title = p.label(0)
	}
	hits := []fields{}
	fetch := w.op == "fetch"
	limit := int(minor(in, "top_k"))
	add := func(id, content string) {
		if fetch {
			if id != textField(in, "doc_id") {
				return
			}
		} else if len(hits) >= limit || (!matches(title, textField(in, "query")) && !matches(content, textField(in, "query"))) {
			return
		}
		hit := fields{"doc_id": id, "title": title}
		if in["result_content"] != "metadata" && in["include_content"] != false {
			hit["content"] = content
		}
		hits = append(hits, hit)
	}
	if p.external != "" {
		if w.state.collection("document_sources")[p.external] == nil {
			content, _ := p.facts.Fields["document_text"].(string)
			if content == "" {
				content = title
			}
			add(p.external, content)
		} else {
			content, _ := p.facts.Fields["document_text"].(string)
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
			docs := w.state.collection("documents")
			for _, id := range slices.Sorted(maps.Keys(docs)) {
				doc := docs[id]
				if doc["scope"] != p.external {
					continue
				}
				if content != "" && digest == textField(doc, "digest") {
					add(id, content)
				}
			}
		}
	}
	data := fields{"hits": hits}
	if fetch {
		if len(hits) == 0 {
			return reply(200, fields{"err_code": 1004})
		}
		data = hits[0]
	}
	return reply(200, fields{"err_code": 0, "data": data})
}
