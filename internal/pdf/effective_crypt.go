package pdf

import (
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// ISO 32000-1, Tables 14 and 25: Identity is built in. Other names must
// select a valid method that the pinned Standard security handler implements.
// Check even plaintext metadata: EncryptMetadata=false bypasses the parser's
// stream decryption and therefore its method checks.
func (w *walker) effectiveCryptFilterSupported(filter types.PDFFilter, stream Ref, depth int) bool {
	if ok, err := w.effectiveReferencesMatch(filter.DecodeParms, depth); err != nil || !ok {
		return false
	}
	if !w.cryptParametersPreserved(stream, filter.DecodeParms) {
		return false
	}
	if !w.cryptOptionalName(filter.DecodeParms, "Type", "CryptFilterDecodeParms") {
		return false
	}
	name, _, err := w.cpu.DereferenceNameEntry(filter.DecodeParms, "Name")
	if err != nil {
		return false
	}
	if name == nil || name.Value() == "Identity" {
		return true
	}
	return w.effectiveNamedCryptFilterSupported(name.Value(), false, depth+1)
}

func (w *walker) effectiveNamedCryptFilterSupported(name string, embeddedFile bool, depth int) bool {
	if name == "Identity" {
		return true
	}
	cpu := w.cpu
	if cpu.Encrypt == nil || cpu.E == nil || (cpu.E.V != 4 && cpu.E.V != 5) {
		return false
	}
	if ok, err := w.effectiveReferencesMatch(*cpu.Encrypt, depth); err != nil || !ok {
		return false
	}
	encryption, err := cpu.EncryptDict()
	if err != nil {
		return false
	}
	filters, err := cpu.DereferenceDict(encryption["CF"])
	if err != nil || filters == nil {
		return false
	}
	definition, err := cpu.DereferenceDict(filters[name])
	if err != nil || definition == nil {
		return false
	}
	events := []string{"DocOpen"}
	if embeddedFile {
		events = append(events, "EFOpen")
	}
	if !w.cryptDefinitionFieldsPreserved(name, definition) ||
		!w.cryptOptionalName(definition, "Type", "CryptFilter") ||
		!w.cryptOptionalName(definition, "AuthEvent", events...) {
		return false
	}
	// Table 27 describes public-key handlers, which this platform refuses.
	// Their recipient and metadata controls cannot define a Standard filter.
	if _, found := definition.Find("Recipients"); found {
		return false
	}
	if _, found := definition.Find("EncryptMetadata"); found {
		return false
	}
	method, _, err := cpu.DereferenceNameEntry(definition, "CFM")
	if err != nil || method == nil {
		return false
	}
	keyBytes := cpu.E.L / 8
	switch method.Value() {
	case "V2":
		if cpu.E.V != 4 || keyBytes < 5 || keyBytes > 16 {
			return false
		}
	case "AESV2":
		if cpu.E.V != 4 || keyBytes != 16 {
			return false
		}
	case "AESV3":
		if cpu.E.V != 5 || keyBytes != 32 {
			return false
		}
	default:
		// None delegates decryption to the handler. The pinned Standard
		// handler explicitly refuses it; it must never become Identity.
		return false
	}
	if raw, found := definition.Find("Length"); found {
		length, err := cpu.DereferenceInteger(raw)
		return err == nil && length != nil && length.Value() == keyBytes
	}
	// Length is optional before PDF 2.0. Its effective value must still agree
	// with the authenticated document key and the selected method above.
	return !cpu.PDF20()
}

func (w *walker) cryptParametersPreserved(stream Ref, parameters types.Dict) bool {
	p := objectRawProof{w: w, cache: map[Ref]objectRawNode{}}
	node, known, err := p.object(stream)
	if err != nil || !known {
		return false
	}
	node, found, err := readerTopLevelEntry(w.ctx, w, node.data, "DecodeParms")
	if err != nil || !found {
		return err == nil
	}
	if node.ref != nil {
		node, known, err = p.object(*node.ref)
		if err != nil || !known {
			return false
		}
	}
	if node.kind == '[' {
		// Crypt is supported only as the first filter.
		lex := objectRawLexer{w: w, data: node.data, pos: 1}
		node, err = lex.value(0)
		if err != nil {
			return false
		}
		if node.ref != nil {
			node, known, err = p.object(*node.ref)
			if err != nil || !known {
				return false
			}
		}
	}
	if string(node.data) == "null" {
		return true
	}
	return node.kind == 'd' && w.cryptFieldsPreserved(node, parameters, []string{"Type", "Name"})
}

// The parser omits null and discarded values. A physically supplied field
// must not become an omitted default when deciding whether decoding is known.
func (w *walker) cryptDefinitionFieldsPreserved(name string, definition types.Dict) bool {
	p := objectRawProof{w: w, cache: map[Ref]objectRawNode{}}
	node, known, err := p.object(*objectRef(w.cpu.Encrypt))
	if err != nil || !known {
		return false
	}
	for _, key := range []string{"CF", name} {
		node, known, err = readerTopLevelEntry(w.ctx, w, node.data, key)
		if err != nil || !known {
			return false
		}
		if node.ref != nil {
			node, known, err = p.object(*node.ref)
			if err != nil || !known {
				return false
			}
		}
		if node.kind != 'd' {
			return false
		}
	}
	return w.cryptFieldsPreserved(node, definition, []string{"Type", "CFM", "AuthEvent", "Length", "Recipients", "EncryptMetadata"})
}

func (w *walker) cryptFieldsPreserved(node objectRawNode, dict types.Dict, keys []string) bool {
	for _, key := range keys {
		_, found, err := readerTopLevelEntry(w.ctx, w, node.data, key)
		if err != nil || (found && dict[key] == nil) {
			return false
		}
	}
	return true
}

func (w *walker) cryptOptionalName(dict types.Dict, key string, allowed ...string) bool {
	raw, found := dict.Find(key)
	if !found {
		return true
	}
	name, err := w.cpu.Dereference(raw)
	if err != nil {
		return false
	}
	for _, want := range allowed {
		if name == types.Name(want) {
			return true
		}
	}
	return false
}
