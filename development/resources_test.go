package development_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	"github.com/domainry/domainry-connectors/providers/document_generation/pdf"
	"github.com/domainry/domainry-connectors/providers/external_database/postgres"
	"github.com/domainry/domainry-connectors/providers/file_storage/local"
)

func (*wireStub) ExecuteFilesystem(context.Context, sdk.FilesystemRequest) (sdk.FilesystemResult, error) {
	panic("disk")
}
func (*wireStub) ExecuteMQTT(context.Context, sdk.MQTTRequest) (sdk.MQTTResult, error) { panic("mqtt") }

func TestVirtualRoot(t *testing.T) {
	m := new(memory)
	for _, x := range []struct {
		op, in string
		ok     bool
	}{
		{"put_text", `{"path":"../report.txt","content":"secret"}`, false},
		{"put_text", `{"path":"billing/report.txt","content":"order-112"}`, true},
		{"get_text", `{"path":"billing/report.txt"}`, true},
		{"delete", `{"path":"billing/report.txt"}`, true},
		{"get_text", `{"path":"billing/report.txt"}`, false},
	} {
		out, e := m.call(t, local.New, x.op, x.in)
		if (e == nil) != x.ok || x.ok && x.op == "get_text" && !strings.Contains(string(out.Payload), "order-112") {
			t.Fatal(x, e, string(out.Payload))
		}
	}
	out, e := new(memory).call(t, pdf.New, "render_pdf", `{"title":"Receipt","content":"order-112"}`)
	if e != nil || !strings.Contains(string(out.Payload), "JVBER") {
		t.Fatal(e, string(out.Payload))
	}
}

type changer interface {
	ChangeScenario(context.Context, string, []byte) error
}

func TestParameterMatching(t *testing.T) {
	m := new(memory)
	a, err := dev.Bind(postgres.New)(m)
	if err != nil {
		t.Fatal(err)
	}
	input := `{"query":"SELECT id FROM orders WHERE id = $1","args":[9007199254740993]}`
	seed := func(hash string) error {
		b := fmt.Sprintf(`{"action":"sample","sample":{"operation":"sample_query","contract_sha256":%q,"input":%s,"output":{"columns":["id"],"rows":[{"id":"A"}],"row_count":1,"truncated":false}}}`, hash, input)
		return a.(changer).ChangeScenario(t.Context(), "db", []byte(b))
	}
	for _, op := range a.Descriptor().Operations {
		if op.Key != "sample_query" {
			continue
		}
		if seed("wrong") == nil {
			t.Fatal("stale contract")
		}
		if err := seed(op.ContractSHA256); err != nil {
			t.Fatal(err)
		}
		if seed(op.ContractSHA256) == nil {
			t.Fatal("duplicate")
		}
	}
	if strings.Contains(string(m.data), "SELECT") {
		t.Fatal("stored SQL")
	}
	out, err := m.call(t, postgres.New, "sample_query", `{"args":[9007199254740993],"query":"SELECT id FROM orders WHERE id = $1"}`)
	if err != nil || !json.Valid(out.Payload) || !strings.Contains(string(out.Payload), `"A"`) {
		t.Fatal(err)
	}
	if _, err := m.call(t, postgres.New, "sample_query", strings.Replace(input, "993", "992", 1)); err == nil {
		t.Fatal("cross-order sample")
	}
}
