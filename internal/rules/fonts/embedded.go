// Package fonts checks the fonts that text uses.
package fonts

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

var notEmbedded = map[string]string{
	facts.WhyNoDescriptor: "This font is not embedded: it has no font descriptor (FontDescriptor), which would lead to its font program.",
	facts.WhyNoProgram:    "This font is not embedded: its font descriptor has no font program (FontFile, FontFile2 or FontFile3).",
	facts.WhyOtherProgram: "This font is not embedded: the font program in its font descriptor is in an entry, or has a Subtype, that is not for this type of font.",
	facts.WhyNoDescendant: "This font is not embedded: it is a composite font without a descendant font (DescendantFonts), which would lead to its font program.",
}

var gaps = map[string]string{
	facts.WhyContentInvalid:          "Some content that belongs to this page has a syntax error. uacheck did not read what follows it, so it may use other fonts.",
	facts.WhyContentLimit:            "This page or the document has more content than uacheck reads, so it may use other fonts.",
	facts.WhyPartUnreadable:          "The page, its content, or something that it can show is missing, damaged or in a format that uacheck does not read, so it may use other fonts.",
	facts.WhyFontUnresolved:          "Some text on this page selects a font that is missing or damaged, or none, so uacheck could not check its font.",
	facts.WhyInvisibleFontUnresolved: "Some invisible text on this page selects a font that is missing or damaged, or none, so uacheck could not check its font.",
}

// Embedded implements ISO 14289-1, 7.21.4.1: the program of every font used for
// rendering is in the file. A font is used if a content stream shows a glyph of it, also
// one that draws an annotation, whatever the state of that is and also when it is hidden.
// Only text rendering mode 3 makes it exempt. The 14 standard fonts are not. Text in
// the glyphs of a Type 3 font counts when these are shown, but tiling patterns and soft
// masks that only a glyph uses are not looked at.
func Embedded(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "fonts-embedded", rules.Alone, func(*facts.Element) bool { return false })
	if err != nil {
		return rule.Result{}, err
	}
	fonts, err := doc.Fonts(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	for _, f := range fonts.List {
		switch {
		case f.Rendered == facts.Absent:
			continue
		case f.Program == facts.Present && f.ProgramValid == facts.Present:
			c.Pass()
			continue
		case f.Program == facts.Present && f.ProgramValid == facts.Unknown:
			msg := "uacheck could not read the embedded font program of this font, so it could not verify that a valid font program is embedded."
			if f.ProgramValidWhy == facts.WhyProgramUnsupported {
				msg = "This font's embedded font program uses a format variant that uacheck does not parse, so it could not verify that a valid font program is embedded."
			}
			c.Undecided(f, f.ProgramValidWhy, msg)
		case f.Program == facts.Present && f.Rendered == facts.Unknown:
			c.Undecided(f, "font-use-unknown", "The embedded font program of this font is invalid, and uacheck does not know whether a page or annotation shows text with it.")
		case f.Program == facts.Present:
			c.Fail(f, f.ProgramValidWhy, "This font's embedded font program is invalid or damaged and cannot be read as a font program of its declared format.")
		case f.Program == facts.Unknown:
			c.Undecided(f, f.Why, "uacheck could not read whether this font is embedded, because its dictionary, its font descriptor or its font program is damaged or does not give its type.")
		case f.Rendered == facts.Unknown:
			c.Undecided(f, "font-use-unknown", "This font is not embedded, and uacheck does not know whether a page or annotation shows text with it.")
		default:
			c.Fail(f, f.Why, notEmbedded[f.Why])
		}
		c.Observed(map[string]any{"font_type": rule.EscapeName(f.Subtype), "pages": f.Pages[:min(len(f.Pages), 10)], "page_count": len(f.Pages)})
	}
	addGaps(c, fonts.Gaps, func(why string) bool { return why != facts.WhyInvisibleFontUnresolved })
	return c.Decided()
}

// addGaps leaves the rule undecided for each page that may use other fonts, when the reason
// matters to the rule.
func addGaps(c *rules.Check, list []facts.FontGap, matters func(why string) bool) {
	for _, gap := range list {
		if !matters(gap.Why) {
			continue
		}
		message := gaps[gap.Why]
		values := map[string]any{}
		if gap.Cause != "" {
			values["cause"] = gap.Cause
		}
		if gap.Later > 0 {
			message += " The same is true for later pages."
			values["later_pages"] = gap.Later
		}
		c.Undecided(rule.PageTarget(gap.Page), gap.Why, message)
		c.Observed(values)
	}
}
