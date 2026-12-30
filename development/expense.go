package development

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	sdk "github.com/domainry/domainry-connector-sdk"
	"io"
	"regexp"
	"strings"
)

// Accept only bounded text-layer receipts. Never infer money from a file hash.
var pdfText = regexp.MustCompile(`(?:<([0-9A-Fa-f]+)>|\(([^()\\]+)\))\s*Tj\b`)
var receiptSupplier = regexp.MustCompile(`(?im)^(?:supplier|vendor|merchant)\s*:\s*([^\r\n]{1,128})$`)
var receiptTotal = regexp.MustCompile(`(?im)^(?:grand )?total[: ]+([A-Z]{3}) +([0-9]{1,12}\.[0-9]{2})$`)
var receiptDate = regexp.MustCompile(`\b[0-9]{4}-[0-9]{2}-[0-9]{2}\b`)

func expense(raw []byte) (fields, error) {
	unsupported := sdk.PermanentError("development.document_unsupported", denied)
	if len(raw) > 1<<20 || !bytes.HasPrefix(raw, []byte("%PDF-")) || !bytes.Contains(raw, []byte("%%EOF")) {
		return nil, unsupported
	}
	var lines []string
	remaining := int64(2 << 20)
	for n := 0; n < 64; n++ {
		header, rest, ok := bytes.Cut(raw, []byte("stream"))
		if !ok {
			break
		}
		content, tail, ok := bytes.Cut(rest, []byte("endstream"))
		if !ok {
			return nil, unsupported
		}
		raw = tail
		content = bytes.TrimPrefix(bytes.TrimPrefix(content, []byte("\r")), []byte("\n"))
		if bytes.Contains(header, []byte("/FlateDecode")) {
			reader, e := zlib.NewReader(bytes.NewReader(content))
			if e != nil {
				return nil, unsupported
			}
			content, e = io.ReadAll(io.LimitReader(reader, remaining+1))
			reader.Close()
			if e != nil {
				return nil, unsupported
			}
		}
		remaining -= int64(len(content))
		if remaining < 0 {
			return nil, unsupported
		}
		for _, v := range pdfText.FindAllSubmatch(content, 512) {
			value := v[2]
			if len(v[1]) > 0 {
				var e error
				value, e = hex.DecodeString(string(v[1]))
				if e != nil {
					return nil, unsupported
				}
			}
			lines = append(lines, strings.TrimSpace(string(value)))
		}
	}
	text := strings.Join(lines, "\n")
	supplier, total := receiptSupplier.FindAllStringSubmatch(text, 2), receiptTotal.FindAllStringSubmatch(text, 2)
	if len(supplier) != 1 || len(total) != 1 {
		return nil, unsupported
	}
	var rows []fields
	for _, v := range [][2]string{{"supplier_name", supplier[0][1]}, {"total_amount", total[0][2]}, {"currency", strings.ToUpper(total[0][1])}, {"invoice_date", receiptDate.FindString(text)}} {
		if v[1] != "" {
			rows = append(rows, fields{"type": v[0], "mention_text": v[1], "confidence": 1})
		}
	}
	return fields{"text": strings.Join([]string{supplier[0][1], total[0][1], total[0][2]}, " "), "entities": rows}, nil
}
