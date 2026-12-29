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

const (
	// maxPages is the most pages that a message names, and maxPlaces the most places that a
	// finding lists.
	maxPages  = 5
	maxPlaces = 100
)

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
		case !compared:
		case len(groups) == 0:
			c.Pass()
		}
		for _, g := range groups {
			look := "size " + number(g.Size)
			if g.Bold {
				look = "bold, " + look
			}
			message := fmt.Sprintf("This paragraph looks the same as %d headings of this document (%s; %s), such as the %s on page %d, but it is tagged P. A reader who goes from heading to heading misses it.",
				g.Headings, strings.Join(g.Types, ", "), look, g.Like.Element.Type, g.Like.Page)
			values := map[string]any{"font_size": g.Size, "bold": g.Bold, "headings": g.Headings, "heading_types": g.Types}
			if g.Font != "" {
				values["font"] = g.Font
			}
			if err := c.group(ctx, "looks-like-other-headings", message, "paragraph", g.Titles, &g.Like, values); err != nil {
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
		var tooHigh, other []*facts.HeadingText
		for _, h := range list {
			switch {
			case h.Section != nil && h.Level <= h.Section.Level:
				tooHigh = append(tooHigh, h)
			case h.Previous != nil && h.Level != h.Previous.Level:
				other = append(other, h)
			case h.Section != nil || h.Previous != nil:
				c.Pass()
			}
		}
		if len(tooHigh) > 0 {
			h, s := tooHigh[0], tooHigh[0].Section
			message := fmt.Sprintf("The number of this %s says that it belongs to the section of the %s on page %d, but it is not on a lower level. A reader cannot tell that it is a part of that section.", h.Element.Type, s.Element.Type, s.Page)
			if err := c.group(ctx, "subsection-not-lower", message, "heading", placed(tooHigh), &s.PlacedElement, map[string]any{}); err != nil {
				return err
			}
		}
		if len(other) > 0 {
			h, p := other[0], other[0].Previous
			message := fmt.Sprintf("This %s has the number that follows the %s on page %d and looks the same, but has another level.", h.Element.Type, p.Element.Type, p.Page)
			return c.group(ctx, "same-number-other-level", message, "heading", placed(other), &p.PlacedElement, map[string]any{})
		}
		return nil
	})
}

// AreTitles reports headings that are running text or the number of a page.
func AreTitles(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return aboutTexts(ctx, doc, "headings-are-titles", func(c textCheck, list []*facts.HeadingText) error {
		c.unread(list)
		var running, pages []*facts.HeadingText
		for _, h := range list {
			switch {
			case h.Running:
				running = append(running, h)
			case h.PageNumber:
				pages = append(pages, h)
			case h.Known:
				c.Pass()
			}
		}
		if len(running) > 0 {
			h := running[0]
			lines := "one line"
			if h.Lines > 1 {
				lines = fmt.Sprintf("%d lines", h.Lines)
			}
			message := fmt.Sprintf("This %s is no title but running text: it has %d letters in %s and is written in sentences. A screen reader reads all of it in the list of headings.", h.Element.Type, h.Letters, lines)
			if err := c.group(ctx, "running-text-in-heading", message, "heading", placed(running), nil, map[string]any{"letters": h.Letters, "lines": h.Lines}); err != nil {
				return err
			}
		}
		if len(pages) > 0 {
			message := fmt.Sprintf("This %s is the number of the page and no title.", pages[0].Element.Type)
			return c.group(ctx, "page-number-in-heading", message, "heading", placed(pages), nil, map[string]any{})
		}
		return nil
	})
}

type textCheck struct{ *rules.Check }

// aboutTexts runs a rule on the headings with text.
func aboutTexts(ctx context.Context, doc *facts.Document, id string, judge func(textCheck, []*facts.HeadingText) error) (rule.Result, error) {
	started, err := rules.Start(ctx, doc, id, rules.Alone, (*facts.Element).IsHeading)
	if err != nil {
		return rule.Result{}, err
	}
	c := textCheck{started}
	list, err := doc.HeadingTexts(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	if err := judge(c, list); err != nil {
		return rule.Result{}, err
	}
	return c.Done()
}

func placed(list []*facts.HeadingText) (places []facts.PlacedElement) {
	for _, h := range list {
		places = append(places, h.PlacedElement)
	}
	return places
}

// group adds one finding about the first element that also counts the others and says where
// they are. Like is what it is compared with.
func (c textCheck) group(ctx context.Context, code, message, what string, list []facts.PlacedElement, like *facts.PlacedElement, values map[string]any) error {
	others := list[1:]
	if n := len(others); n > 0 {
		if n > 1 {
			what += "s"
		}
		message += fmt.Sprintf(" The same is true for %d more %s, on %s.", n, what, pagesOfAll(others))
	}
	values["elements"] = len(list)
	var places []map[string]any
	for _, p := range others[:min(len(others), maxPlaces)] {
		place, err := placeOf(ctx, p)
		if err != nil {
			return err
		}
		places = append(places, place)
	}
	if places != nil {
		values["more"] = places
	}
	if like != nil {
		place, err := placeOf(ctx, *like)
		if err != nil {
			return err
		}
		values["compared_with"] = place
	}
	c.Warn(textTarget{list[0]}, code, message)
	c.Observed(values)
	return nil
}

// pagesOfAll names the first pages, such as "pages 2, 3 and 5".
func pagesOfAll(list []facts.PlacedElement) string {
	var pages []int
	for _, p := range list {
		pages = append(pages, p.Page)
	}
	slices.Sort(pages)
	pages = slices.Compact(pages)
	if len(pages) == 1 {
		return fmt.Sprintf("page %d", pages[0])
	}
	var names []string
	for _, p := range pages[:min(len(pages), maxPages)] {
		names = append(names, fmt.Sprint(p))
	}
	last := names[len(names)-1]
	if n := len(pages) - maxPages; n > 0 {
		last += fmt.Sprintf(" and %d more", n)
		return "pages " + strings.Join(names[:len(names)-1], ", ") + ", " + last
	}
	return "pages " + strings.Join(names[:len(names)-1], ", ") + " and " + last
}

func placeOf(ctx context.Context, p facts.PlacedElement) (map[string]any, error) {
	l, _, err := p.Element.LocateAlone(ctx)
	place := map[string]any{"page": p.Page}
	if l.StructPath != "" {
		place["struct_path"] = l.StructPath
	}
	return place, err
}

// unread leaves the rule undecided when the text of a heading is not known.
func (c textCheck) unread(list []*facts.HeadingText) {
	var first *facts.HeadingText
	n := 0
	for _, h := range list {
		if !h.Known {
			if n++; first == nil {
				first = h
			}
		}
	}
	if n > 0 {
		c.Undecided(first.Element, "heading-text-unknown", fmt.Sprintf("The text of this heading could not be read, so uacheck did not compare it. The number of such headings is %d.", n))
	}
}
