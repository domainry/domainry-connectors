package development_test

import (
	"encoding/json"
	"fmt"
	dev "github.com/domainry/domainry-connectors/development"
	"testing"
)

func TestReferencePolicyAndMissingEvidence(t *testing.T) {
	n := 0
	for pair, build := range constructors {
		m := new(memory)
		real, e := build(&wireStub{})
		if e != nil {
			t.Fatal(pair, e)
		}
		for _, op := range real.Descriptor().Operations {
			cap := dev.Describe(pair, op.Key)
			if cap.Path != "reference" {
				continue
			}
			n++
			a, e := dev.Bind(build)(m)
			if e != nil {
				t.Fatal(pair, e)
			}
			ref := cap.Reference
			if ref == nil || ref.Source == "" || ref.Units == "" || ref.Region == "" || ref.DateField == "" || ref.VersionField == "" || ref.Update != "explicit_replay_only" {
				t.Fatal(pair, cap)
			}
			input := map[string]string{
				"get_daily":                   `{"latitude":35,"longitude":139,"start_date":"2026-01-01","end_date":"2026-01-01"}`,
				"list_factors":                `{"locale":"ja-JP","region":"JP","start_date":"2026-01-01","end_date":"2026-01-01"}`,
				"query_import_statistics":     `{"period_from":"2026-01","period_to":"2026-01","ncm":"00000000"}`,
				"search_china_hs_candidates":  `{"query":"demo"}`,
				"match_brazil_ncm_candidates": `{"hs6":"000000","product_attributes":{}}`,
			}[op.Key]
			payload := map[string]string{
				"get_daily":                   `{"days":[],"provider_status":"offline","source_version":"fixture","source_time":"2026-01-01T00:00:00Z"}`,
				"list_factors":                `{"factors":[],"source_version":"fixture","source_time":"2026-01-01T00:00:00Z"}`,
				"query_import_statistics":     `{"result":{"provider":"comex_stat","provider_payload":{"list":[]}}}`,
				"search_china_hs_candidates":  `{"result":{"provider":"china_hs_bianma","candidates":[]}}`,
				"match_brazil_ncm_candidates": `{"result":{"provider":"brazil_portal_unico_classif","candidates":[]}}`,
			}[op.Key]
			if _, e = m.call(t, build, op.Key, input); e == nil {
				t.Fatal(pair, "missing evidence returned success")
			}
			raw := fmt.Sprintf(`{"action":"sample","sample":{"operation":%q,"contract_sha256":%q,"input":%s,"output":%s}}`, op.Key, op.ContractSHA256, input, payload)
			if e = a.(changer).ChangeScenario(t.Context(), "demo", []byte(raw)); e != nil {
				t.Fatal(pair, e)
			}
			result, e := m.call(t, build, op.Key, input)
			if e != nil || !json.Valid(result.Payload) || string(result.Payload) != payload {
				t.Fatal(pair, e, string(result.Payload))
			}
			if _, e = m.call(t, build, op.Key, "{}"); e == nil {
				t.Fatal(pair, "silent fallback")
			}
		}
	}
	if n != 5 {
		t.Fatal(n)
	}
}
