package inspect

import (
	"cmp"
	"fmt"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

func (b *builder) showFonts() error {
	b.out.Fonts = []Font{}
	fonts, err := b.doc.Fonts(b.ctx)
	if err != nil {
		return err
	}
	for _, f := range fonts.List {
		if b.request.Page != 0 && !slices.Contains(f.UsedOn, b.request.Page) {
			continue
		}
		b.out.Total++
		if b.full() {
			b.out.Truncated = true
			continue
		}
		one, err := b.font(f)
		if err != nil {
			return err
		}
		if ok, err := b.admit(one); err != nil {
			return err
		} else if ok {
			b.out.Fonts = append(b.out.Fonts, one)
		}
	}
	b.out.Shown = len(b.out.Fonts)
	for _, g := range fonts.Gaps {
		if b.request.Page != 0 && (b.request.Page < g.Page || b.request.Page > g.Page+g.Later) {
			continue
		}
		gap := gapOf("fonts", g.Why)
		if gap.Page = g.Page; g.Later > 0 {
			gap.Count = g.Later + 1 // pages
		}
		b.gap(gap)
	}
	return nil
}

func (b *builder) font(f *facts.Font) (Font, error) {
	encoding, unicode, err := b.doc.FontEntries(b.ctx, f)
	if err != nil {
		return Font{}, err
	}
	texts, err := b.doc.TextMaps(b.ctx)
	if err != nil {
		return Font{}, err
	}
	seen := ObservedFont{BaseFont: name(f.Name()), Subtype: name(f.Subtype), Object: f.Object(), Embedded: yesNo(f.Program), EmbeddedWhy: f.Why,
		Encoding: FontEncoding{Kind: kindOf(encoding.RawEntry), Why: encoding.Why, Object: encoding.Object, Differences: encoding.Differences == facts.Present,
			Name: name(cmp.Or(encoding.Name, encoding.Base.Name, encoding.CMapName.Name))},
		ToUnicode: ToUnicode{Kind: kindOf(unicode.RawEntry), Why: unicode.Why, Name: name(unicode.Name), Object: unicode.Object},
	}
	if f.Subtype != "Type0" {
		seen.Symbolic = yesNo(f.Symbolic)
	}
	if cid := f.CIDFont(); cid != nil && cid.State == facts.Present {
		seen.Descendant = &Descendant{Subtype: name(cid.Subtype.Name), Object: cid.Object}
		if info := cid.SystemInfo; info.Registry.Kind == "string" && info.Ordering.Kind == "string" {
			seen.Descendant.Collection, _ = cut(rule.EscapeName(string(info.Registry.Bytes)+"-"+string(info.Ordering.Bytes)), maxString)
		}
	}
	read := InterpretedFont{Used: yesNo(f.Used), Visible: yesNo(f.Rendered), Pages: f.UsedOn[:min(len(f.UsedOn), maxPages)], PageCount: len(f.UsedOn)}
	var gaps gapList
	if f.Program == facts.Unknown {
		gaps.add("font-program", f.Why)
	}
	if text := texts[f]; text != nil {
		b.codes(&read, f, text)
		if text.Unread.Used != facts.Absent {
			gaps.add("codes", text.UnreadWhy)
		}
		if text.MapWhy != "" {
			gaps.add("to_unicode", text.MapWhy)
		}
	} else if f.Used != facts.Absent {
		gaps.add("codes", facts.WhyUnreadable)
	}
	return Font{Observed: seen, Interpreted: read, Unavailable: gaps}, nil
}

func kindOf(e facts.RawEntry) string {
	switch {
	case e.Why != "":
		return "unknown"
	case e.Kind == "":
		return "missing"
	}
	return e.Kind
}

// What can be wrong with character codes, the most serious first.
var problems = []struct{ name, message string }{
	{"unmapped", "These codes have no character: they are in no ToUnicode CMap, and the encoding tells none."},
	{"replacement-character", "The ToUnicode CMap has U+FFFD for these codes, which stands for a character that is not known."},
	{"no-character", "The ToUnicode CMap has a value for these codes that is no character, such as U+0000 or U+FEFF."},
	{"private-use", "The ToUnicode CMap has private use characters for these codes. Only who made the font knows what they mean."},
	{"outside-codespace", "The ToUnicode CMap has these codes, but none of its codespace ranges has them. The two contradict each other."},
	{"unknown", "uacheck does not know whether these codes have a character."},
}

func (b *builder) codes(out *InterpretedFont, f *facts.Font, text *facts.TextMap) {
	found := make([]CodeProblem, len(problems))
	note := func(problem string, c facts.TextCode, why string) {
		i := slices.IndexFunc(problems, func(p struct{ name, message string }) bool { return p.name == problem })
		p := &found[i]
		if p.Count++; p.Count == 1 || c.Page < p.FirstPage {
			p.FirstPage = c.Page
		}
		p.Problem, p.Message, p.Why = problem, problems[i].message, cmp.Or(p.Why, why)
		if b.request.NoText { // with the encoding, codes spell the text
			p.Omitted = omittedNoText
		} else if len(p.Codes) < maxCodes {
			p.Codes = append(p.Codes, fmt.Sprintf("0x%0*x", 2*int(c.Width), c.Value))
		}
	}
	out.Codes = len(text.Codes)
	for _, c := range text.Codes {
		switch {
		case c.Mapped == facts.Present:
			out.ByToUnicode++
			switch c.Use {
			case facts.PrivateUnicode:
				note("private-use", c, "")
			case facts.ReplacementUnicode:
				note("replacement-character", c, "")
			case facts.NoCharacter:
				note("no-character", c, "")
			}
		case c.Decoded == facts.Present:
			out.ByEncoding++
		case c.Outside:
			note("outside-codespace", c, "")
		case text.Map == facts.CMapUnknown || c.Mapped == facts.Unknown:
			note("unknown", c, text.MapWhy)
		case c.Decoded == facts.Unknown:
			note("unknown", c, c.DecodedWhy)
		case text.Collection == facts.Present:
			note("unknown", c, "collection-map-not-available")
		case f.Subtype == "Type0" && text.CollectionWhy != "":
			note("unknown", c, text.CollectionWhy)
		default:
			note("unmapped", c, "")
		}
	}
	for _, p := range found {
		if p.Count > 0 {
			out.Problems = append(out.Problems, p)
		}
	}
}
