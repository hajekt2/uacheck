package structure

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"ua1.dev/uacheck/internal/pdf"
)

const SchemaVersion = "objects-1"

// Notice keeps a snapshot from reading as a validation result.
const Notice = "This is the syntax of the PDF as uacheck read it, not a check: it has no results and no verdict. uacheck check gives those."

// Output contains source/xref syntax, not an accessibility structure model.
// objects-1 replaces the removed semantic structure-1 projection.
type Output struct {
	SchemaVersion string        `json:"schema_version"`
	Notice        string        `json:"notice"`
	SHA256        string        `json:"sha256"`
	Document      *pdf.Document `json:"document"`
}

// Extract parses bytes locally. CLI callers isolate this cooperative parser in
// a subprocess; callers embedding it must provide their own process watchdog.
func Extract(ctx context.Context, data []byte) (*Output, error) {
	document, err := pdf.ReadStructure(ctx, data)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(data)
	return &Output{SchemaVersion: SchemaVersion, Notice: Notice, SHA256: hex.EncodeToString(digest[:]), Document: document}, nil
}

// ExtractContent requests the NoRepair certificate and full content/source
// inventory. A refused certificate remains explicit in a partial snapshot.
func ExtractContent(ctx context.Context, data []byte) (*Output, error) {
	document, err := pdf.Read(ctx, data)
	if err != nil {
		return nil, err
	}
	if err = document.ObserveContent(ctx); err != nil {
		return nil, err
	}
	document.Navigation, err = document.NavigationSyntax(ctx, document.Structure, document.Content)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(data)
	return &Output{SchemaVersion: SchemaVersion, Notice: Notice, SHA256: hex.EncodeToString(digest[:]), Document: document}, nil
}
