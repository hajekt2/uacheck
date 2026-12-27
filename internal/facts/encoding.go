package facts

import (
	"cmp"
	"math"

	"ua1.dev/uacheck/internal/pdf"
)

// Reasons why Symbolic is Unknown, next to WhyNoDescriptor and WhyUnreadable. The flags say
// it twice, and exactly one of them has to be set (ISO 32000-1, Table 123).
const (
	WhyNoFlags      = "font-flags-missing"
	WhyInvalidFlags = "font-flags-invalid"       // no unsigned 32-bit integer
	WhyBothFlags    = "font-flags-contradictory" // symbolic and non-symbolic
	WhyNeitherFlags = "font-flags-undeclared"
)

const symbolicFlag, nonSymbolicFlag = 1 << 2, 1 << 5

func (r *fontReader) symbolic(descriptor pdf.FontDescriptor) (State, string) {
	switch r.slotState(descriptor.Slot) {
	case Absent:
		return Unknown, WhyNoDescriptor
	case Unknown:
		return Unknown, WhyUnreadable
	}
	if descriptor.Flags.State == "wrong_type" { // also an integer that is too long to read
		return Unknown, WhyInvalidFlags
	}
	switch r.slotState(descriptor.Flags) {
	case Absent:
		return Unknown, WhyNoFlags
	case Unknown:
		return Unknown, WhyUnreadable
	}
	// The value has 32 bits and no sign (ISO 32000-1, 9.8.2). Another one has no such bits.
	flags := *descriptor.Flags.Value.Integer
	if flags < 0 || flags > math.MaxUint32 {
		return Unknown, WhyInvalidFlags
	}
	switch flags & (symbolicFlag | nonSymbolicFlag) {
	case symbolicFlag:
		return Present, ""
	case nonSymbolicFlag:
		return Absent, ""
	case 0:
		return Unknown, WhyNeitherFlags
	}
	return Unknown, WhyBothFlags
}

// Encoding is what the dictionary of a TrueType font says about its encoding (ISO 32000-1,
// 9.6.6). What is not known is Unknown.
type Encoding struct {
	// State says whether the font has the entry, whatever its value is.
	State State
	// Dictionary says that the value is a dictionary, and not the name of an encoding or
	// something that is not allowed there.
	Dictionary bool
	// Base says whether there is a value where the name of an encoding belongs: Encoding
	// itself or BaseEncoding in the dictionary. Name is empty when that is no name.
	Base State
	Name string
	Why  string // the reason why State or Base is Unknown
	// Differences says whether the dictionary has such an array.
	Differences State
	// Unlisted has the first names in it that the Adobe Glyph List does not have, each once,
	// and UnlistedCount is the number of all.
	Unlisted      []string
	UnlistedCount int
	// Unread says that a value in the array could be another such name.
	Unread bool
	// NamesWhy is the first reason for Unread, or why Differences is Unknown.
	NamesWhy string
}

// WhyNamesLimit is a reason in NamesWhy: Differences of all fonts together have more than
// uacheck reads.
const WhyNamesLimit = "glyph-name-limit"

// maxUnlisted is the most names that an Encoding keeps. Many fonts can share an array.
const maxUnlisted = 10

// maxNameSteps bounds the work on Differences for one document. It is no part of
// maxFontSteps, because it must not take anything from the pages. A value costs
// stepsPerName, for every font that has it, and one more for each reference that leads to
// it and for each bytesPerStep of a long name. An array with a name for each of 256 codes
// costs less than 2,000.
const (
	maxNameSteps = 64 << 20
	stepsPerName = 2
	bytesPerStep = 256
)

// nameSteps takes from what is left for Differences, and has a reason when that is too
// little.
func (r *fontReader) nameSteps(n int) string {
	if r.names < n {
		r.names = 0
		return WhyNamesLimit
	}
	r.names -= n
	return ""
}

func (r *fontReader) encoding(font value) Encoding {
	v, why := r.get(r.newDict(font), "Encoding")
	if why != "" {
		return Encoding{Why: why, NamesWhy: why}
	}
	e := Encoding{State: Present, Base: Present, Differences: Absent}
	switch v.Kind {
	case "":
		return Encoding{State: Absent, Base: Absent, Differences: Absent}
	case "name":
		e.Name = v.Name
	case "dictionary":
		e.Dictionary = true
		r.readEncoding(&e, r.newDict(v))
	}
	return e
}

func (r *fontReader) readEncoding(e *Encoding, d dict) {
	base, why := r.get(d, "BaseEncoding")
	switch {
	case why != "":
		e.Base, e.Why = Unknown, why
	case base.Kind == "":
		e.Base = Absent
	case base.Kind == "name":
		e.Name = base.Name
	}
	differences, why := r.get(d, "Differences")
	if why != "" {
		e.Differences, e.NamesWhy = Unknown, why
	}
	if differences.Kind != "array" { // of another type is as good as none
		return
	}
	e.Differences = Present
	unlisted := map[string]bool{}
	perReference := func() string { return r.nameSteps(1) }
	for _, raw := range differences.Array {
		var item value
		why := r.nameSteps(stepsPerName)
		if why == "" {
			item, why = r.follow(raw, perReference)
		}
		if why == "" {
			why = r.nameSteps(len(item.Name) / bytesPerStep)
		}
		if why != "" {
			e.Unread, e.NamesWhy = true, cmp.Or(e.NamesWhy, why)
		}
		if why == WhyNamesLimit {
			break
		}
		if item.Kind != "name" || unlisted[item.Name] || inGlyphList(item.Name) {
			continue
		}
		unlisted[item.Name] = true
		if len(e.Unlisted) < maxUnlisted {
			e.Unlisted = append(e.Unlisted, item.Name)
		}
	}
	e.UnlistedCount = len(unlisted)
}
