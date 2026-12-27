package pdf

import (
	"context"
	"fmt"
)

// SourceState describes what the selected PDF source contained. It deliberately
// does not turn a missing or unsupported source into a validation result.
type SourceState string

const (
	StateMissing     SourceState = "missing"
	StateNull        SourceState = "null"
	StatePresent     SourceState = "present"
	StateUnsupported SourceState = "unsupported"
)

// InfoContainer preserves the physical trailer value and the resolved type.
// StatePresent requires an existing, identity-checked dictionary. Raw is an
// owned copy of the trailer token, never a synthesized reference.
type InfoContainer struct {
	State        SourceState `json:"state"`
	Raw          []byte      `json:"raw,omitempty"`
	Ref          *Ref        `json:"ref,omitempty"`
	ResolvedType string      `json:"resolved_type,omitempty"`
	Increment    int         `json:"increment,omitempty"`
}

type StringEncoding string

const (
	EncodingNone    StringEncoding = ""
	EncodingLiteral StringEncoding = "literal"
	EncodingHex     StringEncoding = "hex"
)

// SelectedString preserves the selected Info value and its source spelling.
// Bytes are decoded PDF string bytes, not a Unicode or accessibility verdict.
type SelectedString struct {
	State     SourceState    `json:"state"`
	Encoding  StringEncoding `json:"encoding,omitempty"`
	Bytes     []byte         `json:"bytes,omitempty"`
	Ref       *Ref           `json:"ref,omitempty"`
	Increment int            `json:"increment,omitempty"`
}

// MetadataFilter is an owned, bounded description of a stream filter. The
// DecodeParams value describes syntax and does not select XMP semantics.
type MetadataFilter struct {
	Name         string `json:"name"`
	DecodeParams string `json:"decode_params,omitempty"`
}

// CatalogMetadata describes the effective Catalog Metadata source after
// bounded standard filter decoding.
type CatalogMetadata struct {
	State               SourceState      `json:"state"`
	Ref                 *Ref             `json:"ref,omitempty"`
	Increment           int              `json:"increment,omitempty"`
	Subtype             string           `json:"subtype,omitempty"`
	FilterPresent       bool             `json:"filter_present"`
	DecodeParamsPresent bool             `json:"decode_params_present"`
	Filters             []MetadataFilter `json:"filters,omitempty"`
	RawLength           int64            `json:"raw_length,omitempty"`
	Bytes               []byte           `json:"bytes,omitempty"`
	Diagnostic          string           `json:"diagnostic,omitempty"`
}

const maxMetadataBytes int64 = 1 << 20

func metadataContext(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("missing context")
	}
	return ctx.Err()
}
