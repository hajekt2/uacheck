package pdf

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

type TrailerFacts struct {
	Size    SourceValue[int]     `json:"size"`
	Root    SourceValue[Ref]     `json:"root"`
	Info    SourceValue[Ref]     `json:"info"`
	Encrypt SourceValue[Ref]     `json:"encrypt"`
	Prev    SourceValue[int]     `json:"prev"`
	XRefStm SourceValue[int]     `json:"xref_stm"`
	IDState SourceState          `json:"id_state"`
	ID      []SecurityStringFact `json:"id"`
}
type XRefSectionFacts struct {
	Offset  int64        `json:"offset"`
	Kind    string       `json:"kind"`
	Trailer TrailerFacts `json:"trailer"`
}

// Revisions are newest first. A hybrid supplement belongs to its table's
// revision. Supported Annex F first-page/main sections share one revision.
type RevisionFacts struct {
	Sections           []XRefSectionFacts `json:"sections"`
	PhysicallyVerified bool               `json:"physically_verified"`
}
type physicalEntry struct {
	kind  int
	field int64
	tail  int
}
type physicalXRef struct {
	offset  int64
	kind    string
	trailer types.Dict
	entries map[int]physicalEntry
	// repeatsKey is what RepeatsXRefChainKey says of the dictionary.
	repeatsKey bool
}

// xrefChainKeys are the keys of a trailer or cross-reference stream dictionary
// that locate, decode or lay out entries.
var xrefChainKeys = []string{"Prev", "XRefStm", "Index", "W", "Size", "Filter", "DecodeParms", "Length"}

// RepeatsXRefChainKey reports whether such a dictionary lists one of those keys
// twice, or any key twice inside /DecodeParms. Readers differ in which value of
// a repeated key they take, so two of them can then follow different
// cross-reference data.
func RepeatsXRefChainKey(v SyntaxValue) bool {
	if !v.Duplicate {
		return false
	}
	// Set also for a dictionary anywhere below this value.
	if v.Dict["DecodeParms"].Duplicate {
		return true
	}
	seen := map[string]bool{}
	for _, key := range v.Keys {
		if seen[key] && slices.Contains(xrefChainKeys, key) {
			return true
		}
		seen[key] = true
	}
	return false
}

// repeatsChainKey reads the keys as written. The parsed dictionary keeps one of
// each.
func repeatsChainKey(w *walker, dictionary objectRawNode) (bool, error) {
	own := *w
	own.nodes = 0
	v, err := syntaxValue(&own, dictionary, 0)
	if err != nil {
		return false, err
	}
	return RepeatsXRefChainKey(v), nil
}

func trailerFacts(d types.Dict) TrailerFacts {
	refValue := func(o types.Object) (Ref, bool) {
		r := objectRef(o)
		if r == nil {
			return Ref{}, false
		}
		return *r, true
	}
	f := TrailerFacts{Size: intValue(d, "Size"), Root: sourceValue(d, "Root", refValue), Info: sourceValue(d, "Info", refValue), Encrypt: sourceValue(d, "Encrypt", refValue), Prev: intValue(d, "Prev"), XRefStm: intValue(d, "XRefStm"), IDState: syntaxState(d, "ID"), ID: []SecurityStringFact{}}
	if f.IDState == StatePresent {
		a, ok := d["ID"].(types.Array)
		if !ok {
			f.IDState = StateUnsupported
		} else {
			if len(a) != 2 {
				f.IDState = StateUnsupported
				return f
			}
			for _, o := range a {
				v, _ := securityString(types.Dict{"v": o}, "v")
				f.ID = append(f.ID, v)
			}
		}
	}
	return f
}

func xrefLink(d types.Dict, key string) (int64, bool, error) {
	v, found := d[key]
	if !found {
		return 0, false, nil
	}
	i, ok := v.(types.Integer)
	if !ok || i <= 0 {
		return 0, false, fmt.Errorf("xref_link_invalid")
	}
	return int64(i), true, nil
}

func (w *walker) physicalSection(offset int64) (*physicalXRef, error) {
	if offset < 0 || offset >= int64(len(w.checkInput)) || rawPDFDelimiter(w.checkInput[offset]) {
		return nil, fmt.Errorf("xref_offset_not_exact")
	}
	l := objectRawLexer{w: w, data: w.checkInput[offset:], skipNestedCharges: true}
	word, err := l.word()
	if err != nil {
		return nil, err
	}
	s := &physicalXRef{offset: offset, kind: "classic", entries: map[int]physicalEntry{}}
	var node objectRawNode
	if word == "xref" {
		for {
			word, err = l.word()
			if err != nil {
				return nil, err
			}
			if word == "trailer" {
				break
			}
			first, e := strconv.Atoi(word)
			if e != nil || first < 0 {
				return nil, fmt.Errorf("xref_subsection_invalid")
			}
			word, err = l.word()
			count, e := strconv.Atoi(word)
			if err != nil || e != nil || count < 0 || first > w.limits.Nodes || count > w.limits.Nodes-first {
				return nil, fmt.Errorf("xref_entry_limit")
			}
			for i := range count {
				if err := w.budget(0); err != nil {
					return nil, err
				}
				off, err := l.word()
				if err != nil || len(off) != 10 || !allDigits(off) {
					return nil, fmt.Errorf("xref_offset_invalid")
				}
				gen, err := l.word()
				if err != nil || len(gen) != 5 || !allDigits(gen) {
					return nil, fmt.Errorf("xref_generation_invalid")
				}
				flag, err := l.word()
				if err != nil || flag != "n" && flag != "f" {
					return nil, fmt.Errorf("xref_entry_type_invalid")
				}
				field, _ := strconv.ParseInt(off, 10, 64)
				tail, _ := strconv.Atoi(gen)
				if tail > 65535 {
					return nil, fmt.Errorf("xref_generation_invalid")
				}
				if _, duplicate := s.entries[first+i]; duplicate {
					return nil, fmt.Errorf("xref_duplicate_entry")
				}
				kind := 1
				if flag == "f" {
					kind = 0
				}
				s.entries[first+i] = physicalEntry{kind, field, tail}
			}
		}
		node, err = l.value(0)
	} else {
		s.kind = "stream"
		n, err1 := strconv.Atoi(word)
		gword, e := l.word()
		g, err2 := strconv.Atoi(gword)
		if err1 != nil || n <= 0 || e != nil || err2 != nil || g < 0 || g > 65535 {
			return nil, fmt.Errorf("xref_stream_header_invalid")
		}
		keyword, e := l.word()
		if e != nil || keyword != "obj" {
			return nil, fmt.Errorf("xref_stream_header_invalid")
		}
		node, err = l.value(0)
	}
	if err != nil || node.kind != 'd' {
		return nil, fmt.Errorf("xref_dictionary_invalid")
	}
	o, err := strictSyntax(w, node)
	if err != nil {
		return nil, err
	}
	var ok bool
	s.trailer, ok = o.(types.Dict)
	if !ok {
		return nil, fmt.Errorf("xref_dictionary_invalid")
	}
	if s.repeatsKey, err = repeatsChainKey(w, node); err != nil {
		return nil, err
	}
	if size, ok := s.trailer["Size"].(types.Integer); !ok || size <= 0 || int(size) > w.limits.Nodes {
		return nil, fmt.Errorf("xref_size_invalid")
	}
	if s.kind == "stream" {
		if name, ok := s.trailer["Type"].(types.Name); !ok || name != "XRef" {
			return nil, fmt.Errorf("xref_stream_type_invalid")
		}
		payload, _, err := w.physicalStream(&l, s.trailer)
		if err != nil {
			return nil, err
		}
		decoded, err := w.decodePhysicalStream(s.trailer, payload)
		if err != nil {
			return nil, err
		}
		if err := w.parsePhysicalStreamEntries(s, decoded); err != nil {
			return nil, err
		}
	}
	for n := range s.entries {
		if n >= int(s.trailer["Size"].(types.Integer)) {
			return nil, fmt.Errorf("xref_entry_outside_size")
		}
	}
	return s, nil
}

func (w *walker) physicalChain() ([][]*physicalXRef, error) {
	offset, _, err := classicStartXRef(w.checkInput)
	if err != nil {
		return nil, fmt.Errorf("terminal_startxref_invalid")
	}
	chain := [][]*physicalXRef{}
	seen := map[int64]bool{}
	for {
		if len(chain) >= w.limits.Depth {
			return chain, fmt.Errorf("xref_revision_limit")
		}
		if seen[offset] {
			return chain, fmt.Errorf("xref_chain_cycle")
		}
		seen[offset] = true
		s, err := w.physicalSection(offset)
		if err != nil {
			return chain, err
		}
		revision := []*physicalXRef{s}
		chain = append(chain, revision)
		prev, hasPrev, err := xrefLink(s.trailer, "Prev")
		if err != nil {
			return chain, err
		}
		supp, hasSupp, err := xrefLink(s.trailer, "XRefStm")
		if err != nil {
			return chain, err
		}
		if hasSupp {
			if s.kind != "classic" {
				return chain, fmt.Errorf("xref_stream_has_supplement")
			}
			if seen[supp] {
				return chain, fmt.Errorf("xref_chain_cycle")
			}
			seen[supp] = true
			extra, err := w.physicalSection(supp)
			if err != nil {
				return chain, err
			}
			if extra.kind != "stream" {
				return chain, fmt.Errorf("xref_supplement_not_stream")
			}
			chain[len(chain)-1] = append(revision, extra)
			if _, found := extra.trailer["XRefStm"]; found {
				return chain, fmt.Errorf("xref_nested_supplement")
			}
			ep, eh, e := xrefLink(extra.trailer, "Prev")
			if e != nil {
				return chain, e
			}
			if eh && (!hasPrev || ep != prev) {
				return chain, fmt.Errorf("xref_supplement_prev_mismatch")
			}
		}
		if !hasPrev {
			break
		}
		offset = prev
	}
	return chain, nil
}

func (w *walker) observeReaderProofs(f *EffectiveFacts) {
	// Independent budgets keep new observations from changing existing title
	// admission or source-access work accounting.
	pw := *w
	pw.nodes = 0
	chain, chainErr := pw.physicalChain()
	f.Revisions = []RevisionFacts{}
	flat := []*physicalXRef{}
	for _, revision := range chain {
		r := RevisionFacts{Sections: []XRefSectionFacts{}}
		for _, s := range revision {
			r.Sections = append(r.Sections, XRefSectionFacts{s.offset, s.kind, trailerFacts(s.trailer)})
			flat = append(flat, s)
		}
		f.Revisions = append(f.Revisions, r)
	}
	var key []byte
	if w.cpu.Encrypt != nil {
		sw := *w
		sw.nodes = 0
		in, err := sw.readSecurity(flat)
		f.Encryption.Security = in.facts
		// A chain that does not read through cannot say which entry is the
		// newest, and one with a repeated key can be read in two ways. Nothing
		// read through such a chain is a verified source.
		unsure := ""
		switch {
		case chainErr != nil:
			unsure = "security_xref_chain_unverified"
		case slices.ContainsFunc(flat, func(s *physicalXRef) bool { return s.repeatsKey }):
			unsure = "security_xref_key_repeated"
		}
		if unsure != "" {
			in.facts.SourceVerified = false
			err = errors.New(unsure)
		}
		if err != nil {
			in.facts.SourceReason = err.Error()
			in.facts.AuthenticationReason = "security_source_unverified"
			in.facts.StandardParameters.Reason = "security_source_unverified"
		} else {
			key, err = in.authenticate(w.ctx)
			if err != nil {
				in.facts.Authentication = "unsupported"
				in.facts.AuthenticationReason = "authentication_cancelled"
			}
			reason := in.parameterReason(key, true)
			in.facts.StandardParameters = ParameterCertificate{Validated: reason == "", Reason: reason}
		}
	}
	if chainErr == nil {
		if !f.Linearized {
			for i := 1; i < len(chain); i++ {
				if chain[i][0].offset >= chain[i-1][0].offset {
					chainErr = fmt.Errorf("xref_prev_not_earlier")
					break
				}
			}
		}
	}
	if chainErr == nil {
		chainErr = pw.verifyPhysicalChain(chain, key, f.Encryption.Security)
	}
	if chainErr != nil {
		f.RevisionChainReason = chainErr.Error()
		return
	}
	// This says that the sections and entries are proved. The next step decides
	// the revision identity of a linearized file.
	f.XRefEntriesVerified = true
	if f.Linearized {
		if f.Linearization == nil || !f.Linearization.Consistent || len(f.Revisions) != 2 {
			f.RevisionChainReason = "linearized_revision_identity_unverified"
			return
		}
		f.Revisions[0].Sections = append(f.Revisions[0].Sections, f.Revisions[1].Sections...)
		f.Revisions = f.Revisions[:1]
	}
	f.RevisionChainPhysicallyVerified = true
	for i := range f.Revisions {
		f.Revisions[i].PhysicallyVerified = true
	}
}
