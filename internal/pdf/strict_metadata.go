package pdf

import (
	"bytes"
	"context"
	"errors"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// StrictMetadataStreamBytes decodes a resolved catalog Metadata stream strictly
// from its proven physical extent, verified filter order and DecodeParms, and
// complete stage-by-stage decoding within the 1 MiB metadata budget (ISO 32000-1
// 7.3.8.1-2, Table 5, 7.4.2-5, 14.3.2). It never reuses cached decoded content
// or accepts repaired filter output.
//
// Unlike SyntaxStrictStreamBytes (used for XFA), it:
//   - tolerates unrelated duplicate keys in the stream dictionary (and duplicate
//     Type when unencrypted) while rejecting duplicates on any stream-defining
//     key (Subtype, Length, Filter, DecodeParms, F, FFilter, FDecodeParms, and
//     Type when encrypted);
//   - supports a leading Crypt filter validated through the existing vetted
//     crypt-filter checks (including Identity and EncryptMetadata=false);
//   - returns a diagnostic code describing why unproven bytes were refused. When the
//     trailers do not prove which encryption dictionary is in force, that is the
//     reason instead of the crypt filters found in one.
func (d *Document) StrictMetadataStreamBytes(ctx context.Context, ref Ref) ([]byte, bool, string, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, false, "", err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, false, "metadata_unreadable", nil
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()

	v, err := d.SyntaxObject(ctx, ref)
	if err != nil {
		if stop := strictMetadataStop(ctx, err); stop != nil {
			return nil, false, "", stop
		}
		return nil, false, "metadata_unreadable", nil
	}
	if v.Kind != "stream" {
		if stop := ctx.Err(); stop != nil {
			return nil, false, "", stop
		}
		return nil, false, "metadata_unreadable", nil
	}
	w := *d.reader
	w.ctx, w.nodes = ctx, 0

	dupKeys := []string{"Subtype", "Length", "Filter", "DecodeParms", "F"}
	if w.cpu.Encrypt != nil {
		dupKeys = append(dupKeys, "Type")
	}
	if hasDuplicateDictKeys(v, dupKeys) {
		return nil, false, "duplicate_key", nil
	}

	external, unprovenF, err := d.strictStreamExternalF(ctx, &w, v)
	if err != nil {
		return nil, false, "", err
	}
	if external {
		return nil, false, "external_metadata_stream", nil
	}
	if unprovenF {
		return nil, false, "metadata_unreadable", nil
	}

	sd, stored, exact, err := w.provenStreamChecked(ref, v, true)
	if err != nil {
		if stop := strictMetadataStop(ctx, err); stop != nil {
			return nil, false, "", stop
		}
		return nil, false, "metadata_extent_unproven", nil
	}
	if sd == nil || !exact {
		if stop := ctx.Err(); stop != nil {
			return nil, false, "", stop
		}
		return nil, false, "metadata_extent_unproven", nil
	}

	pipeline, diag, err := d.strictStreamFilterPipelineWithOptions(ctx, &w, v, true)
	if err != nil {
		if stop := strictMetadataStop(ctx, err); stop != nil {
			return nil, false, "", stop
		}
		return nil, false, "metadata_filter_unproven", nil
	}
	if diag != "" {
		if stop := ctx.Err(); stop != nil {
			return nil, false, "", stop
		}
		return nil, false, diag, nil
	}

	unsupported := "metadata_crypt_filter_unsupported"
	if security := d.Facts.Encryption.Security; security != nil && !security.SourceVerified {
		unsupported = "encryption_dictionary_unverified"
	}
	var cryptName string
	decodeStages := pipeline
	if len(pipeline) > 0 && pipeline[0].Name == "Crypt" {
		if !w.effectiveCryptFilterSupported(pipeline[0], ref, 0) {
			if stop := ctx.Err(); stop != nil {
				return nil, false, "", stop
			}
			return nil, false, unsupported, nil
		}
		if stop := ctx.Err(); stop != nil {
			return nil, false, "", stop
		}
		cryptName = "Identity"
		if pipeline[0].DecodeParms != nil {
			if n, ok := pipeline[0].DecodeParms["Name"].(types.Name); ok && n != "" {
				cryptName = n.Value()
			}
		}
		decodeStages = pipeline[1:]
	}

	limit := min(d.reader.limits.Bytes, maxMetadataBytes)
	if limit < 0 {
		return nil, false, "metadata_byte_limit", nil
	}
	if w.cpu.Encrypt != nil {
		if int64(len(sd.Raw)) > limit || int64(len(stored)) > limit+32 {
			return nil, false, "metadata_byte_limit", nil
		}
		security := d.Facts.Encryption.Security
		if security == nil || security.V.Value == nil {
			return nil, false, unsupported, nil
		}
		// ISO 32000-1 Table 21: EncryptMetadata is meaningful only when V >= 4.
		emdFalse := *security.V.Value >= 4 &&
			security.EncryptMetadata.State == StatePresent &&
			security.EncryptMetadata.Value != nil && !*security.EncryptMetadata.Value
		isTypeMetadata, err := d.strictStreamTypeIsMetadata(ctx, &w, v)
		if err != nil {
			return nil, false, "", err
		}
		if stop := ctx.Err(); stop != nil {
			return nil, false, "", stop
		}
		switch {
		// ISO 32000-1 7.6.5: an explicit non-Identity Crypt filter overrides
		// the default EncryptMetadata=false bypass.
		case cryptName == "Identity" || (emdFalse && isTypeMetadata && cryptName == ""):
			if !bytes.Equal(stored, sd.Raw) {
				if stop := ctx.Err(); stop != nil {
					return nil, false, "", stop
				}
				return nil, false, unsupported, nil
			}
		case cryptName == "" || (security.StmF.Value != nil && cryptName == *security.StmF.Value):
			decrypted, err := decryptObjectStream(stored, w.cpu.EncKey, ref, security)
			if stop := strictMetadataStop(ctx, err); stop != nil {
				return nil, false, "", stop
			}
			if err != nil || !bytes.Equal(decrypted, sd.Raw) {
				return nil, false, "metadata_decode_failed", nil
			}
			stored = decrypted
		default:
			// Named crypt filter different from StmF while EncryptMetadata is true:
			// decryptObjectStream binds StmF only, so leave this combination undecided.
			return nil, false, unsupported, nil
		}
	} else if int64(len(stored)) > limit {
		return nil, false, "metadata_byte_limit", nil
	}

	decoded, diag, err := decodeStrictFilterPipeline(&w, stored, decodeStages, limit)
	if err != nil {
		if stop := strictMetadataStop(ctx, err); stop != nil {
			return nil, false, "", stop
		}
		return nil, false, "metadata_decode_failed", nil
	}
	if diag != "" {
		if stop := ctx.Err(); stop != nil {
			return nil, false, "", stop
		}
		return nil, false, diag, nil
	}
	if stop := ctx.Err(); stop != nil {
		return nil, false, "", stop
	}
	return decoded, true, "", nil
}

// strictStreamExternalF reports whether a metadata stream's F entry names an
// external file (ISO 32000-1 Table 5 & 7.3.9). Absent or null F (direct or
// indirect resolving to null) is treated as omitted, and FFilter/FDecodeParms
// apply only when F is present.
func (d *Document) strictStreamExternalF(ctx context.Context, w *walker, v SyntaxValue) (external, unproven bool, err error) {
	val, ok := v.Dict["F"]
	if !ok {
		return false, false, nil
	}
	var seen map[Ref]bool
	for hops := 0; val.Kind == "reference" && val.Ref != nil; hops++ {
		if err := w.budget(0); err != nil {
			if stop := strictMetadataStop(ctx, err); stop != nil {
				return false, false, stop
			}
			return false, true, nil
		}
		if hops >= 32 {
			return false, true, nil
		}
		if seen == nil {
			seen = map[Ref]bool{}
		}
		if seen[*val.Ref] {
			return false, true, nil
		}
		seen[*val.Ref] = true
		next, err := d.SyntaxObject(ctx, *val.Ref)
		if err != nil {
			if stop := strictMetadataStop(ctx, err); stop != nil {
				return false, false, stop
			}
			return false, true, nil
		}
		if next.Kind == "unverified" || next.Kind == "invalid" {
			if stop := ctx.Err(); stop != nil {
				return false, false, stop
			}
			return false, true, nil
		}
		val = next
	}
	if val.Kind == "null" {
		return false, false, nil
	}
	return true, false, nil
}

func (d *Document) strictStreamTypeIsMetadata(ctx context.Context, w *walker, v SyntaxValue) (bool, error) {
	val, ok := v.Dict["Type"]
	if !ok {
		return false, nil
	}
	var seen map[Ref]bool
	for hops := 0; val.Kind == "reference" && val.Ref != nil; hops++ {
		if err := w.budget(0); err != nil {
			if stop := strictMetadataStop(ctx, err); stop != nil {
				return false, stop
			}
			return false, nil
		}
		if hops >= 32 {
			return false, nil
		}
		if seen == nil {
			seen = map[Ref]bool{}
		}
		if seen[*val.Ref] {
			return false, nil
		}
		seen[*val.Ref] = true
		next, err := d.SyntaxObject(ctx, *val.Ref)
		if err != nil {
			if stop := strictMetadataStop(ctx, err); stop != nil {
				return false, stop
			}
			return false, nil
		}
		if next.Kind == "unverified" || next.Kind == "invalid" {
			if stop := ctx.Err(); stop != nil {
				return false, stop
			}
			return false, nil
		}
		val = next
	}
	return val.Kind == "name" && val.Name == "Metadata", nil
}

func resolveStrictCryptParms(w *walker, slot SyntaxValue, resolve func(SyntaxValue) (SyntaxValue, bool, error)) (types.Dict, bool, error) {
	if len(slot.Dict) == 0 {
		return nil, true, nil
	}
	out := types.Dict{}
	for _, key := range slot.Keys {
		if err := w.budget(0); err != nil {
			return nil, false, err
		}
		val, ok, err := resolve(slot.Dict[key])
		if err != nil || !ok {
			return nil, false, err
		}
		switch key {
		case "Type":
			if val.Kind != "name" || val.Name != "CryptFilterDecodeParms" {
				return nil, false, nil
			}
			out[key] = types.Name(val.Name)
		case "Name":
			if val.Kind != "name" || val.Name == "" {
				return nil, false, nil
			}
			out[key] = types.Name(val.Name)
		default:
			return nil, false, nil
		}
	}
	return out, true, nil
}

func strictMetadataStop(ctx context.Context, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return ctx.Err()
}
