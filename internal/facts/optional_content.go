package facts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var (
	_ rule.Target = (*OptionalContentConfig)(nil)
	_ rule.Target = OptionalContentSlot{}
)

const (
	// maxOptionalContentConfigs bounds how many entries of OCProperties /Configs
	// are inspected for one document.
	maxOptionalContentConfigs = 10_000
	// maxOptionalContentNameBytes bounds cumulative raw Name string bytes decoded
	// across one traversal, charged per dictionary including repeated indirect Name
	// strings.
	maxOptionalContentNameBytes = 4 << 20

	// WhyOptionalContentNameLimit is set on OptionalContentName.Why when decoding
	// a Name string would exceed the per-traversal raw byte budget.
	WhyOptionalContentNameLimit = "name-read-limit"
)

// OptionalContentState distinguishes an entry or slot that is absent, null (or a
// proven-undefined indirect reference per ISO 32000-1, 7.3.10), present with its
// expected object kind, or unknown (malformed, unreadable, unresolved, duplicated
// or over budget).
type OptionalContentState int

const (
	OptionalContentUnknown OptionalContentState = iota
	OptionalContentAbsent
	OptionalContentNull
	OptionalContentPresent
)

// OptionalContent holds the optional content configuration dictionaries of a
// document (ISO 32000-1, 8.11.4.2 Table 100 and 8.11.4.3 Table 101).
type OptionalContent struct {
	// CatalogUnknown is true when the document catalog itself could not be read
	// as a dictionary, rather than OCProperties.
	CatalogUnknown bool
	// State is the state of the Catalog OCProperties entry.
	State     OptionalContentState
	Why       string
	ValueKind string

	// Default is the OCProperties D entry (ISO 32000-1, Table 100, Required).
	Default OptionalContentSlot

	// ConfigsState is the state of the OCProperties Configs entry (Table 100).
	ConfigsState     OptionalContentState
	ConfigsWhy       string
	ConfigsValueKind string
	// Configs lists the inspected entries of the Configs array up to the bound.
	Configs []OptionalContentSlot
	// ConfigsTotal is the full length of Configs when ConfigsState == OptionalContentPresent.
	ConfigsTotal int
	// ConfigsTruncated is true when ConfigsTotal exceeded the traversal bound.
	ConfigsTruncated bool
	// HasAlternateConfig is true when Configs contains at least one resolved
	// configuration dictionary.
	HasAlternateConfig bool

	ref        *pdf.Ref
	configsRef *pdf.Ref
}

// OptionalContentSlot is either the OCProperties D entry or one element of
// OCProperties Configs. It implements rule.Target for unresolvable slots.
type OptionalContentSlot struct {
	Default   bool
	Index     int
	State     OptionalContentState
	Why       string
	ValueKind string

	// Config is non-nil when State == OptionalContentPresent.
	Config *OptionalContentConfig
	// Repeated is true when this slot refers to the same indirect configuration
	// dictionary as an earlier slot.
	Repeated bool

	ref *pdf.Ref
}

// OptionalContentName describes the Name entry of a configuration dictionary
// (ISO 32000-1, Table 101). Decoded text is not retained to bound memory.
type OptionalContentName struct {
	State     OptionalContentState
	NonEmpty  bool
	Why       string
	ValueKind string
}

// OptionalContentAS describes the AS entry of a configuration dictionary
// (ISO 32000-1, Table 101).
type OptionalContentAS struct {
	State     OptionalContentState
	ValueKind string
	Why       string
}

// OptionalContentConfig is one distinct optional content configuration
// dictionary (ISO 32000-1, Table 101). It implements rule.Target.
type OptionalContentConfig struct {
	Default bool
	Index   int

	Name OptionalContentName
	AS   OptionalContentAS

	// AlsoInConfigs lists 0-based Configs indices where this same indirect
	// dictionary appeared again after its first occurrence.
	AlsoInConfigs []int

	ref       *pdf.Ref
	idContent string
	idN       int
	idMayMove bool
}

// OptionalContent reads the document catalog's OCProperties configuration
// dictionaries without walking the structure tree. The only error is a context
// cancellation or deadline.
func (d *Document) OptionalContent(ctx context.Context) (*OptionalContent, error) {
	return readOptionalContent(ctx, d, maxOptionalContentConfigs, maxOptionalContentNameBytes)
}

func readOptionalContent(ctx context.Context, d *Document, maxConfigs, maxNameBytes int) (*OptionalContent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil || d.PDF.CatalogRef == nil {
		return &OptionalContent{CatalogUnknown: true, State: OptionalContentUnknown, Why: WhyMissing}, nil
	}
	src := &source{ctx: ctx, doc: d.PDF}
	catalog, reason := src.resolve(reference(*d.PDF.CatalogRef))
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if reason != "" || catalog.Kind != "dictionary" {
		out := &OptionalContent{CatalogUnknown: true, State: OptionalContentUnknown, Why: reason, ref: cloneRef(catalog.ref)}
		if reason == "" {
			if catalog.Kind == "" {
				out.Why = WhyMissing
			} else {
				out.Why, out.ValueKind = WhyWrongType, catalog.Kind
			}
		}
		return out, nil
	}

	ocEntry := lookupOptionalContent(src, src.newDict(catalog), "OCProperties", "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if ocEntry.state != OptionalContentPresent {
		return &OptionalContent{State: ocEntry.state, Why: ocEntry.why, ValueKind: ocEntry.valueKind, ref: ocEntry.ref}, nil
	}

	out := &OptionalContent{State: OptionalContentPresent, ref: ocEntry.ref}
	ocDict := src.newDict(ocEntry.val)
	seen := map[pdf.Ref]*OptionalContentConfig{}
	var unique []*OptionalContentConfig
	nameBudget := maxNameBytes

	// Read D (default configuration dictionary).
	dEntry := lookupOptionalContent(src, ocDict, "D", "dictionary")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	out.Default = OptionalContentSlot{Default: true, State: dEntry.state, Why: dEntry.why, ValueKind: dEntry.valueKind, ref: dEntry.ref}
	if dEntry.state == OptionalContentPresent {
		cfg, err := readOptionalContentConfig(src, dEntry.val, true, 0, &nameBudget)
		if err != nil {
			return nil, err
		}
		if cfg.ref != nil {
			seen[*cfg.ref] = cfg
		}
		out.Default.Config = cfg
		unique = append(unique, cfg)
	}

	// Read Configs (optional array of alternate configuration dictionaries).
	configsEntry := lookupOptionalContent(src, ocDict, "Configs", "array")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	hiddenAlternate := false
	out.ConfigsState, out.ConfigsWhy, out.ConfigsValueKind, out.configsRef = configsEntry.state, configsEntry.why, configsEntry.valueKind, configsEntry.ref
	if configsEntry.state == OptionalContentPresent {
		items := configsEntry.val.Array
		out.ConfigsTotal = len(items)
		limit := len(items)
		if maxConfigs >= 0 && limit > maxConfigs {
			limit = maxConfigs
			out.ConfigsTruncated = true
			hiddenAlternate = true
		}
		if limit > 0 {
			out.Configs = make([]OptionalContentSlot, 0, limit)
		}
		for i := 0; i < limit; i++ {
			if err := src.stopped(); err != nil {
				return nil, err
			}
			item, why := src.resolve(items[i])
			if err := src.stopped(); err != nil {
				return nil, err
			}
			slot := OptionalContentSlot{Index: i, ref: cloneRef(item.ref)}
			switch {
			case why != "":
				slot.State, slot.Why = OptionalContentUnknown, why
				hiddenAlternate = true
			case item.Kind == "":
				slot.State = OptionalContentNull
			case item.Kind != "dictionary":
				slot.State, slot.Why, slot.ValueKind = OptionalContentUnknown, WhyWrongType, item.Kind
			default:
				slot.State = OptionalContentPresent
				out.HasAlternateConfig = true
				if item.ref != nil {
					if prev, ok := seen[*item.ref]; ok {
						prev.AlsoInConfigs = append(prev.AlsoInConfigs, i)
						slot.Config, slot.Repeated = prev, true
						out.Configs = append(out.Configs, slot)
						continue
					}
				}
				cfg, err := readOptionalContentConfig(src, item, false, i, &nameBudget)
				if err != nil {
					return nil, err
				}
				if cfg.ref != nil {
					seen[*cfg.ref] = cfg
				}
				slot.Config = cfg
				unique = append(unique, cfg)
			}
			out.Configs = append(out.Configs, slot)
		}
	}

	if err := assignOptionalContentIdentities(ctx, unique, hiddenAlternate); err != nil {
		return nil, err
	}
	return out, nil
}

type optionalContentEntry struct {
	state     OptionalContentState
	val       value
	why       string
	valueKind string
	ref       *pdf.Ref
}

// lookupOptionalContent resolves key in d and optionally enforces wantKind.
func lookupOptionalContent(src *source, d dict, key, wantKind string) optionalContentEntry {
	if d.duplicates[key] {
		return optionalContentEntry{state: OptionalContentUnknown, why: WhyDuplicateKey}
	}
	raw, exists := d.entries[key]
	if !exists || raw.Kind == "" {
		return optionalContentEntry{state: OptionalContentAbsent}
	}
	v, why := src.resolve(raw)
	ref := cloneRef(v.ref)
	if why != "" {
		return optionalContentEntry{state: OptionalContentUnknown, why: why, ref: ref}
	}
	if v.Kind == "" {
		return optionalContentEntry{state: OptionalContentNull, ref: ref}
	}
	if wantKind != "" {
		if v.Kind != wantKind {
			return optionalContentEntry{state: OptionalContentUnknown, why: WhyWrongType, valueKind: v.Kind, ref: ref}
		}
		return optionalContentEntry{state: OptionalContentPresent, val: v, ref: ref}
	}
	return optionalContentEntry{state: OptionalContentPresent, val: v, valueKind: v.Kind, ref: ref}
}

func readOptionalContentConfig(src *source, v value, isDefault bool, index int, nameBudget *int) (*OptionalContentConfig, error) {
	cfg := &OptionalContentConfig{
		Default: isDefault,
		Index:   index,
		ref:     cloneRef(v.ref),
	}
	if isDefault {
		cfg.idContent = "default"
	} else {
		cfg.idContent = "config"
	}
	d := src.newDict(v)

	nameEntry := lookupOptionalContent(src, d, "Name", "string")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	cfg.Name = OptionalContentName{State: nameEntry.state, Why: nameEntry.why, ValueKind: nameEntry.valueKind}
	if nameEntry.state == OptionalContentPresent {
		raw := nameEntry.val.Bytes
		if *nameBudget >= 0 && len(raw) > *nameBudget {
			cfg.Name = OptionalContentName{State: OptionalContentUnknown, Why: WhyOptionalContentNameLimit}
		} else {
			if *nameBudget >= 0 {
				*nameBudget -= len(raw)
			}
			text, ok := decodeOptionalContentName(raw)
			if !ok {
				cfg.Name = OptionalContentName{State: OptionalContentUnknown, Why: WhyBadText}
			} else if text != "" {
				cfg.Name.NonEmpty = true
				if !isDefault {
					sum := sha256.Sum256([]byte(text))
					cfg.idContent = "config:" + hex.EncodeToString(sum[:16])
				}
			}
		}
	}

	asEntry := lookupOptionalContent(src, d, "AS", "")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	cfg.AS = OptionalContentAS{State: asEntry.state, Why: asEntry.why, ValueKind: asEntry.valueKind}
	return cfg, nil
}

// decodeOptionalContentName decodes an optional content configuration Name per
// ISO 14289-1:2014 6.2 and ISO 32000-1:2008 7.9.2.2 (UTF-16BE with FE FF BOM,
// or PDFDocEncoding per Table D.2). Unlike PDF 2.0, EF BB BF is not a UTF-8
// BOM here and represents three valid PDFDocEncoding characters.
func decodeOptionalContentName(raw []byte) (string, bool) {
	if bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		var b strings.Builder
		b.Grow(len(raw))
		for _, ch := range raw {
			r, ok := pdf.PDFDocRune(ch)
			if !ok {
				return "", false
			}
			b.WriteRune(r)
		}
		return b.String(), true
	}
	decoded, err := pdf.DecodeTextString(raw)
	if err != nil {
		return "", false
	}
	return decoded.Text, true
}

func assignOptionalContentIdentities(ctx context.Context, configs []*OptionalContentConfig, hiddenAlternate bool) error {
	counts := map[string]int{}
	anyNameUnknown := hiddenAlternate
	for _, cfg := range configs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if cfg.Default {
			continue
		}
		counts[cfg.idContent]++
		if cfg.Name.State == OptionalContentUnknown && cfg.Name.Why != WhyWrongType {
			anyNameUnknown = true
		}
	}
	seen := map[string]int{}
	for _, cfg := range configs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if cfg.Default {
			cfg.idN = 1
			cfg.idMayMove = false
			continue
		}
		seen[cfg.idContent]++
		cfg.idN = seen[cfg.idContent]
		cfg.idMayMove = cfg.idContent == "config" || counts[cfg.idContent] > 1 || anyNameUnknown
	}
	return nil
}

// Locate identifies one optional content configuration dictionary at the
// document level without depending on object numbers for its finding ID.
func (c *OptionalContentConfig) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	n := max(c.idN, 1)
	content := c.idContent
	if content == "" {
		if c.Default {
			content = "default"
		} else {
			content = "config"
		}
	}
	return rule.Location{
			On:     rule.OnDocument,
			Object: optionalContentObjectName(c.ref),
		}, rule.Identity{
			Type:    "optional-content-configuration",
			Content: content,
			N:       n,
			MayMove: c.idMayMove,
		}, nil
}

// Locate identifies a D or Configs array slot that could not be resolved to an
// optional content configuration dictionary.
func (s OptionalContentSlot) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	loc := rule.Location{On: rule.OnDocument, Object: optionalContentObjectName(s.ref)}
	if s.Default {
		return loc, rule.Identity{Type: "optional-content-default-slot", Content: "default", N: 1}, nil
	}
	return loc, rule.Identity{Type: "optional-content-config-slot", Content: "configs", N: s.Index + 1, MayMove: true}, nil
}

// PropertiesTarget returns a document-level target for Catalog or OCProperties
// container findings.
func (oc *OptionalContent) PropertiesTarget() rule.Target {
	if oc.CatalogUnknown {
		return optionalContentContainerTarget{ref: oc.ref, identity: rule.Identity{Type: string(rule.OnDocument), N: 1}}
	}
	return optionalContentContainerTarget{ref: oc.ref, identity: rule.Identity{Type: "optional-content-properties", Content: "ocproperties", N: 1}}
}

// ConfigsTarget returns a document-level target for OCProperties Configs
// array-level findings.
func (oc *OptionalContent) ConfigsTarget() rule.Target {
	ref := oc.configsRef
	if ref == nil {
		ref = oc.ref
	}
	return optionalContentContainerTarget{ref: ref, identity: rule.Identity{Type: "optional-content-configs", Content: "configs", N: 1}}
}

type optionalContentContainerTarget struct {
	ref      *pdf.Ref
	identity rule.Identity
}

func (t optionalContentContainerTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	return rule.Location{On: rule.OnDocument, Object: optionalContentObjectName(t.ref)}, t.identity, nil
}

func optionalContentObjectName(ref *pdf.Ref) string {
	if ref != nil && ref.Object > 0 && ref.Generation >= 0 && ref.Generation <= maxGeneration {
		return objectName(*ref)
	}
	return ""
}

func cloneRef(ref *pdf.Ref) *pdf.Ref {
	if ref == nil {
		return nil
	}
	copyRef := *ref
	return &copyRef
}
