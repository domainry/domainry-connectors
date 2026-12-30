package development

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"

	sdk "github.com/domainry/domainry-connector-sdk"
)

const localFiles = "file_storage/local"
const pdf = "document_generation/pdf"

// Use the production local adapter for validation, MIME handling and limits.
// A scenario owns a virtual root, never a path on the developer's machine.
func (w *wire) ExecuteFilesystem(ctx context.Context, r sdk.FilesystemRequest) (sdk.FilesystemResult, error) {
	var out sdk.FilesystemResult
	if ctx.Err() != nil || w.state == nil || w.state.Pair != localFiles || w.observed || r.Root != "/scenario" || !fs.ValidPath(r.Path) || r.Path == "." || strings.Contains(r.Path, "\\") {
		return out, denied
	}
	if w.state.Objects == nil {
		w.state.Objects = map[string]object{}
	}
	item, ok := w.state.Objects[r.Path]
	out.Path = r.Path
	switch r.Operation {
	case sdk.FilesystemOperationWrite:
		item.Content = string(r.Content)
		w.state.Objects[r.Path] = item
		out.Exists = true
	case sdk.FilesystemOperationRead:
		if !ok || int64(len(item.Content)) > r.MaxReadBytes {
			return out, denied
		}
		out.Content = []byte(item.Content)
		out.Exists = true
	case sdk.FilesystemOperationDelete:
		if !ok {
			return out, denied
		}
		delete(w.state.Objects, r.Path)
	default:
		return out, denied
	}
	out.Size = int64(len(item.Content))
	w.observed = true
	return out, nil
}
func (w *wire) ExecuteMQTT(context.Context, sdk.MQTTRequest) (sdk.MQTTResult, error) {
	return sdk.MQTTResult{}, denied
}

// Samples are opt-in, immutable examples, not effects. Never retain SQL,
// tool arguments or prompt text as lookup keys. No wildcard or default.
type sample struct {
	Operation string          `json:"operation"`
	Contract  string          `json:"contract_sha256"`
	Input     json.RawMessage `json:"input"`
	Output    json.RawMessage `json:"output,omitempty"`
	Failure   string          `json:"failure,omitempty"`
}

func sampleKey(op, contract string, raw json.RawMessage) (string, error) {
	var args map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !json.Valid(raw) || d.Decode(&args) != nil || args == nil {
		return "", denied
	}
	data, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s/%x", op, contract, sha256.Sum256(data)), nil
}
func (a *adapter) registerSample(s *state, x sample) error {
	for _, op := range a.descriptor.Operations {
		if op.Key != x.Operation || op.ContractSHA256 != x.Contract || (!a.sampled[op.Key] && !projectOperation(a.pair, op.Key) && !contextRead(a.pair, op.Key)) {
			continue
		}
		key, err := sampleKey(x.Operation, x.Contract, x.Input)
		if err != nil {
			return err
		}
		if x.Failure != "" {
			if len(x.Output) != 0 || (x.Failure != "rejected" && x.Failure != "unavailable") {
				return denied
			}
		} else {
			var obj map[string]json.RawMessage
			if json.Unmarshal(x.Output, &obj) != nil || obj == nil {
				return denied
			}
		}
		if s.Samples == nil {
			s.Samples = map[string]sample{}
		}
		if _, exists := s.Samples[key]; exists {
			return denied
		}
		x.Input = nil
		s.Samples[key] = x
		return nil
	}
	return denied
}
func (s *state) lookup(r sdk.CallRequest) (sdk.CallResult, error) {
	key, err := sampleKey(r.OperationKey, r.ContractSHA256, r.Payload)
	if err != nil {
		return sdk.CallResult{}, err
	}
	x, ok := s.Samples[key]
	if !ok {
		return sdk.CallResult{}, sdk.PermanentError("development.sample_missing", denied)
	}
	switch x.Failure {
	case "unavailable":
		return sdk.CallResult{}, sdk.RetryableError("development.unavailable", denied)
	case "rejected":
		return sdk.CallResult{}, sdk.PermanentError("development.rejected", denied)
	}
	return sdk.CallResult{Payload: x.Output}, nil
}
