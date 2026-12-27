package facts

import (
	"context"
	"errors"
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

// source reads objects of one document and remembers whether that was stopped.
type source struct {
	ctx         context.Context
	doc         *pdf.Document
	generations map[int]int // by object number, for generation
	stop        error
	// duplicates has the keys that occur more than once, by the first key of the
	// dictionary. The document keeps its values, so the address identifies them.
	duplicates map[*string]map[string]bool
	// repeatsChainKey is nil until oneChain needs it.
	repeatsChainKey *bool
}

// note keeps the error of a stopped read. Other errors are about the file, and
// whoever gets one treats the object as unreadable.
func (s *source) note(err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		s.stop = err
	}
}

// stopped returns an error when something was not read for lack of time. What
// was read around it must then be thrown away.
func (s *source) stopped() error {
	if s.stop != nil {
		return s.stop
	}
	return s.ctx.Err()
}

// value is an object with all references to it followed. Its kind is empty for
// null and for an entry that is not there: they mean the same (ISO 32000-1,
// 7.3.7).
type value struct {
	pdf.SyntaxValue
	// ref is the object itself, the last one when a reference leads to another
	// reference. It is nil for a direct value.
	ref *pdf.Ref
}

func reference(ref pdf.Ref) pdf.SyntaxValue {
	return pdf.SyntaxValue{Kind: "reference", Ref: &ref}
}

// resolve reads a value that has one of the kinds, or any kind when none is
// given. A reason means that the value is not known. Then only its ref is set,
// and the caller has to say so: it must never look like a value that is not
// there.
func (s *source) resolve(raw pdf.SyntaxValue, kinds ...string) (v value, reason string) {
	return s.follow(raw, nil, kinds...)
}

// follow is resolve for a caller that counts its work: it calls step before each reference
// that it follows, and gives up with that reason when there is one.
func (s *source) follow(raw pdf.SyntaxValue, step func() string, kinds ...string) (v value, reason string) {
	v.SyntaxValue = raw
	for hops := 0; v.Kind == "reference" && v.Ref != nil; hops++ {
		if hops == 32 {
			return value{}, WhyUnreadable
		}
		v.ref = v.Ref
		if step != nil {
			if reason := step(); reason != "" {
				return value{ref: v.ref}, reason
			}
		}
		object, err := s.doc.SyntaxObject(s.ctx, *v.ref)
		switch {
		case err != nil:
			s.note(err)
			return value{ref: v.ref}, WhyUnreadable
		case object.Kind != "unverified" || s.generation(v.ref.Object) == v.ref.Generation:
			v.SyntaxValue = object
		case s.provesUndefined(*v.ref):
			return value{ref: v.ref}, ""
		default:
			return value{ref: v.ref}, WhyMissing
		}
	}
	switch v.Kind {
	case "unverified", "invalid":
		return value{ref: v.ref}, WhyUnreadable
	case "", "null":
		return value{ref: v.ref}, ""
	}
	if len(kinds) > 0 && !slices.Contains(kinds, v.Kind) {
		return value{ref: v.ref}, WhyWrongType
	}
	return v, ""
}

const (
	// noGeneration stands for a free object, or one of an unknown generation.
	noGeneration = -1
	// noEntry means that the cross-reference data does not have the number.
	noEntry = -2
)

// generation returns that of the object with this number.
func (s *source) generation(object int) int {
	if s.generations == nil {
		s.generations = make(map[int]int, len(s.doc.Objects))
		for _, o := range s.doc.Objects {
			if !o.Free && o.Generation != nil {
				s.generations[o.Object] = *o.Generation
			} else if _, known := s.generations[o.Object]; !known {
				s.generations[o.Object] = noGeneration
			}
		}
	}
	if generation, known := s.generations[object]; known {
		return generation
	}
	return noEntry
}

// provesUndefined reports whether the file certainly does not define the object.
// A reference to it then means null (ISO 32000-1, 7.3.10). In a damaged file the
// object may only be lost, so the cross-reference data must agree with the file,
// need no repair and answer for this object number: with an entry for it, or with
// a size that excludes it.
func (s *source) provesUndefined(ref pdf.Ref) bool {
	// This reads the file a second time, but only once and only for such a file.
	// When it needs too much time, it proves nothing.
	if err := s.doc.VerifyNoRepair(s.ctx); err != nil {
		s.note(err)
		return false
	}
	facts := &s.doc.Facts
	if !facts.RevisionChainPhysicallyVerified || !facts.Recovery.NoRepairReadVerified || !s.oneChain() {
		return false
	}
	// The newest revision comes first, and its size covers the whole file.
	size := facts.Revisions[0].Sections[0].Trailer.Size
	if size.State == pdf.StatePresent && size.Value != nil && ref.Object >= *size.Value {
		return true
	}
	return s.generation(ref.Object) != noEntry
}

// oneChain reports whether no trailer repeats a key that locates or lays out entries,
// such as Size or Prev. The facts have one value of such a key, and with another one a
// reader can find an object that this one does not.
func (s *source) oneChain() bool {
	if s.repeatsChainKey == nil {
		trailers, err := s.doc.SyntaxTrailers(s.ctx)
		if err != nil {
			s.note(err)
			return false
		}
		repeats := slices.ContainsFunc(trailers, pdf.RepeatsXRefChainKey)
		s.repeatsChainKey = &repeats
	}
	return !*s.repeatsChainKey
}

// dict is a dictionary that knows which of its keys occur more than once.
type dict struct {
	entries    map[string]pdf.SyntaxValue
	duplicates map[string]bool
}

// newDict finds the duplicates once for each dictionary, because any number of
// places may refer to the same one.
func (s *source) newDict(v value) dict {
	if !v.Duplicate || len(v.Keys) == 0 { // Duplicate is also set for a nested value
		return dict{entries: v.Dict}
	}
	duplicates, known := s.duplicates[&v.Keys[0]]
	if !known {
		duplicates = map[string]bool{}
		seen := make(map[string]bool, len(v.Keys))
		for _, key := range v.Keys {
			if seen[key] {
				duplicates[key] = true
			}
			seen[key] = true
		}
		if s.duplicates == nil {
			s.duplicates = map[*string]map[string]bool{}
		}
		s.duplicates[&v.Keys[0]] = duplicates
	}
	return dict{v.Dict, duplicates}
}

// get resolves one entry as resolve does.
func (s *source) get(d dict, key string, kinds ...string) (value, string) {
	if d.duplicates[key] {
		return value{}, WhyDuplicateKey
	}
	return s.resolve(d.entries[key], kinds...)
}

// objectKind returns OtherObject with a reason when the kind is not known.
func (s *source) objectKind(object value) (ContentKind, string) {
	switch object.Kind {
	case "stream":
		return XObject, ""
	case "dictionary":
		// Subtype is required in an annotation, Type is not (ISO 32000-1, Table 164).
		d := s.newDict(object)
		kind, reason := s.get(d, "Type", "name")
		if reason == "" && kind.Kind == "" {
			if kind, reason = s.get(d, "Subtype", "name"); kind.Kind != "" {
				return Annotation, ""
			}
		}
		if kind.Name == "Annot" {
			return Annotation, ""
		}
		return OtherObject, reason
	}
	return OtherObject, ""
}
