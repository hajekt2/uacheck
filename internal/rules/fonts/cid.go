package fonts

import (
	"bytes"
	"cmp"
	"context"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// The rules in this file implement ISO 14289-1, 7.21.3.1 and 7.21.3.2. As in encoding.go,
// invisible text counts.
//
// 7.21.3.1 compares the CIDSystemInfo of the CIDFont in a composite font with that of its
// CMap, unless Encoding is the name Identity-H or Identity-V. For an embedded CMap that is the
// one in the dictionary of its stream. A predefined CMap has none in the file, but ISO 32000-1
// says what it is.
//
// Only a dictionary with the Subtype CIDFontType0 or CIDFontType2 is a CIDFont (ISO 32000-1,
// Table 117). The values of another one are not compared.
//
// Registry and Ordering have to be identical strings, so a missing one fails. The clause does
// not say what a missing Supplement means, so that is undecided.

// collection is what ISO 32000-1, Table 119, says about a predefined CMap: the Ordering of
// its character collection, and the lowest and the highest Supplement in its columns for the
// versions of PDF. The Registry is always Adobe.
type collection struct {
	ordering        string
	lowest, highest int64
}

// collections has the CMaps of Table 119 by their names without the last letter, H or V, and
// the hyphen in front of it.
var collections = map[string]collection{
	"GB-EUC": {"GB1", 0, 0}, "GBpc-EUC": {"GB1", 0, 0}, "GBK-EUC": {"GB1", 2, 2}, "GBKp-EUC": {"GB1", 2, 2},
	"GBK2K": {"GB1", 4, 4}, "UniGB-UCS2": {"GB1", 2, 4}, "UniGB-UTF16": {"GB1", 4, 4},

	"B5pc": {"CNS1", 0, 0}, "HKscs-B5": {"CNS1", 3, 3}, "ETen-B5": {"CNS1", 0, 0}, "ETenms-B5": {"CNS1", 0, 0},
	"CNS-EUC": {"CNS1", 0, 0}, "UniCNS-UCS2": {"CNS1", 0, 3}, "UniCNS-UTF16": {"CNS1", 4, 4},

	"83pv-RKSJ": {"Japan1", 1, 1}, "90ms-RKSJ": {"Japan1", 2, 2}, "90msp-RKSJ": {"Japan1", 2, 2},
	"90pv-RKSJ": {"Japan1", 1, 1}, "Add-RKSJ": {"Japan1", 1, 1}, "EUC": {"Japan1", 1, 1},
	"Ext-RKSJ": {"Japan1", 2, 2}, "": {"Japan1", 1, 1}, "UniJIS-UCS2": {"Japan1", 2, 4},
	"UniJIS-UCS2-HW": {"Japan1", 2, 4}, "UniJIS-UTF16": {"Japan1", 5, 5},

	"KSC-EUC": {"Korea1", 0, 0}, "KSCms-UHC": {"Korea1", 1, 1}, "KSCms-UHC-HW": {"Korea1", 1, 1},
	"KSCpc-EUC": {"Korea1", 0, 0}, "UniKS-UCS2": {"Korea1", 1, 1}, "UniKS-UTF16": {"Korea1", 2, 2},
}

// collectionOf is for the name of a predefined CMap other than Identity-H and Identity-V.
func collectionOf(cmap string) collection {
	return collections[strings.TrimSuffix(cmap[:len(cmap)-1], "-")]
}

// byVersion is for a predefined CMap whose Supplement depends on the version of PDF. uacheck
// does not choose one, so there is no single value to report.
func byVersion(c *facts.CMap) (collection, bool) {
	if c.Kind != facts.CMapNamed || !isPredefined(c.Name) {
		return collection{}, false
	}
	p := collectionOf(c.Name)
	return p, p.lowest < p.highest
}

// picker selects one of the three values.
type picker func(*facts.SystemInfo) facts.RawEntry

// side is one value of the CIDSystemInfo of the CIDFont or of the CMap. It is empty when there
// is no dictionary that could have it. The message is for the case that it is not known.
type side struct {
	facts.RawEntry
	message string
}

const unreadCIDFont = "uacheck does not know the CIDFont of this composite font: DescendantFonts could not be read, or has more than one entry."

func unknownSide(why, message string) side { return side{facts.RawEntry{Why: why}, message} }

func infoSide(info *facts.SystemInfo, pick picker) side {
	const unread = "The CIDSystemInfo of the CIDFont or the CMap in this composite font, or something in it, could not be read."
	if info.Why != "" {
		return unknownSide(info.Why, unread)
	}
	return side{pick(info), unread}
}

func fontSide(f *facts.CIDFont, pick picker) side {
	switch f.State {
	case facts.Unknown:
		return unknownSide(f.Why, unreadCIDFont)
	case facts.Absent:
		return unknownSide(facts.WhyNoDescendant, "This composite font has no CIDFont (DescendantFonts), so uacheck does not know its character collection.")
	}
	switch f.Subtype.Name {
	case "CIDFontType0", "CIDFontType2":
		return infoSide(&f.SystemInfo, pick)
	}
	return unknownSide(cmp.Or(f.Subtype.Why, facts.WhyNoType), "The descendant of this composite font has no Subtype that says it is a CIDFont (CIDFontType0 or CIDFontType2), so uacheck does not compare its character collection.")
}

// cmapSide is for a CMap other than Identity-H and Identity-V.
func cmapSide(c *facts.CMap, pick picker) side {
	const subject = "The CMap of this composite font"
	switch {
	case c.Kind == facts.CMapMissing:
		return unknownSide("cmap-missing", "This composite font has no Encoding, so uacheck does not know the character collection of its CMap.")
	case c.Kind == facts.CMapInvalid:
		return unknownSide("cmap-invalid", "The Encoding of this composite font is neither the name of a CMap nor a stream with one, so uacheck does not know the character collection of its CMap.")
	case c.Kind == facts.CMapNamed && !isPredefined(c.Name):
		return unknownSide("cmap-not-embedded", subject+" is neither predefined nor in the file, so uacheck does not know its character collection.")
	case c.Kind == facts.CMapNamed:
		p := collectionOf(c.Name)
		return side{RawEntry: pick(&facts.SystemInfo{
			Registry:   facts.RawEntry{Kind: "string", Bytes: []byte("Adobe")},
			Ordering:   facts.RawEntry{Kind: "string", Bytes: []byte(p.ordering)},
			Supplement: facts.RawEntry{Kind: "integer", Integer: &p.highest},
		})}
	case c.SystemInfo.Kind == "array":
		// ISO 32000-1, 9.7.3, allows an array for more than one collection, Table 120 does not.
		return unknownSide("cid-system-info-array", subject+" has an array as its CIDSystemInfo. ISO 14289-1 does not say how that compares with the one of the CIDFont.")
	}
	return infoSide(&c.SystemInfo, pick)
}

// aboutCollections compares one value of the CIDFont with that of the CMap, for each
// composite font.
func aboutCollections(ctx context.Context, doc *facts.Document, id, key string, pick picker, compare func(c *facts.CMap, font, cmap side) answer) (rule.Result, error) {
	return fontsOfType(ctx, doc, id, "Type0", func(f *facts.Font) answer {
		list, _ := f.CMaps()
		c, cid := list[0], f.CIDFont()
		switch {
		case c.Kind == facts.CMapUnknown: // it can be the name Identity-H
			return answer{rule.OutcomeUndecided, c.Why, "The CMap of this composite font" + unreadCMap, nil}
		case c.Kind == facts.CMapNamed && (c.Name == "Identity-H" || c.Name == "Identity-V"):
			return answer{}
		}
		font, cmap := fontSide(cid, pick), cmapSide(c, pick)
		a := compare(c, font, cmap)
		if a.outcome == rule.OutcomePass {
			return a
		}
		b := cmapAnswer(a.outcome, c, c.Name, a.code, a.message)
		if cid.Object != "" {
			b.values["cid_font_object"] = cid.Object
		}
		observe(b.values, "cid_font_"+key, font)
		if p, ranged := byVersion(c); ranged && key == "supplement" {
			b.values["cmap_supplement_min"], b.values["cmap_supplement_max"] = p.lowest, p.highest
		} else {
			observe(b.values, "cmap_"+key, cmap)
		}
		return b
	})
}

func observe(values map[string]any, name string, s side) {
	if s.Kind == "string" && len(s.Bytes) <= rule.MaxFont {
		values[name] = rule.EscapeName(string(s.Bytes))
	} else if s.Integer != nil {
		values[name] = *s.Integer
	}
}

// SameRegistry requires the same Registry in the CIDFont and the CMap.
func SameRegistry(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return aboutCollections(ctx, doc, "composite-font-registry-matches", "registry",
		func(s *facts.SystemInfo) facts.RawEntry { return s.Registry }, sameString("Registry", "registry-missing", "registries-differ"))
}

// SameOrdering requires the same Ordering in the CIDFont and the CMap.
func SameOrdering(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return aboutCollections(ctx, doc, "composite-font-ordering-matches", "ordering",
		func(s *facts.SystemInfo) facts.RawEntry { return s.Ordering }, sameString("Ordering", "ordering-missing", "orderings-differ"))
}

// madeFor begins each repair. CIDSystemInfo only says what the CIDs mean. To change the CMap or
// the CIDs so that the values agree would change the glyphs.
const madeFor = " Find out for which character collection the CIDFont and the CMap were made, and correct only a CIDSystemInfo that says something else."

const fixedCollection = " The CMap is predefined, so its character collection is the one in ISO 32000-1, Table 119."

func sameString(key, missing, differ string) func(*facts.CMap, side, side) answer {
	return func(c *facts.CMap, font, cmap side) answer {
		none := func(s side) bool { return s.Why == "" && s.Kind != "string" }
		without := func(who string) answer {
			return answer{rule.OutcomeFail, missing, who + " of this composite font has no string as " + key + " in its CIDSystemInfo." + madeFor + keepMappings, nil}
		}
		switch { // one that is missing cannot be the same as the other, whatever that is
		case none(font) && none(cmap):
			return without("Neither the CIDFont nor the CMap")
		case none(font):
			return without("The CIDFont")
		case none(cmap):
			return without("The CMap")
		case font.Why != "":
			return answer{rule.OutcomeUndecided, font.Why, font.message, nil}
		case cmap.Why != "":
			return answer{rule.OutcomeUndecided, cmap.Why, cmap.message, nil}
		case bytes.Equal(font.Bytes, cmap.Bytes):
			return answer{outcome: rule.OutcomePass}
		}
		message := "The CIDFont and the CMap of this composite font have a different " + key + " in their CIDSystemInfo."
		if c.Kind == facts.CMapNamed {
			message += fixedCollection
		}
		return answer{rule.OutcomeFail, differ, message + madeFor + " If both are right, they do not belong together." + keepMappings, nil}
	}
}

// SupplementNotLower requires that the Supplement of the CIDFont is not lower than that of the
// CMap.
func SupplementNotLower(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return aboutCollections(ctx, doc, "composite-font-supplement-not-lower", "supplement",
		func(s *facts.SystemInfo) facts.RawEntry { return s.Supplement }, supplements)
}

func supplements(c *facts.CMap, font, cmap side) answer {
	undecided := func(code, message string) answer { return answer{rule.OutcomeUndecided, code, message, nil} }
	switch {
	case font.Why != "":
		return undecided(font.Why, font.message)
	case cmap.Why != "":
		return undecided(cmap.Why, cmap.message)
	case font.Integer == nil, cmap.Integer == nil:
		return undecided("supplement-missing", "The CIDFont or the CMap of this composite font has no integer as Supplement in its CIDSystemInfo. ISO 32000-1 requires one, but ISO 14289-1 does not say how a missing one compares.")
	}
	has, needs, predefined := *font.Integer, *cmap.Integer, c.Kind == facts.CMapNamed
	surely := needs
	if predefined {
		surely = collectionOf(c.Name).lowest
	}
	switch {
	case has < surely:
		message := "The CIDFont of this composite font has a lower Supplement in its CIDSystemInfo than the CMap, so it may lack glyphs that the CMap can select."
		if predefined {
			message += fixedCollection
		}
		return answer{rule.OutcomeFail, "supplement-lower", message + madeFor + " If both are right, use a CIDFont for at least the Supplement of the CMap." + keepMappings, nil}
	case has < needs:
		return undecided("supplement-by-version", "The Supplement of the predefined CMap of this composite font depends on the version of PDF (ISO 32000-1, Table 119). That of the CIDFont is high enough for an earlier version, but not for the latest. ISO 14289-1 does not say which one counts.")
	case has < 0, needs < 0:
		return undecided("supplement-negative", "The CIDFont or the CMap of this composite font has a negative Supplement in its CIDSystemInfo. No character collection has one (ISO 32000-1, Table 116).")
	}
	return answer{outcome: rule.OutcomePass}
}

// GlyphMap requires that an embedded CIDFont of Type 2, which has a TrueType program, has a
// CIDToGIDMap that is a stream or the name Identity. What the stream has is not looked at.
//
// ISO 32000-1, 9.7.4.2, forbids the entry when the font is not embedded, so nothing is asked of
// such a font here.
func GlyphMap(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return fontsOfType(ctx, doc, "cidtogidmap-entry-present", "Type0", func(f *facts.Font) answer {
		a := glyphMap(f, f.CIDFont())
		if object := f.CIDFont().Object; object != "" && a.outcome != rule.OutcomePass {
			a.values = map[string]any{"cid_font_object": object}
		}
		return a
	})
}

func glyphMap(f *facts.Font, c *facts.CIDFont) answer {
	const subject = "The CIDFont of this composite font"
	entry := c.CIDToGIDMap
	undecided := func(code, message string) answer { return answer{rule.OutcomeUndecided, code, message, nil} }
	switch {
	case c.State == facts.Unknown:
		return undecided(c.Why, unreadCIDFont)
	case c.State == facts.Absent:
		return undecided(facts.WhyNoDescendant, "This composite font has no CIDFont (DescendantFonts), so uacheck does not know whether it needs a CIDToGIDMap.")
	case c.Subtype.Name == "CIDFontType0":
		return answer{}
	case c.Subtype.Name != "CIDFontType2":
		return undecided(cmp.Or(c.Subtype.Why, facts.WhyNoType), subject+" has no Subtype that says whether it is a TrueType font (CIDFontType2), so uacheck does not know whether it needs a CIDToGIDMap.")
	case f.Program == facts.Absent && f.Why != facts.WhyOtherProgram:
		return answer{}
	case entry.Kind == "stream", entry.Name == "Identity":
		return answer{outcome: rule.OutcomePass}
	case entry.Why != "":
		return undecided(entry.Why, subject+" has a CIDToGIDMap that could not be read.")
	}
	// Without the entry, the CIDs are glyph indices already (ISO 32000-1, Table 117).
	a := answer{rule.OutcomeFail, "cidtogidmap-missing", subject + " is a TrueType font without a CIDToGIDMap. That means Identity: each CID is the index of its glyph. Add CIDToGIDMap with the name Identity, which keeps every glyph. If the text shows wrong glyphs already," + glyphStream, nil}
	if entry.Kind != "" {
		a.code, a.message = "cidtogidmap-invalid", subject+" is a TrueType font with a CIDToGIDMap that is neither a stream nor the name Identity. Find out which glyphs its CIDs stand for. Use the name Identity only if each CID is the index of its glyph. Otherwise,"+glyphStream+keepMappings
	}
	if f.Program != facts.Present {
		a.outcome, a.code = rule.OutcomeUndecided, f.Why
		a.message = subject + " is a TrueType font without a right CIDToGIDMap. It needs one only when it is embedded, and uacheck could not establish that: its font program is unreadable, or in an entry or of a Subtype that is not for this type of font."
	}
	return a
}

const glyphStream = " the CIDFont needs a stream with the glyph index of each CID."
