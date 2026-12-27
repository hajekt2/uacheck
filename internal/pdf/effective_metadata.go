package pdf

import (
	"bytes"
	"context"
	"fmt"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

func (d *Document) effectiveMetadataReaderAvailable() error {
	if d == nil || d.reader == nil || d.reader.cpu == nil {
		return fmt.Errorf("missing PDF reader")
	}
	cpu := d.reader.cpu
	if cpu.Read == nil {
		return fmt.Errorf("missing PDF read context")
	}
	return nil
}

// EffectiveInfoString returns one selected Info dictionary string without applying a
// text encoding policy. Wrong types are explicit unsupported observations.
func (d *Document) EffectiveInfoString(ctx context.Context, key string) (SelectedString, error) {
	result := SelectedString{State: StateMissing}
	if err := metadataContext(ctx); err != nil {
		return result, err
	}
	if key == "" {
		return result, fmt.Errorf("empty Info key")
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	container, info, err := d.effectiveInfoDictionary(ctx)
	if err != nil {
		return result, err
	}
	if container.State != StatePresent {
		result.State = container.State
		return result, nil
	}
	cpu := d.reader.cpu
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	incr := container.Increment
	raw, found := info.Find(key)
	if !found || raw == nil {
		if !found && d.InfoRef != nil {
			state, known, err := d.effectiveInfoKeyState(ctx, key)
			if err != nil {
				return result, err
			}
			if !known {
				result.State = StateUnsupported
				return result, nil
			}
			switch state {
			case StateNull:
				result.State = StateNull
			case StatePresent:
				result.State = StateUnsupported
			}
		}
		if found {
			result.State = StateNull
		}
		return result, nil
	}
	result.Ref = objectRef(raw)
	if result.Ref != nil {
		incr = 0
	}
	if ok, err := w.effectiveReferenceMatches(raw, 0); err != nil {
		return result, err
	} else if !ok {
		return SelectedString{State: StateUnsupported, Ref: result.Ref}, nil
	}
	resolved, valueIncr, err := cpu.DereferenceWithIncr(raw)
	if err != nil {
		return SelectedString{State: StateUnsupported, Ref: result.Ref}, nil
	}
	if result.Ref != nil {
		incr = valueIncr
	}
	result.Increment = incr
	switch value := resolved.(type) {
	case nil:
		result.State = StateNull
	case types.StringLiteral:
		b, err := types.Unescape(value.Value())
		if err != nil {
			return SelectedString{State: StateUnsupported, Ref: result.Ref, Increment: incr}, nil
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.State, result.Encoding, result.Bytes = StatePresent, EncodingLiteral, append([]byte(nil), b...)
	case types.HexLiteral:
		b, err := value.Bytes()
		if err != nil {
			return SelectedString{State: StateUnsupported, Ref: result.Ref, Increment: incr}, nil
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.State, result.Encoding, result.Bytes = StatePresent, EncodingHex, append([]byte(nil), b...)
	default:
		result.State = StateUnsupported
	}
	return result, nil
}

// effectiveInfoKeyState preserves distinctions pdfcpu's generic dictionary
// representation can drop: a missing key, a PDF null value, and a physically
// present non-null value. It parses only the selected Info dictionary's
// top-level key/value pairs.
func (d *Document) effectiveInfoKeyState(ctx context.Context, key string) (SourceState, bool, error) {
	return d.effectiveDictionaryKeyState(ctx, *d.InfoRef, key)
}

func (d *Document) effectiveDictionaryKeyState(ctx context.Context, ref Ref, key string) (SourceState, bool, error) {
	raw, known, err := d.ObjectBytes(ctx, ref)
	if err != nil || !known {
		return StateMissing, known, err
	}
	entry, found, err := readerTopLevelEntry(ctx, d.reader, raw, key)
	if err != nil {
		return StateMissing, true, err
	}
	if !found {
		return StateMissing, true, nil
	}
	if bytes.Equal(entry.data, []byte("null")) {
		return StateNull, true, nil
	}
	return StatePresent, true, nil
}

// readerTopLevelEntry decodes standard name escapes for general source facts.
func readerTopLevelEntry(ctx context.Context, reader *walker, data []byte, key string) (objectRawNode, bool, error) {
	w := *reader
	w.ctx = ctx
	w.nodes = 0
	l := objectRawLexer{w: &w, data: data, skipNestedCharges: true}
	if err := l.space(); err != nil {
		return objectRawNode{}, false, err
	}
	if l.pos+1 >= len(data) || data[l.pos] != '<' || data[l.pos+1] != '<' {
		return objectRawNode{}, false, fmt.Errorf("raw dictionary missing")
	}
	l.pos += 2
	for {
		if err := l.space(); err != nil {
			return objectRawNode{}, false, err
		}
		if l.pos+1 < len(data) && data[l.pos] == '>' && data[l.pos+1] == '>' {
			return objectRawNode{}, false, nil
		}
		if l.pos >= len(data) || data[l.pos] != '/' {
			return objectRawNode{}, false, fmt.Errorf("raw dictionary key missing")
		}
		if err := l.step(); err != nil {
			return objectRawNode{}, false, err
		}
		name, err := l.regular()
		if err != nil {
			return objectRawNode{}, false, err
		}
		decoded, err := types.DecodeName(name)
		if err != nil {
			return objectRawNode{}, false, err
		}
		value, err := l.value(1)
		if err != nil {
			return objectRawNode{}, false, err
		}
		if decoded == key {
			return value, true, nil
		}
	}
}

// EffectiveCatalogMetadata returns the effective Catalog Metadata source after standard
// lossless filters. It preserves source types and never repairs XML.
func (d *Document) EffectiveCatalogMetadata(ctx context.Context) (CatalogMetadata, error) {
	result := CatalogMetadata{State: StateMissing}
	if err := metadataContext(ctx); err != nil {
		return result, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	if cpu := w.cpu; cpu.Root != nil {
		if ok, err := w.effectiveReferenceMatches(*cpu.Root, 0); err != nil {
			return result, err
		} else if !ok {
			return CatalogMetadata{State: StateUnsupported, Diagnostic: "metadata_reference_mismatch"}, nil
		}
	}
	catalog, err := d.reader.cpu.Catalog()
	if err != nil {
		return result, err
	}
	raw, found := catalog.Find("Metadata")
	if !found || raw == nil {
		if found {
			result.State = StateNull
		} else if d.CatalogRef != nil {
			state, known, err := d.effectiveDictionaryKeyState(ctx, *d.CatalogRef, "Metadata")
			if err != nil {
				return result, err
			}
			if !known {
				result.State = StateUnsupported
			} else if state == StatePresent {
				result.State = StateUnsupported
			} else {
				result.State = state
			}
		}
		return result, nil
	}
	result.Ref = objectRef(raw)
	if result.Ref == nil {
		result.State = StateUnsupported
		return result, nil
	}
	// Match the selected generation. Generic dereferencing may silently accept
	// stale generation references; that is not a known metadata source.
	if ok, err := w.effectiveReferenceMatches(raw, 0); err != nil {
		return result, err
	} else if !ok {
		result.State = StateUnsupported
		result.Diagnostic = "metadata_reference_mismatch"
		return result, nil
	}
	var incr int
	if result.Ref != nil {
		var resolved types.Object
		resolved, incr, err = d.reader.cpu.DereferenceWithIncr(raw)
		if err == nil && resolved == nil {
			result.State = StateNull
			return result, nil
		}
		if err != nil {
			result.State = StateUnsupported
			return result, nil
		}
	}
	result.Increment = incr
	sd, _, err := d.reader.cpu.DereferenceStreamDict(raw)
	if err != nil || sd == nil {
		result.State = StateUnsupported
		return result, nil
	}
	if subtype := sd.Subtype(); subtype != nil {
		result.Subtype = *subtype
	}
	_, result.FilterPresent = sd.Dict.Find("Filter")
	_, result.DecodeParamsPresent = sd.Dict.Find("DecodeParms")
	if result.Ref != nil {
		physicalFilter, err := d.effectiveRawKeyPresent(ctx, *result.Ref, "Filter")
		if err != nil {
			return result, err
		}
		physicalDecodeParams, err := d.effectiveRawKeyPresent(ctx, *result.Ref, "DecodeParms")
		if err != nil {
			return result, err
		}
		result.FilterPresent = result.FilterPresent || physicalFilter
		result.DecodeParamsPresent = result.DecodeParamsPresent || physicalDecodeParams
	}
	for _, filter := range sd.FilterPipeline {
		item := MetadataFilter{Name: filter.Name}
		if filter.DecodeParms != nil {
			item.DecodeParams = filter.DecodeParms.PDFString()
		}
		result.Filters = append(result.Filters, item)
	}
	if sd.StreamLength != nil {
		result.RawLength = *sd.StreamLength
	}
	if result.RawLength == 0 && len(sd.Raw) > 0 {
		result.RawLength = int64(len(sd.Raw))
	}
	if result.RawLength < 0 || result.RawLength > min(maxMetadataBytes, d.reader.limits.Bytes) {
		result.Diagnostic = "metadata_byte_limit"
		result.State = StateUnsupported
		return result, nil
	}
	if result.Subtype != "XML" {
		result.State = StateUnsupported
		result.Diagnostic = "metadata_subtype_unsupported"
		return result, nil
	}
	for _, key := range []string{"Type", "Subtype", "Length", "Filter", "DecodeParms"} {
		ok, err := w.effectiveReferencesMatch(sd.Dict[key], 0)
		if err != nil {
			return result, err
		}
		if !ok {
			result.State = StateUnsupported
			result.Diagnostic = "metadata_reference_mismatch"
			return result, nil
		}
	}
	if ok, err := w.effectiveSourceReferencesMatch(*result.Ref,
		[]string{"Type", "Subtype", "Length", "Filter", "DecodeParms"}, 0); err != nil {
		return result, err
	} else if !ok {
		result.State = StateUnsupported
		result.Diagnostic = "metadata_reference_mismatch"
		return result, nil
	}
	for i, filter := range sd.FilterPipeline {
		switch filter.Name {
		case "FlateDecode", "LZWDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode":
		case "Crypt":
			if i != 0 || !w.effectiveCryptFilterSupported(filter, *result.Ref, 0) {
				result.State = StateUnsupported
				result.Diagnostic = "metadata_crypt_filter_unsupported"
				return result, nil
			}
		default:
			result.State = StateUnsupported
			result.Diagnostic = "metadata_filter_unsupported"
			return result, nil
		}
	}
	if _, external := sd.Dict.Find("F"); external {
		result.State = StateUnsupported
		result.Diagnostic = "external_metadata_stream"
		return result, nil
	}

	if err := ctx.Err(); err != nil {
		return result, err
	}
	// Copy the dictionary value so the decoder cache cannot change later reads.
	// The fork bounds every filter stage. Predecoded/identity data also needs an
	// explicit ceiling because DecodeLengthWithLimit returns cached bytes as-is.
	limit := min(maxMetadataBytes, d.reader.limits.Bytes)
	if int64(len(sd.Raw)) > limit || int64(len(sd.Content)) > limit {
		result.State = StateUnsupported
		result.Diagnostic = "metadata_byte_limit"
		return result, nil
	}
	decoded, err := sd.DecodeLengthWithLimit(-1, limit)
	if err != nil {
		result.State = StateUnsupported
		result.Diagnostic = "metadata_decode_failed"
		return result, nil
	}
	result.Bytes = append([]byte(nil), decoded...)
	if int64(len(result.Bytes)) > maxMetadataBytes {
		result.State = StateUnsupported
		result.Bytes = nil
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if result.RawLength == 0 {
		result.RawLength = int64(len(result.Bytes))
	}
	result.State = StatePresent
	return result, nil
}

func (d *Document) effectiveRawKeyPresent(ctx context.Context, ref Ref, key string) (bool, error) {
	raw, known, err := d.ObjectBytes(ctx, ref)
	if err != nil {
		return false, err
	}
	if !known {
		return false, fmt.Errorf("raw object source unavailable")
	}
	_, found, err := readerTopLevelEntry(ctx, d.reader, raw, key)
	return found, err
}

// InfoTextString adds standard text decoding to the typed raw Info source.
// Missing/null/unsupported remain typed states. Invalid encodings return an
// explicit TextStringError, never replacement text or a validation outcome.
func (d *Document) InfoTextString(ctx context.Context, key string) (SelectedString, TextString, error) {
	source, err := d.EffectiveInfoString(ctx, key)
	if err != nil || source.State != StatePresent {
		return source, TextString{}, err
	}
	text, err := DecodeTextString(source.Bytes)
	return source, text, err
}
