package pdf

import (
	"encoding/hex"
	"fmt"
	"sort"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

type SecurityStringFact struct {
	State  SourceState `json:"state"`
	Length *int        `json:"length,omitempty"`
}

type PermissionFact struct {
	SourceValue[int32]
	Bits *uint32 `json:"bits,omitempty"`
}

type CryptFilterFact struct {
	Name      string              `json:"name"`
	State     SourceState         `json:"state"`
	Method    SourceValue[string] `json:"method"`
	Length    SourceValue[int]    `json:"length"`
	Type      SourceValue[string] `json:"type"`
	AuthEvent SourceValue[string] `json:"auth_event"`
}

type ParameterCertificate struct {
	Validated bool   `json:"validated"`
	Reason    string `json:"reason,omitempty"`
}

// SecurityFacts never contains password, key, salt, hash or security-string
// bytes. Authentication is an owned empty-credential test, separate from the
// dependency's owner-first setup and from any accessibility decision.
type SecurityFacts struct {
	SourceVerified       bool                 `json:"source_verified"`
	SourceReason         string               `json:"source_reason,omitempty"`
	Filter               SourceValue[string]  `json:"filter"`
	SubFilter            SourceValue[string]  `json:"sub_filter"`
	V                    SourceValue[int]     `json:"v"`
	R                    SourceValue[int]     `json:"r"`
	P                    PermissionFact       `json:"p"`
	Length               SourceValue[int]     `json:"length"`
	CFState              SourceState          `json:"cf_state"`
	CryptFilters         []CryptFilterFact    `json:"crypt_filters"`
	StmF                 SourceValue[string]  `json:"stm_f"`
	StrF                 SourceValue[string]  `json:"str_f"`
	EFF                  SourceValue[string]  `json:"eff"`
	EncryptMetadata      SourceValue[bool]    `json:"encrypt_metadata"`
	O                    SecurityStringFact   `json:"o"`
	U                    SecurityStringFact   `json:"u"`
	OE                   SecurityStringFact   `json:"oe"`
	UE                   SecurityStringFact   `json:"ue"`
	Perms                SecurityStringFact   `json:"perms"`
	Authentication       string               `json:"authentication"`
	AuthenticationReason string               `json:"authentication_reason,omitempty"`
	StandardParameters   ParameterCertificate `json:"standard_parameters"`
}

// This transient input is deliberately separate from every exported fact.
type securityInput struct {
	facts                   *SecurityFacts
	o, u, oe, ue, perms, id []byte
	direct                  bool
}

func strictSyntax(w *walker, node objectRawNode) (types.Object, error) {
	remaining := string(node.data)
	parsed, err := model.ParseObjectWithPolicy(w.ctx, &remaining, 0, model.ValidationStrict, w.limits.Depth)
	if err != nil || parsed.StrictFailure != nil || len(trimPDFSpace([]byte(remaining))) != 0 {
		return nil, fmt.Errorf("physical_syntax_invalid")
	}
	return parsed.Object, nil
}

// selectedEntry is the entry the tables give an object. sections are newest
// first. The stream that supplements a hybrid table follows it. In that revision
// an entry in use in the table comes first, then one of the stream, which has
// the objects that the table lists as free or not at all (ISO 32000-1, 7.5.8.4).
func selectedEntry(sections []*physicalXRef, number int) (physicalEntry, bool) {
	for i, s := range sections {
		e, listed := s.entries[number]
		if listed && e.kind != 0 {
			return e, true
		}
		if offset, found, err := xrefLink(s.trailer, "XRefStm"); found && err == nil && i+1 < len(sections) && sections[i+1].offset == offset {
			if hidden, found := sections[i+1].entries[number]; found {
				return hidden, true
			}
		}
		if listed {
			return e, true
		}
	}
	return physicalEntry{}, false
}

// readerUsed reports whether the reader takes the object from where the tables
// put it. In a damaged file it can take a copy that no table lists.
func (w *walker) readerUsed(sections []*physicalXRef, ref Ref) bool {
	e, listed := selectedEntry(sections, ref.Object)
	entry, found := w.cpu.FindTableEntryLight(ref.Object)
	if !listed || !found || entry == nil || entry.Free || entry.Generation == nil || *entry.Generation != ref.Generation {
		return false
	}
	switch e.kind {
	case 1:
		return e.tail == ref.Generation && entry.ObjectStream == nil && entry.Offset != nil && *entry.Offset == e.field
	case 2:
		if ref.Generation != 0 || entry.ObjectStream == nil || int64(*entry.ObjectStream) != e.field || entry.ObjectStreamInd == nil || *entry.ObjectStreamInd != e.tail {
			return false
		}
		// The object stream has to be where the tables put it too.
		stream, listed := selectedEntry(sections, *entry.ObjectStream)
		return listed && stream.kind == 1 && w.readerUsed(sections, Ref{Object: *entry.ObjectStream, Generation: stream.tail})
	}
	return false
}

// Resolve from owned physical bytes, never from a normalized dictionary cache.
// The existing source reader checks selected generations and stream membership.
func (w *walker) securityResolve(sections []*physicalXRef, o types.Object, depth int) (types.Object, error) {
	if err := w.budget(depth); err != nil {
		return nil, err
	}
	ref := objectRef(o)
	if ref == nil {
		return o, nil
	}
	if !w.readerUsed(sections, *ref) {
		return nil, fmt.Errorf("security_xref_entry_mismatch")
	}
	if ok, err := w.effectiveReferenceMatches(o, depth); err != nil || !ok {
		return nil, fmt.Errorf("security_reference_mismatch")
	}
	p := objectRawProof{w: w, cache: map[Ref]objectRawNode{}}
	node, known, err := p.object(*ref)
	if err != nil || !known {
		return nil, fmt.Errorf("security_reference_mismatch")
	}
	value, err := strictSyntax(w, node)
	if err != nil {
		return nil, err
	}
	return w.securityResolve(sections, value, depth+1)
}

func nameValue(d types.Dict, key string) SourceValue[string] {
	return sourceValue(d, key, func(o types.Object) (string, bool) { n, ok := o.(types.Name); return string(n), ok })
}
func intValue(d types.Dict, key string) SourceValue[int] {
	return sourceValue(d, key, func(o types.Object) (int, bool) { n, ok := o.(types.Integer); return int(n), ok })
}
func stringBytes(o types.Object) ([]byte, bool) {
	switch v := o.(type) {
	case types.StringLiteral:
		b, err := types.Unescape(v.Value())
		return b, err == nil
	case types.HexLiteral:
		b, err := hex.DecodeString(v.Value())
		return b, err == nil
	}
	return nil, false
}
func securityString(d types.Dict, key string) (SecurityStringFact, []byte) {
	f := SecurityStringFact{State: syntaxState(d, key)}
	if f.State != StatePresent {
		return f, nil
	}
	b, ok := stringBytes(d[key])
	if !ok {
		f.State = StateUnsupported
		return f, nil
	}
	n := len(b)
	f.Length = &n
	return f, b
}

func (w *walker) readSecurity(sections []*physicalXRef) (*securityInput, error) {
	f := &SecurityFacts{CryptFilters: []CryptFilterFact{}, Authentication: "unsupported",
		Filter: SourceValue[string]{State: StateUnsupported}, SubFilter: SourceValue[string]{State: StateUnsupported},
		V: SourceValue[int]{State: StateUnsupported}, R: SourceValue[int]{State: StateUnsupported}, Length: SourceValue[int]{State: StateUnsupported},
		P: PermissionFact{SourceValue: SourceValue[int32]{State: StateUnsupported}}, CFState: StateUnsupported,
		StmF: SourceValue[string]{State: StateUnsupported}, StrF: SourceValue[string]{State: StateUnsupported}, EFF: SourceValue[string]{State: StateUnsupported},
		EncryptMetadata: SourceValue[bool]{State: StateUnsupported}, O: SecurityStringFact{State: StateUnsupported}, U: SecurityStringFact{State: StateUnsupported},
		OE: SecurityStringFact{State: StateUnsupported}, UE: SecurityStringFact{State: StateUnsupported}, Perms: SecurityStringFact{State: StateUnsupported}}
	in := &securityInput{facts: f, direct: true}
	ref := w.doc.EncryptRef
	if ref == nil {
		return in, fmt.Errorf("encryption_reference_missing")
	}
	// Establish the effective Encrypt/ID from the ordered physical trailers.
	var encrypt types.Object
	encryptFound, idFound := false, false
	for _, s := range sections {
		if !encryptFound {
			encrypt, encryptFound = s.trailer["Encrypt"]
		}
		if !idFound {
			var id types.Object
			id, idFound = s.trailer["ID"]
			if a, ok := id.(types.Array); ok && len(a) == 2 {
				in.id, _ = stringBytes(a[0])
			}
		}
	}
	if selected := objectRef(encrypt); selected == nil || *selected != *ref {
		return in, fmt.Errorf("security_trailer_reference_unverified")
	}
	o, err := w.securityResolve(sections, encrypt, 0)
	if err != nil {
		return in, err
	}
	d, ok := o.(types.Dict)
	if !ok {
		return in, fmt.Errorf("security_dictionary_invalid")
	}
	resolved := types.NewDict()
	keys := []string{"Filter", "SubFilter", "V", "R", "P", "Length", "CF", "StmF", "StrF", "EFF", "EncryptMetadata", "O", "U", "OE", "UE", "Perms"}
	for _, key := range keys {
		v, found := d[key]
		if !found {
			continue
		}
		if objectRef(v) != nil && (key == "O" || key == "U" || key == "OE" || key == "UE" || key == "Perms") {
			in.direct = false
		}
		resolved[key], err = w.securityResolve(sections, v, 0)
		if err != nil {
			return in, err
		}
	}
	f.Filter = nameValue(resolved, "Filter")
	f.SubFilter = nameValue(resolved, "SubFilter")
	f.V = intValue(resolved, "V")
	f.R = intValue(resolved, "R")
	f.Length = intValue(resolved, "Length")
	f.P.SourceValue = sourceValue(resolved, "P", func(o types.Object) (int32, bool) {
		i, ok := o.(types.Integer)
		return int32(i), ok && int64(i) >= -2147483648 && int64(i) <= 2147483647
	})
	if f.P.Value != nil {
		bits := uint32(*f.P.Value)
		f.P.Bits = &bits
	}
	f.StmF = nameValue(resolved, "StmF")
	f.StrF = nameValue(resolved, "StrF")
	f.EFF = nameValue(resolved, "EFF")
	f.EncryptMetadata = sourceValue(resolved, "EncryptMetadata", func(o types.Object) (bool, bool) { b, ok := o.(types.Boolean); return bool(b), ok })
	f.O, in.o = securityString(resolved, "O")
	f.U, in.u = securityString(resolved, "U")
	f.OE, in.oe = securityString(resolved, "OE")
	f.UE, in.ue = securityString(resolved, "UE")
	f.Perms, in.perms = securityString(resolved, "Perms")
	f.CFState = syntaxState(resolved, "CF")
	if f.CFState == StatePresent {
		cf, ok := resolved["CF"].(types.Dict)
		if !ok {
			f.CFState = StateUnsupported
		} else {
			if len(cf) > w.limits.Nodes {
				return in, fmt.Errorf("security_filter_limit")
			}
			names := make([]string, 0, len(cf))
			for name := range cf {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				if err := w.budget(0); err != nil {
					return in, err
				}
				v, err := w.securityResolve(sections, cf[name], 0)
				if err != nil {
					return in, err
				}
				c := CryptFilterFact{Name: name, State: StateUnsupported, Method: SourceValue[string]{State: StateUnsupported}, Length: SourceValue[int]{State: StateUnsupported}, Type: SourceValue[string]{State: StateUnsupported}, AuthEvent: SourceValue[string]{State: StateUnsupported}}
				if def, ok := v.(types.Dict); ok {
					copy := types.NewDict()
					for _, key := range []string{"CFM", "Length", "Type", "AuthEvent"} {
						if v, found := def[key]; found {
							copy[key], err = w.securityResolve(sections, v, 0)
							if err != nil {
								return in, err
							}
						}
					}
					c.State = StatePresent
					c.Method = nameValue(copy, "CFM")
					c.Length = intValue(copy, "Length")
					c.Type = nameValue(copy, "Type")
					c.AuthEvent = nameValue(copy, "AuthEvent")
				}
				f.CryptFilters = append(f.CryptFilters, c)
			}
		}
	}
	f.SourceVerified = true
	return in, nil
}
