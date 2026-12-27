package pdf

import (
	"maps"
	"slices"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// pdfcpu's generic lookup uses only the object number. Reader-v2 callers must
// prove the selected physical identity before resolving even cached objects.
func (w *walker) effectiveReferenceMatches(o types.Object, depth int) (bool, error) {
	if err := w.budget(depth); err != nil {
		return false, err
	}
	ref := objectRef(o)
	if ref == nil {
		return true, nil
	}
	p := objectRawProof{w: w}
	entry, ok := w.cpu.FindTableEntryLight(ref.Object)
	if !ok || entry == nil {
		return false, nil
	}
	if entry.ObjectStream != nil {
		// Compressed objects have generation zero. Prove the enclosing stream's
		// header too; a matching prolog in the wrong stream is not identity.
		stream, ok := w.cpu.FindTableEntryLight(*entry.ObjectStream)
		if ref.Generation != 0 || !ok || stream == nil || stream.Generation == nil || stream.ObjectStream != nil {
			return false, nil
		}
		if ok, err := p.physicalIdentity(Ref{Object: *entry.ObjectStream, Generation: *stream.Generation}); err != nil || !ok {
			return ok, err
		}
		osd, ok := stream.Object.(types.ObjectStreamDict)
		if !ok {
			return false, nil
		}
		// These values determine the decoded membership and object bytes.
		for _, key := range []string{"Type", "N", "First", "Length", "Filter", "DecodeParms"} {
			if ok, err := w.effectiveReferencesMatch(osd.Dict[key], depth+1); err != nil || !ok {
				return ok, err
			}
		}
		if ok, err := w.effectiveSourceReferencesMatch(Ref{Object: *entry.ObjectStream, Generation: *stream.Generation},
			[]string{"Type", "N", "First", "Length", "Filter", "DecodeParms"}, depth+1); err != nil || !ok {
			return ok, err
		}
		for i, filter := range osd.FilterPipeline {
			if filter.Name == "Crypt" && (i != 0 || !w.effectiveCryptFilterSupported(filter,
				Ref{Object: *entry.ObjectStream, Generation: *stream.Generation}, depth+1)) {
				return false, nil
			}
		}
	}
	return p.physicalIdentity(*ref)
}

// Decryption and length recovery can replace a dictionary value in the parser
// cache. Verify references in its physical source as well as the cached value.
func (w *walker) effectiveSourceReferencesMatch(ref Ref, keys []string, depth int) (bool, error) {
	p := objectRawProof{w: w, cache: map[Ref]objectRawNode{}}
	node, known, err := p.object(ref)
	if err != nil || !known {
		return known, err
	}
	for _, key := range keys {
		value, found, err := readerTopLevelEntry(w.ctx, w, node.data, key)
		if err != nil {
			return false, err
		}
		if found {
			if ok, err := w.effectiveRawReferencesMatch(value, depth); err != nil || !ok {
				return ok, err
			}
		}
	}
	return true, nil
}

func (w *walker) effectiveRawReferencesMatch(node objectRawNode, depth int) (bool, error) {
	if err := w.budget(depth); err != nil {
		return false, err
	}
	if node.ref != nil {
		return w.effectiveReferencesMatch(*types.NewIndirectRef(node.ref.Object, node.ref.Generation), depth+1)
	}
	var start int
	var end byte
	switch node.kind {
	case 'd':
		start, end = 2, '>'
	case '[':
		start, end = 1, ']'
	default:
		return true, nil
	}
	lex := objectRawLexer{w: w, data: node.data, pos: start}
	for {
		if err := lex.space(); err != nil {
			return false, err
		}
		if lex.pos >= len(lex.data) {
			return false, rawSyntaxError("raw container truncated")
		}
		if lex.data[lex.pos] == end {
			return true, nil
		}
		value, err := lex.value(depth + 1)
		if err != nil {
			return false, err
		}
		if ok, err := w.effectiveRawReferencesMatch(value, depth+1); err != nil || !ok {
			return ok, err
		}
	}
}

// Filter pipelines are resolved during parsing. Check the original dictionary
// values too, so a pipeline built from a stale reference cannot publish bytes.
func (w *walker) effectiveReferencesMatch(o types.Object, depth int) (bool, error) {
	if err := w.budget(depth); err != nil {
		return false, err
	}
	if ref := objectRef(o); ref != nil {
		if ok, err := w.effectiveReferenceMatches(o, depth); err != nil || !ok {
			return ok, err
		}
		resolved, err := w.cpu.Dereference(*types.NewIndirectRef(ref.Object, ref.Generation))
		if err != nil {
			return false, err
		}
		return w.effectiveReferencesMatch(resolved, depth+1)
	}
	switch value := o.(type) {
	case types.Dict:
		// In a fixed order, because the first mismatch decides how much is counted.
		for _, key := range slices.Sorted(maps.Keys(value)) {
			if ok, err := w.effectiveReferencesMatch(value[key], depth+1); err != nil || !ok {
				return ok, err
			}
		}
	case types.Array:
		for _, item := range value {
			if ok, err := w.effectiveReferencesMatch(item, depth+1); err != nil || !ok {
				return ok, err
			}
		}
	}
	return true, nil
}
