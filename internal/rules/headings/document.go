package headings

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// Present warns about a document without headings. Many readers with a screen reader
// jump from heading to heading to find what they need. It also asks about paragraphs that
// look like headings. These questions never change the outcome or the counts.
func Present(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	result, err := anyHeading(ctx, doc)
	if err != nil {
		return result, err
	}
	paragraphs, more, err := doc.HeadingLike(ctx)
	if err != nil {
		return result, err
	}
	for _, p := range paragraphs {
		result.Findings = append(result.Findings, rule.Finding{
			Outcome: rule.OutcomeReview, Code: "looks-like-heading", Message: question(p), Facts: evidence(p), Target: textTarget{facts.PlacedElement{Element: p.Element, Page: p.Page, Box: p.Box}},
		})
	}
	if more > 0 {
		result.Drop(rule.OutcomeReview, more)
	}
	return result, nil
}

func anyHeading(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "headings-present", rules.Alone, (*facts.Element).IsHeading)
	if err != nil {
		return rule.Result{}, err
	}
	if len(c.Elements) > 0 {
		c.Pass()
		return c.Decided()
	}
	// Without a doubt, "nothing to judge" means that there certainly is no heading.
	result, err := c.Done()
	if err != nil || result.Outcome != rule.OutcomeNotApplicable {
		return result, err
	}
	c.Warn(rule.DocumentTarget(), "no-headings", "The document has no heading element.")
	return c.Decided()
}

// A shorter document, or one with fewer headings, is easy to get around without
// bookmarks.
const (
	bookmarkPages    = 4
	bookmarkHeadings = 2
)

// Bookmarks checks that a long document with several headings also has bookmarks.
// A viewer shows them beside the page, so everybody can see and use the outline of
// the document, also without a screen reader.
func Bookmarks(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "outline-present-headings", rules.Alone, (*facts.Element).IsHeading)
	if err != nil {
		return rule.Result{}, err
	}
	bookmarks, err := doc.Bookmarks(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	if bookmarks == facts.Present { // however short the document is
		c.Pass()
		return c.Decided()
	}
	long := len(doc.PDF.Pages) >= bookmarkPages
	if !long {
		all, err := doc.AllPagesRead(ctx)
		if err != nil {
			return rule.Result{}, err
		}
		if all {
			return c.Decided()
		}
	}
	// Done leaves it undecided when a heading may be missing from the count.
	if len(c.Elements) < bookmarkHeadings {
		return c.Done()
	}
	switch {
	case !long:
		c.Undecided(rule.DocumentTarget(), "page-count-unknown", "The document has several headings, but uacheck could not read how many pages it has.")
	case bookmarks == facts.Unknown:
		c.Undecided(rule.DocumentTarget(), "bookmarks-unreadable", "The document has headings, but its bookmarks could not be read.")
	default:
		c.Fail(rule.DocumentTarget(), "bookmarks-missing", "The document has at least four pages and two headings but no bookmarks.")
	}
	return c.Decided()
}
