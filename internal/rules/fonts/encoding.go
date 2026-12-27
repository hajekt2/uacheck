package fonts

import (
	"context"
	"maps"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// The rules in this file implement what ISO 14289-1, 7.21.6 asks of the dictionary of a
// TrueType font. They are about every font that a text uses, also one in text rendering
// mode 3 only: 7.21.1 exempts these from a requirement only when that names rendering. A
// font that no text uses is left alone, and so is one that only a form uses that nothing
// paints, or a glyph of a Type 3 font that no visible text shows. A tiling pattern or soft
// mask may be painted or not, so a wrong font that only these use is undecided.
//
// The flags of a font decide whether it is symbolic. When they do not, a font can still
// fail: an Encoding that is wrong for a non-symbolic font is wrong for a symbolic one too,
// which may have none. The advice then names what each kind needs. Correct flags alone make
// no wrong encoding right.

// unclear says why the flags do not decide whether a font is symbolic.
var unclear = map[string]string{
	facts.WhyNoDescriptor: "it has no font descriptor (FontDescriptor)",
	facts.WhyNoFlags:      "its font descriptor has no Flags",
	facts.WhyInvalidFlags: "Flags in its font descriptor is no unsigned 32-bit integer",
	facts.WhyBothFlags:    "Flags in its font descriptor has both the Symbolic and the Nonsymbolic bit",
	facts.WhyNeitherFlags: "Flags in its font descriptor has neither the Symbolic nor the Nonsymbolic bit",
	facts.WhyUnreadable:   "its font descriptor could not be read",
}

const unreadEncoding = "The Encoding of this TrueType font, or something in it, could not be read."

// keepText ends each advice that changes how the codes of the text lead to characters.
const keepText = " Every character code of its text has to give the intended character. If that is not possible this way, generate the font and the text again together."

// nonSymbolicNeeds is what 7.21.6 asks of the Encoding of a non-symbolic font, for the form
// that it has now. A name in place of a dictionary would drop its Differences, which can
// change the text. It does not say whether the Encoding is right already.
func nonSymbolicNeeds(e *facts.Encoding) string {
	switch {
	case e.State == facts.Absent:
		return "it needs an Encoding: MacRomanEncoding or WinAnsiEncoding."
	case e.Dictionary:
		return "keep the dictionary in Encoding, with any Differences. Its BaseEncoding has to be MacRomanEncoding or WinAnsiEncoding, and the glyph names in Differences have to be in the Adobe Glyph List."
	}
	return "its Encoding has to be MacRomanEncoding or WinAnsiEncoding."
}

// repairs ends the message about a font that the flags do not classify, with what is right
// for each kind of font.
func repairs(f *facts.Font) string {
	advice := " uacheck does not know whether the font is symbolic, because " + unclear[f.SymbolicWhy] + ". Correct that."
	if f.Encoding.State != facts.Absent {
		advice += " If the font is symbolic, also remove its Encoding."
	}
	return advice + " If the font is non-symbolic, " + nonSymbolicNeeds(&f.Encoding) + keepText
}

// answer is what a rule says about one font, or nothing when the outcome is empty.
type answer struct {
	outcome       rule.Outcome
	code, message string
	values        map[string]any
}

// DeclaredEncoding requires MacRomanEncoding or WinAnsiEncoding of a non-symbolic font.
func DeclaredEncoding(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return fontsOfType(ctx, doc, "non-symbolic-truetype-font-declares-encoding", "TrueType", func(f *facts.Font) answer {
		e := f.Encoding
		a := answer{outcome: rule.OutcomeFail}
		switch {
		case f.Symbolic == facts.Present:
			return answer{}
		case e.Name == "MacRomanEncoding", e.Name == "WinAnsiEncoding":
			return answer{outcome: rule.OutcomePass}
		case e.State == facts.Unknown, e.Base == facts.Unknown:
			return answer{rule.OutcomeUndecided, e.Why, unreadEncoding, nil}
		case e.State == facts.Absent && f.Symbolic == facts.Unknown:
			return answer{rule.OutcomeUndecided, f.SymbolicWhy, "This TrueType font has no Encoding. A non-symbolic font needs one, and a symbolic font may not have one." + repairs(f), nil}
		case e.State == facts.Absent:
			a.code, a.message = "encoding-missing", "This TrueType font has no Encoding."
		case e.Base == facts.Absent:
			a.code, a.message = "base-encoding-missing", "The Encoding of this TrueType font is a dictionary without a BaseEncoding."
		case e.Dictionary:
			a.code, a.message = "encoding-not-allowed", "BaseEncoding in the Encoding of this TrueType font is neither MacRomanEncoding nor WinAnsiEncoding."
		default:
			a.code, a.message = "encoding-not-allowed", "The Encoding of this TrueType font is neither MacRomanEncoding nor WinAnsiEncoding nor a dictionary."
		}
		if e.Name != "" && len(e.Name) <= rule.MaxFont {
			a.values = map[string]any{"encoding": rule.EscapeName(e.Name)}
		}
		if f.Symbolic == facts.Unknown {
			a.message += " That is wrong for a non-symbolic font, and a symbolic font may have no Encoding at all." + repairs(f)
		} else {
			a.message += " Its flags say that it is non-symbolic, so " + nonSymbolicNeeds(&e) + keepText
		}
		return a
	})
}

// StandardGlyphNames requires that Differences of a non-symbolic font has only names in the
// Adobe Glyph List. The list is taken at its word: it has no uni0041, f_i or .notdef. What
// the clause asks of the font program then is not looked at.
func StandardGlyphNames(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return fontsOfType(ctx, doc, "non-symbolic-truetype-names-standard", "TrueType", func(f *facts.Font) answer {
		e := f.Encoding
		switch {
		case f.Symbolic == facts.Present, e.Differences == facts.Absent:
			return answer{}
		case e.UnlistedCount > 0:
			a := answer{rule.OutcomeFail, "glyph-name-not-listed", "Differences in the Encoding of this TrueType font has glyph names that are not in the Adobe Glyph List.", map[string]any{"glyph_name_count": e.UnlistedCount}}
			var names []string
			for _, name := range e.Unlisted {
				if len(name) <= rule.MaxFont {
					names = append(names, rule.EscapeName(name))
				}
			}
			if names != nil {
				a.values["glyph_names"] = names
			}
			if f.Symbolic == facts.Unknown {
				a.message += " That is wrong for a non-symbolic font, and a symbolic font may have no Encoding at all." + repairs(f)
			} else {
				a.message += " Its flags say that it is non-symbolic, so replace each of them with the name that the list has for the same character, and keep the other entries." + keepText
			}
			return a
		case e.NamesWhy == facts.WhyNamesLimit:
			return answer{rule.OutcomeUndecided, e.NamesWhy, "The fonts of this document have more in their Differences arrays than uacheck reads, so it did not check all glyph names of this TrueType font.", nil}
		case e.Differences == facts.Unknown, e.Unread:
			return answer{rule.OutcomeUndecided, e.NamesWhy, unreadEncoding, nil}
		}
		return answer{outcome: rule.OutcomePass}
	})
}

// NoEncoding requires that a symbolic font has no Encoding.
func NoEncoding(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return fontsOfType(ctx, doc, "symbolic-truetype-font-declares-no-encoding", "TrueType", func(f *facts.Font) answer {
		switch {
		case f.Symbolic == facts.Absent:
			return answer{}
		case f.Encoding.State == facts.Absent:
			return answer{outcome: rule.OutcomePass}
		case f.Encoding.State == facts.Unknown:
			return answer{rule.OutcomeUndecided, f.Encoding.Why, unreadEncoding, nil}
		case f.Symbolic == facts.Unknown:
			return answer{rule.OutcomeUndecided, f.SymbolicWhy, "This TrueType font has an Encoding. A symbolic font may not have one, and a non-symbolic font needs one." + repairs(f), nil}
		}
		return answer{rule.OutcomeFail, "encoding-present", "This TrueType font has an Encoding, but its flags say that it is symbolic. Remove the Encoding. If the font has only characters of the standard Latin set, correct the flags instead, and then " + nonSymbolicNeeds(&f.Encoding) + keepText, nil}
	})
}

var typeNames = map[string]string{"TrueType": "a TrueType font", "Type0": "a composite font"}

// fontsOfType judges each font of one type that text uses, in any text rendering mode.
func fontsOfType(ctx context.Context, doc *facts.Document, id, subtype string, judge func(*facts.Font) answer) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, id, rules.Alone, func(*facts.Element) bool { return false })
	if err != nil {
		return rule.Result{}, err
	}
	fonts, err := doc.Fonts(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	for _, f := range fonts.List {
		var a answer
		switch {
		case f.Used == facts.Absent:
		case f.Subtype == subtype:
			a = judge(f)
		case f.Subtype == "":
			a = answer{rule.OutcomeUndecided, f.Why, "uacheck could not read the type of this font, so it does not know whether it is " + typeNames[subtype] + ".", nil}
		}
		switch {
		case a.outcome == "":
			continue
		case a.outcome == rule.OutcomePass:
			c.Pass()
			continue
		case a.outcome == rule.OutcomeUndecided:
			c.Undecided(f.InAnyMode(), a.code, a.message)
		case f.Used == facts.Unknown:
			c.Undecided(f.InAnyMode(), "font-use-unknown", a.message+" uacheck does not know whether a page or annotation has text with it.")
		default:
			c.Fail(f.InAnyMode(), a.code, a.message)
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
