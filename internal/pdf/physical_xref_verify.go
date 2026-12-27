package pdf

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

func (w *walker) parsePhysicalStreamEntries(s *physicalXRef, data []byte) error {
	a, ok := s.trailer["W"].(types.Array)
	if !ok || len(a) != 3 {
		return fmt.Errorf("xref_widths_invalid")
	}
	width := [3]int{}
	rowSize := 0
	for i, o := range a {
		v, ok := o.(types.Integer)
		if !ok || v < 0 || v > 8 {
			return fmt.Errorf("xref_widths_invalid")
		}
		width[i] = int(v)
		rowSize += int(v)
	}
	if rowSize == 0 {
		return fmt.Errorf("xref_widths_invalid")
	}
	index, ok := s.trailer["Index"].(types.Array)
	if _, found := s.trailer["Index"]; !found {
		index = types.Array{types.Integer(0), s.trailer["Size"]}
		ok = true
	}
	if !ok || len(index) == 0 || len(index)%2 != 0 {
		return fmt.Errorf("xref_index_invalid")
	}
	pos := 0
	for i := 0; i < len(index); i += 2 {
		first, ok1 := index[i].(types.Integer)
		count, ok2 := index[i+1].(types.Integer)
		if !ok1 || !ok2 || first < 0 || count < 0 || int64(first)+int64(count) > int64(s.trailer["Size"].(types.Integer)) {
			return fmt.Errorf("xref_index_invalid")
		}
		if int(count) > (len(data)-pos)/rowSize {
			return fmt.Errorf("xref_stream_truncated")
		}
		for j := 0; j < int(count); j++ {
			if err := w.budget(0); err != nil {
				return err
			}
			fields := [3]uint64{}
			if width[0] == 0 {
				fields[0] = 1
			}
			for k, n := range width {
				for range n {
					fields[k] = fields[k]<<8 | uint64(data[pos])
					pos++
				}
			}
			if fields[0] > 2 || fields[1] > uint64(^uint64(0)>>1) || fields[2] > uint64(w.limits.Nodes) && fields[0] == 2 || fields[2] > 65535 && fields[0] != 2 {
				return fmt.Errorf("xref_stream_field_invalid")
			}
			number := int(first) + j
			if _, found := s.entries[number]; found {
				return fmt.Errorf("xref_duplicate_entry")
			}
			s.entries[number] = physicalEntry{int(fields[0]), int64(fields[1]), int(fields[2])}
		}
	}
	if pos != len(data) {
		return fmt.Errorf("xref_stream_extra_data")
	}
	return nil
}

func (w *walker) verifyPhysicalChain(chain [][]*physicalXRef, key []byte, security *SecurityFacts) error {
	sections := map[int64]objectRawNode{}
	for _, revision := range chain {
		for _, s := range revision {
			sections[s.offset] = objectRawNode{}
		}
	}
	layout, ok := w.linearizationLayout(sections)
	if !ok {
		return fmt.Errorf("xref_physical_layout_unverified")
	}
	// The layout scanner resolves indirect lengths through the selected table.
	// For historical layouts, that is sound only when each referenced length
	// has the same physical identity in every revision being certified.
	lengthRefs := map[Ref]bool{}
	if len(chain) > 1 {
		for _, o := range layout.objects {
			if !o.stream {
				continue
			}
			l := objectRawLexer{w: w, data: w.checkInput[o.offset:], skipNestedCharges: true}
			for range 3 {
				if _, err := l.word(); err != nil {
					return err
				}
			}
			node, err := l.value(0)
			if err != nil {
				return err
			}
			length, _, err := readerTopLevelEntry(w.ctx, w, node.data, "Length")
			if err != nil {
				return err
			}
			if length.ref != nil {
				lengthRefs[*length.ref] = true
			}
		}
	}
	// Older entries are inherited only within the physical revision being
	// checked. A newer object's replacement cannot certify an old membership.
	effective := map[int]physicalEntry{}
	cache := map[int64][]int{}
	for i := len(chain) - 1; i >= 0; i-- {
		for _, s := range chain[i] {
			for n, e := range s.entries {
				effective[n] = e
			}
		}
		for ref := range lengthRefs {
			if err := w.budget(0); err != nil {
				return err
			}
			e, found := effective[ref.Object]
			selected, known := w.cpu.FindTableEntryLight(ref.Object)
			if !found || e.kind != 1 || e.tail != ref.Generation || !known || selected == nil || selected.Offset == nil || selected.Generation == nil || *selected.Offset != e.field || *selected.Generation != e.tail || selected.ObjectStream != nil {
				return fmt.Errorf("historical_stream_length_unverified")
			}
		}
		for _, s := range chain[i] {
			for _, number := range physicalEntryNumbers(s.entries) {
				e := s.entries[number]
				if err := w.budget(0); err != nil {
					return err
				}
				switch e.kind {
				case 0:
					continue
				case 1:
					o, found := layout.objects[e.field]
					if !found || o.ref != (Ref{number, e.tail}) {
						return fmt.Errorf("xref_object_header_mismatch")
					}
				case 2:
					stream, found := effective[int(e.field)]
					if !found || stream.kind != 1 {
						return fmt.Errorf("xref_object_stream_missing")
					}
					o, found := layout.objects[stream.field]
					if !found || !o.stream || o.ref != (Ref{int(e.field), stream.tail}) {
						return fmt.Errorf("xref_object_stream_header_mismatch")
					}
					members, found := cache[stream.field]
					if !found {
						var err error
						members, err = w.physicalMembership(o, key, security)
						if err != nil {
							return err
						}
						cache[stream.field] = members
					}
					if e.tail < 0 || e.tail >= len(members) || members[e.tail] != number {
						return fmt.Errorf("xref_object_stream_membership_mismatch")
					}
				}
			}
		}
	}
	// Ensure that the dependency's selected table agrees with the physical
	// chain. This comparison never supplies repair history.
	for _, n := range physicalEntryNumbers(effective) {
		e := effective[n]
		entry, found := w.cpu.FindTableEntryLight(n)
		if !found || entry == nil {
			return fmt.Errorf("xref_selected_entry_missing")
		}
		switch e.kind {
		case 0:
			if !entry.Free {
				return fmt.Errorf("xref_selected_entry_mismatch")
			}
		case 1:
			if entry.Free || entry.Offset == nil || *entry.Offset != e.field || entry.Generation == nil || *entry.Generation != e.tail || entry.ObjectStream != nil {
				return fmt.Errorf("xref_selected_entry_mismatch")
			}
		case 2:
			if entry.Free || entry.Generation == nil || *entry.Generation != 0 || entry.ObjectStream == nil || int64(*entry.ObjectStream) != e.field || entry.ObjectStreamInd == nil || *entry.ObjectStreamInd != e.tail {
				return fmt.Errorf("xref_selected_entry_mismatch")
			}
		}
	}
	for n, entry := range w.cpu.Table {
		if err := w.budget(0); err != nil {
			return err
		}
		if entry != nil && !entry.Free {
			if _, found := effective[n]; !found {
				return fmt.Errorf("xref_selected_entry_unrecorded")
			}
		}
	}
	return nil
}

func physicalEntryNumbers(entries map[int]physicalEntry) []int {
	numbers := make([]int, 0, len(entries))
	for n := range entries {
		numbers = append(numbers, n)
	}
	sort.Ints(numbers)
	return numbers
}

// physicalMembership returns the object numbers of one verified object stream in
// the order of its prolog.
func (w *walker) physicalMembership(o linearizationObject, key []byte, security *SecurityFacts) ([]int, error) {
	l := objectRawLexer{w: w, data: w.checkInput[o.offset:], skipNestedCharges: true}
	for range 3 {
		if _, err := l.word(); err != nil {
			return nil, err
		}
	}
	node, err := l.value(0)
	if err != nil {
		return nil, err
	}
	value, err := strictSyntax(w, node)
	if err != nil {
		return nil, err
	}
	d, ok := value.(types.Dict)
	if !ok {
		return nil, fmt.Errorf("object_stream_dictionary_invalid")
	}
	if t, ok := d["Type"].(types.Name); !ok || t != "ObjStm" {
		return nil, fmt.Errorf("object_stream_type_invalid")
	}
	n, ok1 := d["N"].(types.Integer)
	first, ok2 := d["First"].(types.Integer)
	if !ok1 || !ok2 || n < 0 || int(n) > w.limits.Nodes || first < 0 {
		return nil, fmt.Errorf("object_stream_controls_invalid")
	}
	raw, _, err := w.physicalStream(&l, d)
	if err != nil {
		return nil, err
	}
	raw, err = decryptObjectStream(raw, key, o.ref, security)
	if err != nil {
		return nil, err
	}
	decoded, err := w.decodePhysicalStream(d, raw)
	if err != nil {
		return nil, err
	}
	if int64(first) > int64(len(decoded)) {
		return nil, fmt.Errorf("object_stream_first_invalid")
	}
	prolog := objectRawLexer{w: w, data: decoded[:first], skipNestedCharges: true}
	members := make([]int, int(n))
	offsets := make([]int, int(n))
	seen := map[int]bool{}
	for i := range members {
		if err := w.budget(0); err != nil {
			return nil, err
		}
		word, err := prolog.word()
		number, e := strconv.Atoi(word)
		if err != nil || e != nil || number <= 0 || seen[number] {
			return nil, fmt.Errorf("object_stream_prolog_invalid")
		}
		seen[number] = true
		members[i] = number
		word, err = prolog.word()
		offset, e := strconv.Atoi(word)
		if err != nil || e != nil || offset < 0 || offset >= len(decoded)-int(first) || i > 0 && offset <= offsets[i-1] {
			return nil, fmt.Errorf("object_stream_offset_invalid")
		}
		offsets[i] = offset
	}
	if err := prolog.space(); err != nil || prolog.pos != len(prolog.data) {
		return nil, fmt.Errorf("object_stream_prolog_extra_data")
	}
	for i, offset := range offsets {
		end := len(decoded) - int(first)
		if i+1 < len(offsets) {
			end = offsets[i+1]
		}
		lex := objectRawLexer{w: w, data: decoded[int(first)+offset : int(first)+end], skipNestedCharges: true}
		node, err := lex.value(0)
		if err != nil {
			return nil, err
		}
		if _, err := strictSyntax(w, node); err != nil {
			return nil, err
		}
		if err := lex.space(); err != nil || lex.pos != len(lex.data) {
			return nil, fmt.Errorf("object_stream_member_extent_invalid")
		}
	}
	return members, nil
}
