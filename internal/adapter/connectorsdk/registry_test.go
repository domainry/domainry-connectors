package connectorsdk

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	connector "github.com/domainry/domainry-connector-sdk"
	"github.com/domainry/domainry-foundation/telemetry"
)

func TestBuildRegistryValidatesAndFreezesProviderSet(t *testing.T) {
	operation := connector.CallOperation[struct{}, struct{}]{
		ConnectorKey: "test", ProviderKey: "fake", Key: "probe",
		ContractSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Reliability:    connector.ReliabilityContract{Effect: connector.EffectRead, Idempotency: connector.IdempotencyContract{Strategy: connector.IdempotencyNatural}, Reconciliation: connector.ReconciliationNone, Compensation: connector.CompensationContract{Mode: connector.CompensationNone}},
	}
	bound, err := connector.BindCall(operation, func(context.Context, connector.TypedRequest[struct{}]) (connector.TypedResult[struct{}], error) {
		return connector.TypedResult[struct{}]{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := connector.NewProvider(connector.ProviderSchema{ConnectorKey: "test", ProviderKey: "fake", ProviderRevision: "1.0.0"}, bound)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := BuildRegistry(connector.ProviderSet{Providers: []connector.Adapter{provider}})
	if err != nil {
		t.Fatal(err)
	}
	if !registry.Frozen() {
		t.Fatal("Registry is not frozen")
	}
	registered, found := registry.Provider("test", "fake")
	if !found {
		t.Fatal("registered Provider is missing")
	}
	if _, err := registered.Call(t.Context(), connector.CallRequest{
		ConnectorKey:   operation.ConnectorKey,
		ProviderKey:    operation.ProviderKey,
		OperationKey:   operation.Key,
		ContractSHA256: operation.ContractSHA256,
		Mode:           connector.ModeCall,
		Payload:        json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	metric := `domainry_library_operation_duration_seconds_count{library="connectors",operation="call",outcome="success"}`
	if output := telemetry.LibraryOpenMetrics(t.Context()); !strings.Contains(output, metric) {
		t.Fatalf("Connector registry call did not reach the process-owned library collector:\n%s", output)
	}
}
