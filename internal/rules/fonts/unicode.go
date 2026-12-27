package fonts

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// Unicode implements two requirements for every font that text uses, also invisible text.
//
// ISO 14289-1, 7.21.7, is about the font: its ToUnicode CMap has every code that text shows,
// unless the font is one of four kinds. What surrounds the text does not matter, and neither
// clause leaves out artifacts.
//
// 7.2 (and 7.7 for formulas represented as character data, Matterhorn 10-001 and 17-003) is
// about each character code: it maps to Unicode as ISO 32000-1, 14.8.2.4.2, says, by one of the
// methods in 9.10.2. They have an order, and when one gives no character, the next one counts. A
// font can meet the first requirement and break the second one: WinAnsiEncoding needs no
// ToUnicode, but has no character for the code 13.
//
// Codes of different lengths are different codes (ISO 32000-1, 9.7.6.2), so the CMap needs a
// row of the same length. For composite fonts its codespace has to cover the code strictly
// (9.10.3). For a simple font, whose character codes in content streams are always one byte
// (9.4.3, 9.6), a complete ToUnicode CMap with a two-byte codespace range covering the code
// byte-by-byte (such as <0000>-<FFFF>) and a non-conflicting one-byte entry mapping to a valid
// Unicode character is accepted. Otherwise, a row for a code that no range has proves no character
// and no proof that one is missing.
//
// So a font that 7.21.7 lets do without ToUnicode still needs a method. For glyph names, 9.10.2
// asks for one of the three predefined encodings, with whatever Differences puts in them, or for
// Differences with names of two character sets only, also those that no text uses. When a code
// has a name in the Adobe Glyph List, but the font meets neither condition, the standards leave
// open what that means, and the rule is undecided. A code without such a name has no character
// in any reading.
//
// A code that only stands where an ActualText replaces the text (14.9.4) is left out. 9.10.2
// does not name ActualText as a method, but 9.10.1 and 14.8.2.4.2, note 3, do as a way to give
// the characters. Alt and E do not replace a text like that. It is undecided when the
// ActualText is empty, or when only the parent tree leads from the text to it. The ActualText
// for an annotation replaces the text of its appearance only, not of a form that content shows.
// It is also undecided when the structure tree and the parent tree disagree about the
// annotation.
//
// Whether the characters in a ToUnicode CMap are useful or right is not looked at.
func Unicode(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "text-maps-to-unicode", rules.Alone, func(*facts.Element) bool { return false })
	if err != nil {
		return rule.Result{}, err
	}
	fonts, err := doc.Fonts(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	texts, err := doc.TextMaps(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	for _, f := range fonts.List {
		if f.Used == facts.Absent {
			continue
		}
		a := unicodeAnswer{answer: answer{rule.OutcomeUndecided, cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read this font, so it does not know whether its characters map to Unicode.", nil}}
		if text := texts[f]; text != nil && f.Subtype != "" {
			a = judgeText(f, text)
		}
		target := f.InAnyMode()
		if a.page != 0 {
			target = f.OnPage(a.page)
		}
		switch a.outcome {
		case rule.OutcomePass:
			c.Pass()
			continue
		case rule.OutcomeUndecided:
			c.Undecided(target, a.code, a.message)
		default:
			c.Fail(target, a.code, a.message)
		}
		values := map[string]any{"pages": f.UsedOn[:min(len(f.UsedOn), 10)], "page_count": len(f.UsedOn)}
		if f.Rendered == facts.Absent {
			values["only_invisible_text"] = true
		}
		maps.Copy(values, a.values)
		c.Observed(values)
	}
	addGaps(c, fonts.Gaps, func(string) bool { return true })
	return c.Decided()
}

// unicodeAnswer has the page of the text that it is about, or 0 when it is about the font.
type unicodeAnswer struct {
	answer
	page int
}

const (
	addMap     = " Embed the font with a ToUnicode CMap that has the right character for every code of the text."
	addCodes   = " Add the right character for each of these codes to the ToUnicode CMap of the font, or give it one."
	unsureUse  = " uacheck does not know whether a page or annotation has text with it."
	unsureText = " uacheck does not know whether an ActualText replaces them."
)

// judgeText gives the most serious answer. A failure stands, whatever else is not known. The
// message starts with the clause that the answer is about, as the two ask different things.
func judgeText(f *facts.Font, t *facts.TextMap) unicodeAnswer {
	worst, clause := aboutFont(f, t), "7.21.7"
	if other := aboutCodes(f, t); severity(other.outcome) > severity(worst.outcome) {
		worst, clause = other, "7.2"
	}
	if worst.outcome != rule.OutcomePass {
		worst.message = "Clause " + clause + ": " + worst.message
	}
	return worst
}

// aboutFont looks at 7.21.7.
func aboutFont(f *facts.Font, t *facts.TextMap) unicodeAnswer {
	pass := unicodeAnswer{answer: answer{outcome: rule.OutcomePass}}
	exempt, why := needsNoMap(f, t)
	if exempt == facts.Present {
		return pass
	}
	undecided := func(code, message string) unicodeAnswer {
		return unicodeAnswer{answer: answer{rule.OutcomeUndecided, code, message, nil}}
	}
	// wrong is for a font that is certain to break the clause, if text uses it like that.
	wrong := func(used facts.State, a answer, page int) unicodeAnswer {
		switch {
		case exempt == facts.Unknown: // the codes and their page stay, as they are what may be wrong
			a.outcome, a.code, a.message = rule.OutcomeUndecided, why, a.message+" Only some kinds of fonts may do without that, and uacheck does not know whether this is one of them"+becauseOf(f, why)+"."
		case used == facts.Unknown:
			a.outcome, a.code, a.message = rule.OutcomeUndecided, facts.WhyFontUse, a.message+unsureUse
		}
		return unicodeAnswer{a, page}
	}
	switch t.Map {
	case facts.CMapUnknown:
		return undecided(t.MapWhy, "The ToUnicode entry of this font could not be read.")
	case facts.CMapMissing:
		return wrong(f.Used, answer{rule.OutcomeFail, "unicode-map-missing", "This font has no ToUnicode CMap, and its kind of font needs one." + addMap, nil}, 0)
	case facts.CMapNamed, facts.CMapInvalid:
		return wrong(f.Used, answer{rule.OutcomeFail, "unicode-map-invalid", "The ToUnicode entry of this font is no stream with a CMap, and its kind of font needs one." + addMap, nil}, 0)
	}
	var missing, unsure, outside []facts.TextCode
	unread := false
	for _, c := range t.Codes {
		switch {
		case c.Outside:
			outside = append(outside, c)
		case c.Mapped == facts.Unknown:
			unread = true
		case c.Mapped == facts.Absent && c.Used == facts.Present:
			missing = append(missing, c)
		case c.Mapped == facts.Absent:
			unsure = append(unsure, c)
		}
	}
	lacks := func(codes []facts.TextCode) unicodeAnswer {
		return wrong(codes[0].Used, answer{rule.OutcomeFail, "code-not-in-unicode-map", "The ToUnicode CMap of this font lacks codes that its text uses, and its kind of font needs all of them." + addCodes + " An entry counts only for a code that a codespace range of the CMap has (or, for a simple font, a one-byte entry covered by a two-byte codespace range such as <0000>-<FFFF>).", codeValues(codes)}, codes[0].Page)
	}
	switch {
	case len(missing) > 0:
		return lacks(missing)
	case unread:
		return undecided(t.MapWhy, unreadMap[t.MapWhy])
	case len(outside) > 0:
		a := outsideSpace(t, outside)
		if exempt == facts.Unknown {
			a.message += " Only some kinds of fonts may do without the CMap, and uacheck does not know whether this is one of them" + becauseOf(f, why) + "."
		}
		return unicodeAnswer{a, outside[0].Page}
	case t.Unread.Used != facts.Absent:
		return undecided(t.UnreadWhy, unreadText(t))
	case len(unsure) > 0:
		return lacks(unsure)
	}
	return pass
}

// outsideSpace is about codes with a row that no codespace range has.
func outsideSpace(t *facts.TextMap, codes []facts.TextCode) answer {
	values := codeValues(codes)
	values["codespace"] = t.Codespace
	return answer{rule.OutcomeUndecided, facts.WhyOutsideSpace, "The ToUnicode CMap of this font has entries of the same length as these codes, but none of its codespace ranges (" + strings.Join(t.Codespace, ", ") + ") has them. The entries and the ranges contradict each other, so they neither prove the characters nor show that these are missing. Make the ranges and the length of the entries match the Encoding of the font: a simple font has codes of one byte, with the range <00>-<FF>.", values}
}

var unreadMap = map[string]string{
	facts.WhyUnreadable: "The ToUnicode CMap of this font could not be read: it is damaged, too large, or in a format that uacheck does not read.",
	facts.WhyMapPart:    "uacheck did not find all codes of the text in the ToUnicode CMap of this font. The CMap builds on another one, or has something that uacheck does not understand, so it may have them.",
	facts.WhyMapLimit:   "The fonts of this document have more in their ToUnicode CMaps than uacheck reads, so it did not look up the codes of this font.",
}

func unreadText(t *facts.TextMap) string {
	if t.UnreadWhy == facts.WhyFontUse {
		return "Glyphs of a Type 3 font may show other text with this font. uacheck does not know whether they do."
	}
	return "uacheck could not separate the character codes of some text in this font: the CMap in its Encoding is not in the file, could not be read or does not have them, or the document has too much text."
}

// needsNoMap says whether the font is one of the four kinds in 7.21.7, with a reason when that
// is not known. Some of these go by the glyph names that text uses, so they cannot be told
// while the codes of some text are not known, also when an ActualText replaces that text. One
// name that is known to be used and is not listed settles it anyway.
func needsNoMap(f *facts.Font, t *facts.TextMap) (facts.State, string) {
	if f.Subtype == "Type0" {
		return t.Collection, t.CollectionWhy
	}
	unread := t.Unread.Used != facts.Absent
	named, why := facts.Present, ""
	if len(t.Codes) == 0 || unread {
		named, why = facts.Unknown, t.UnreadWhy
	}
	for _, c := range t.Codes {
		switch {
		case c.Named == facts.Absent && c.Used == facts.Present:
			named = facts.Absent
		case named == facts.Absent:
		case c.Named == facts.Absent:
			named, why = facts.Unknown, facts.WhyFontUse
		case c.Named == facts.Unknown:
			named, why = facts.Unknown, c.NamedWhy
		}
	}
	switch {
	case t.Predefined == facts.Present:
		// The clause does not say whether a font still "uses" the encoding when Differences
		// puts another glyph in the place of a character.
		if f.Subtype == "TrueType" {
			return facts.Present, ""
		}
		for _, c := range t.Codes {
			switch {
			case c.Differs && c.Named == facts.Absent:
				return facts.Unknown, "predefined-encoding-changed"
			case c.Named == facts.Unknown: // the name it may have from Differences is not known
				return facts.Unknown, c.NamedWhy
			}
		}
		if unread && t.Unlisted {
			return facts.Unknown, t.UnreadWhy
		}
		return facts.Present, ""
	case f.Subtype == "TrueType" && f.Symbolic == facts.Absent:
		return facts.Present, ""
	case t.Predefined == facts.Unknown:
		// Differences can name every code, so that no code has the reason.
		return facts.Unknown, cmp.Or(why, t.PredefinedWhy)
	case f.Subtype == "TrueType" && f.Symbolic == facts.Unknown:
		return facts.Unknown, f.SymbolicWhy
	case f.Subtype == "TrueType":
		return facts.Absent, ""
	case f.Subtype != "Type1" && f.Subtype != "Type3" && f.Subtype != "MMType1":
		// Only these go by glyph names. MMType1 extends Type 1 (ISO 32000-1, 9.6.2.3).
		return facts.Unknown, facts.WhyNoType
	}
	return named, why
}

func becauseOf(f *facts.Font, why string) string {
	switch {
	case f.Subtype == "TrueType" && f.Symbolic == facts.Unknown && unclear[why] != "":
		return ", because " + unclear[why]
	case why == facts.WhyNoType:
		return ", because its Subtype is not one that ISO 32000-1 has for a simple font"
	case why == facts.WhyBuiltIn:
		return ", because only its font program has the glyph names"
	case why == "predefined-encoding-changed":
		return ", because Differences changes its predefined encoding"
	case why == facts.WhyCodesUnread:
		return ", because it could not tell all the character codes of the text"
	case why == facts.WhyMapLimit:
		return ", because the fonts have more in their Differences arrays and CMaps than it reads"
	}
	return ""
}

// aboutCodes looks at 7.2.
func aboutCodes(f *facts.Font, t *facts.TextMap) unicodeAnswer {
	var without, unsure, unread, outside []facts.TextCode
	for _, c := range t.Codes {
		known := t.Map != facts.CMapUnknown && c.Mapped != facts.Unknown && c.Decoded != facts.Unknown && t.Collection != facts.Present && t.CollectionWhy == ""
		switch {
		case c.Mapped == facts.Present, c.Decoded == facts.Present, c.Plain == facts.Absent:
		case c.Outside:
			outside = append(outside, c)
		case !known:
			unread = append(unread, c)
		case c.Plain == facts.Unknown:
			unsure = append(unsure, c)
		default:
			without = append(without, c)
		}
	}
	const message = "Some character codes in the text of this font do not map to Unicode: they are in no ToUnicode CMap, and "
	lacks := func(codes []facts.TextCode, outcome rule.Outcome, code, more string) unicodeAnswer {
		how := "its encoding has no character for them."
		if f.Subtype == "Type0" {
			how = "it does not use a character collection that would tell their characters."
		} else if codes[0].Differs {
			how = "Differences gives them glyph names that are not in the Adobe Glyph List."
		}
		return unicodeAnswer{answer{outcome, code, message + how + more, codeValues(codes)}, codes[0].PlainPage}
	}
	switch {
	case len(without) > 0:
		return lacks(without, rule.OutcomeFail, "code-without-unicode", addCodes+" If a code stands for no character, remove it from the text.")
	case len(outside) > 0:
		return unicodeAnswer{outsideSpace(t, outside), outside[0].PlainPage}
	case len(unread) > 0:
		code, text := whyUnmapped(t, unread[0])
		return unicodeAnswer{answer{rule.OutcomeUndecided, code, text, codeValues(unread)}, unread[0].PlainPage}
	case t.Unread.Plain != facts.Absent:
		if t.Collection == facts.Present && t.Map != facts.CMapStream {
			return unicodeAnswer{answer{rule.OutcomeUndecided, noCollectionMap, collectionMap, nil}, t.Unread.PlainPage}
		}
		return unicodeAnswer{answer{rule.OutcomeUndecided, t.UnreadWhy, unreadText(t), nil}, t.Unread.PlainPage}
	case len(unsure) > 0 && unsure[0].PlainWhy == facts.WhyFontUse:
		return lacks(unsure, rule.OutcomeUndecided, facts.WhyFontUse, " uacheck does not know whether a page or annotation shows them.")
	case len(unsure) > 0:
		return lacks(unsure, rule.OutcomeUndecided, unsure[0].PlainWhy, unsureText)
	}
	return unicodeAnswer{answer: answer{outcome: rule.OutcomePass}}
}

// The characters of the four collections are in CMaps such as Adobe-Japan1-UCS2, which a
// reader has to bring along (ISO 32000-1, 9.10.2). uacheck has none of them.
const (
	noCollectionMap = "collection-map-not-available"
	collectionMap   = "This composite font needs no ToUnicode CMap, because its character collection tells the characters. uacheck does not have the CMaps for that, so it does not know whether every code of the text has one."
)

func whyUnmapped(t *facts.TextMap, c facts.TextCode) (code, message string) {
	switch {
	case t.Map == facts.CMapUnknown:
		return t.MapWhy, "The ToUnicode entry of this font could not be read."
	case c.Mapped == facts.Unknown:
		return t.MapWhy, unreadMap[t.MapWhy]
	case t.Collection == facts.Present:
		return noCollectionMap, collectionMap
	case t.CollectionWhy != "":
		return t.CollectionWhy, "uacheck could not read which character collection this composite font uses, so it does not know whether every code of its text has a character."
	case c.DecodedWhy == facts.WhyMethod:
		return c.DecodedWhy, "Some character codes in the text of this font have a glyph name, but ISO 32000-1, 9.10.2, does not clearly say that it gives them a character. That is certain for a font that has MacRomanEncoding, MacExpertEncoding or WinAnsiEncoding as its encoding or base encoding, and for a Differences array with only names of the standard Latin character set and the Symbol font. Add these codes to the ToUnicode CMap of the font, or give it one."
	case c.DecodedWhy == facts.WhyBuiltIn:
		return c.DecodedWhy, "Only the font program tells which characters some codes in the text of this font stand for. uacheck does not read that."
	case c.DecodedWhy == facts.WhyMapLimit:
		return c.DecodedWhy, "The fonts of this document have more in their Differences arrays than uacheck reads, so it did not look up the codes of this font."
	}
	return c.DecodedWhy, "The Encoding of this font, or something in it, could not be read or is none that ISO 32000-1 allows, so uacheck does not know which characters its codes stand for."
}

// codeValues has the first codes, with two digits for each of their bytes, and their number.
func codeValues(codes []facts.TextCode) map[string]any {
	var first []string
	for _, c := range codes[:min(len(codes), 10)] {
		first = append(first, fmt.Sprintf("0x%0*x", 2*int(c.Width), c.Value))
	}
	return map[string]any{"codes": first, "code_count": len(codes)}
}
