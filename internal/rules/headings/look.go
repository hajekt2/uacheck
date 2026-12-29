package headings

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// maxPages is the most pages that a message names.
const maxPages = 5

// TitlesTagged reports paragraphs that look exactly like the headings of the document. One
// finding stands for all with the same look.
func TitlesTagged(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return aboutTexts(ctx, doc, "section-titles-tagged-headings", func(c textCheck, list []*facts.HeadingText) error {
		groups, compared, err := doc.UntaggedTitles(ctx)
		if err != nil {
			return err
		}
		switch {
		case !compared && len(list) >= facts.MinSameLook:
			c.unread(list)
		case compared && len(groups) == 0:
			c.Pass()
		}
		for _, g := range groups {
			look := "size " + number(g.Size)
			if g.Bold {
				look = "bold, " + look
			}
			var places []pair
			for _, p := range g.Titles {
				places = append(places, pair{p, &g.Like})
			}
			one := fmt.Sprintf("This paragraph looks the same as %d headings of this document (%s; %s), such as the %s on page %d, but it is tagged P. A reader who goes from heading to heading misses it.",
				g.Headings, strings.Join(g.Types, ", "), look, g.Like.Element.Type, g.Like.Page)
			values := map[string]any{"font_size": g.Size, "bold": g.Bold, "headings": g.Headings, "heading_types": g.Types}
			if g.Font != "" {
				values["font"] = g.Font
			}
			if err := c.group(ctx, c.Warn, "looks-like-other-headings", places, values, one, one+" The same is true for %d more, on %s."); err != nil {
				return err
			}
		}
		return nil
	})
}

// LevelsMatchNumbers compares the levels of headings with the section numbers in their text.
func LevelsMatchNumbers(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return aboutTexts(ctx, doc, "heading-levels-match-numbers", func(c textCheck, list []*facts.HeadingText) error {
		if len(list) > 1 {
			c.unread(list)
		}
		var tooHigh []pair
		for _, h := range list {
			switch {
			case h.Section != nil && h.Level <= h.Section.Level:
				tooHigh = append(tooHigh, pair{h.PlacedElement, &h.Section.PlacedElement})
			case h.Section != nil:
				c.Pass()
			}
		}
		if len(tooHigh) == 0 {
			return nil
		}
		p := tooHigh[0]
		const why = " A reader cannot tell that a part of the section begins."
		one := fmt.Sprintf("The number of this %s says that it is a part of the section of the %s on page %d, but its level is not lower.", p.Element.Type, p.like.Element.Type, p.like.Page)
		many := fmt.Sprintf("This %s and %%d more, on %%s, have numbers that make them parts of a section, but their level is not lower than that of its heading.", p.Element.Type)
		return c.group(ctx, c.Warn, "subsection-not-lower", tooHigh, map[string]any{}, one+why, many+why)
	})
}

// AreTitles asks about headings that look like running text. A real title can be a sentence too,
// so only a person can decide.
func AreTitles(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return aboutTexts(ctx, doc, "headings-are-titles", func(c textCheck, list []*facts.HeadingText) error {
		c.unread(list)
		var running []pair
		values := map[string]any{}
		for _, h := range list {
			switch {
			case h.Running:
				if running == nil {
					values["letters"], values["lines"] = h.Letters, h.Lines
				}
				running = append(running, pair{h.PlacedElement, nil})
			case h.Known:
				c.Pass()
			}
		}
		if running == nil {
			return nil
		}
		one := fmt.Sprintf("Is this a heading? This %s is written in sentences and looks like the running text. If it is not a title, tag it P. A screen reader reads all of it in the list of headings.", running[0].Element.Type)
		return c.group(ctx, c.Ask, "running-text-in-heading", running, values, one, one+" The same question is open for %d more, on %s.")
	})
}

type textCheck struct{ *rules.Check }

// aboutTexts runs a rule on the headings with text.
func aboutTexts(ctx context.Context, doc *facts.Document, id string, judge func(textCheck, []*facts.HeadingText) error) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, id, rules.Alone, (*facts.Element).IsHeading)
	if err != nil {
		return rule.Result{}, err
	}
	list, err := doc.HeadingTexts(ctx)
	if err == nil {
		err = judge(textCheck{c}, list)
	}
	if err != nil {
		return rule.Result{}, err
	}
	return c.Done()
}

// pair is an element and what it is compared with, if anything.
type pair struct {
	facts.PlacedElement
	like *facts.PlacedElement
}

// group adds one finding about the first element that also counts the others and says where
// they are. Add is Warn or Ask. The message is one, or many with their number and pages.
func (c textCheck) group(ctx context.Context, add func(rule.Target, string, string), code string, list []pair, values map[string]any, one, many string) error {
	first, others := list[0], list[1:]
	message := one
	if len(others) > 0 {
		message = fmt.Sprintf(many, len(others), pagesOfAll(others))
		var more []map[string]any
		for _, p := range others[:min(len(others), facts.MaxPlaces-1)] {
			place, err := placeOf(ctx, &p.PlacedElement)
			if err == nil && p.like != nil {
				place["compared_with"], err = placeOf(ctx, p.like)
			}
			if err != nil {
				return err
			}
			more = append(more, place)
		}
		values["more"] = more
	}
	values["elements"] = len(list)
	if first.like != nil {
		place, err := placeOf(ctx, first.like)
		if err != nil {
			return err
		}
		values["compared_with"] = place
	}
	add(textTarget{first.PlacedElement}, code, message)
	c.Observed(values)
	return nil
}

// pagesOfAll names the first pages, such as "pages 2, 3".
func pagesOfAll(list []pair) string {
	var pages []int
	for _, p := range list {
		pages = append(pages, p.Page)
	}
	slices.Sort(pages)
	pages = slices.Compact(pages)
	names := strings.Trim(strings.ReplaceAll(fmt.Sprint(pages[:min(len(pages), maxPages)]), " ", ", "), "[]")
	if n := len(pages) - maxPages; n > 0 {
		names += fmt.Sprintf(" and %d more", n)
	}
	if len(pages) == 1 {
		return "page " + names
	}
	return "pages " + names
}

func placeOf(ctx context.Context, p *facts.PlacedElement) (map[string]any, error) {
	l, _, err := p.Element.LocateAlone(ctx)
	place := map[string]any{"page": p.Page}
	if l.StructPath != "" {
		place["struct_path"] = l.StructPath
	}
	return place, err
}

// unread leaves the rule undecided when the text of a heading is not known.
func (c textCheck) unread(list []*facts.HeadingText) {
	unknown := slices.DeleteFunc(slices.Clone(list), func(h *facts.HeadingText) bool { return h.Known })
	if len(unknown) > 0 {
		c.Undecided(unknown[0].Element, "heading-text-unknown", fmt.Sprintf("The text of this heading could not be read, so uacheck did not compare it. The number of such headings is %d.", len(unknown)))
	}
}
