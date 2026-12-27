package fonts

import (
	"cmp"
	"context"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// UnicodeValues implements the last requirement of ISO 14289-1, 7.21.7 (Matterhorn 31-028 and
// 31-029): the Unicode values in a ToUnicode CMap are all greater than zero, and none is U+FEFF
// or U+FFFE.
//
// The clause says "all", so a code that no text shows counts too, and so does each value of a
// code that has several. It is about the CMap, so a font that does not need one is not left out
// when it has one. A font without one is for text-maps-to-unicode. As 7.21.1 says, the clause is
// about fonts in any text rendering mode.
//
// A CMap can have two entries for one code. Readers use the last one, and the clause does not say
// whether the value of the first one counts, so that is undecided. A CMap that builds on another
// one can have more values than uacheck reads.
func UnicodeValues(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "tounicode-no-invalid-values", rules.Alone, func(*facts.Element) bool { return false })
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
		text := texts[f]
		if text == nil {
			c.Undecided(f.InAnyMode(), cmp.Or(f.Why, facts.WhyUnreadable), "uacheck could not read this font, so it does not know which Unicode values its ToUnicode CMap has.")
			continue
		}
		switch text.Map {
		case facts.CMapMissing, facts.CMapNamed, facts.CMapInvalid: // no CMap, so no values
			continue
		case facts.CMapUnknown:
			c.Undecided(f.InAnyMode(), text.MapWhy, "The ToUnicode entry of this font could not be read, so uacheck does not know which Unicode values it has.")
			continue
		}
		switch invalid := text.Invalid; {
		case invalid.Count > 0:
			invalidValues(c, f, invalid)
		case text.MapWhy != "":
			c.Undecided(f.InAnyMode(), text.MapWhy, unreadValues[text.MapWhy])
		default:
			c.Pass()
		}
	}
	addGaps(c, fonts.Gaps, func(string) bool { return true })
	return c.Decided()
}

var unreadValues = map[string]string{
	facts.WhyUnreadable: "The ToUnicode CMap of this font could not be read: it is damaged, too large, or in a format that uacheck does not read. So it may have U+0000, U+FEFF or U+FFFE as a value.",
	facts.WhyMapPart:    "The ToUnicode CMap of this font builds on another one, which uacheck does not read. That one may have U+0000, U+FEFF or U+FFFE as a value.",
	facts.WhyMapLimit:   "The fonts of this document have more in their ToUnicode CMaps than uacheck reads, so it does not know which Unicode values the one of this font has.",
}

func invalidValues(c *rules.Check, f *facts.Font, invalid facts.InvalidValues) {
	target, codes := f.InAnyMode(), invalid.First
	if len(invalid.Shown) > 0 {
		codes = invalid.Shown
		target = f.OnPage(codes[0].Page)
	}
	message := "The ToUnicode CMap of this font gives character codes the value " + strings.Join(invalid.Values, " or ") + ". Such a value is only a placeholder and tells no character."
	if invalid.Replaced {
		message += " A later entry has another value for each of these codes, and the standard does not say whether the first one counts. Remove it."
	} else if len(invalid.Shown) > 0 {
		message += " Text with these codes may be read aloud, searched or copied wrongly."
	} else {
		message += " uacheck found no text with these codes, but the clause is about every value in the CMap."
	}
	switch {
	case invalid.Replaced:
		c.Undecided(target, "unicode-value-replaced", message)
	case f.Used == facts.Unknown:
		c.Undecided(target, facts.WhyFontUse, message+unsureUse)
	default:
		c.Fail(target, "unicode-value-invalid", message+" Give each code the character that it stands for, or remove the entries that no text needs.")
	}
	values := codeValues(codes)
	values["code_count"] = invalid.Count
	values["used_code_count"] = len(invalid.Shown)
	values["unicode_values"] = invalid.Values
	values["pages"], values["page_count"] = f.UsedOn[:min(len(f.UsedOn), 10)], len(f.UsedOn)
	if f.Rendered == facts.Absent {
		values["only_invisible_text"] = true
	}
	c.Observed(values)
}
