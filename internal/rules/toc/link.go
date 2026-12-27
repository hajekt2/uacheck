package toc

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// OneLink is advice. The standard does not ask for links in a table of contents. But
// without one a reader cannot jump to what the entry names, and with several has to pass
// through all of them to get to the next entry.
func OneLink(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "toc-entry-contains-one-link", rules.Alone, rules.OfType("TOCI"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		links, twice, known := countLinks(e)
		switch {
		case links > 1:
			c.Warn(e, "several-links", "This entry (TOCI) has more than one Link in it.")
		case twice:
			c.Undecided(e, "link-listed-twice", "This entry lists the same Link more than once, so uacheck does not know whether it has a second one.")
		case !known:
			c.Undecided(e, "links-unknown", "uacheck does not know everything that is in this entry, so it does not know how many Link elements it has.")
		case links == 0:
			c.Warn(e, "no-link", "This entry (TOCI) has no Link element in it.")
		default:
			c.Pass()
		}
	}
	return c.Done()
}

// countLinks counts the links at any depth in an entry. Those in an entry or a table of
// contents in it belong to the entries there, so no element is counted for two entries.
// Private elements are not to be interpreted (ISO 32000-1, Table 333). Twice says that a
// link is listed more than once. Known says that there is no other.
func countLinks(e *facts.Element) (n int, twice, known bool) {
	known = e.HasEveryChild()
	for _, kid := range e.Children {
		switch {
		case kid.TypeUnknown():
			known = false
			continue
		case kid.Type == "TOC", kid.Type == "TOCI", kid.Type == "Private":
			continue
		}
		inside, again, all := countLinks(kid)
		if kid.Type == "Link" {
			inside++
		}
		n += inside
		twice = twice || again || inside > 0 && kid.ListedTwice()
		known = known && all
	}
	return n, twice, known
}
