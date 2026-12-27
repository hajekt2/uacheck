package facts

import "context"

// Summary counts what a reader can navigate by. It names no object of the file, so two
// files that only number their objects differently have the same one.
//
// Elements in a Private element do not count, because their types are not to be
// interpreted (ISO 32000-1, Table 333).
type Summary struct {
	// Tree says whether the document has a structure tree.
	Tree State
	// Why is set when the document may have more elements than were counted: a part of
	// the tree could not be read, or the type of an element is not known.
	Why string

	Headings int
	// HeadingLevels is the number of headings by type. All above H6 are H7+, because a
	// file can use any number of different ones.
	HeadingLevels                 map[string]int
	Tables, Figures, Lists, Links int
	// Outline has the first maxSummaryHeadings headings in document order.
	Outline []Heading

	Bookmarks int
	// BookmarksWhy is set when the document may have more bookmarks than were counted.
	BookmarksWhy string
}

// Heading is one heading in document order.
type Heading struct {
	Type string // after the role map: H, or H1 and up
	Text string // how it starts, like rule.Location.Text
	Page int    // 0 when not known
}

const (
	// maxSummaryHeadings bounds the size of a report. All headings are counted.
	maxSummaryHeadings = 10_000

	// DeepHeadings stands for every numbered heading above H6 in Summary.HeadingLevels.
	DeepHeadings = "H7+"
)

// Summary makes the summary from the tree that the rules used. Only the text of headings
// needs the content of the pages, and that is read once for all who ask. The error is that
// of a stop.
func (d *Document) Summary(ctx context.Context) (Summary, error) {
	return d.summary(ctx, maxSummaryHeadings)
}

func (d *Document) summary(ctx context.Context, limit int) (Summary, error) {
	t, err := d.Tree(ctx)
	if err != nil {
		return Summary{}, err
	}
	s := Summary{Tree: t.State, HeadingLevels: map[string]int{}}
	for _, g := range t.Gaps() {
		// What is missing in a Private element would not count.
		if s.Why == "" && g.Loses && (g.Element == nil || !g.Element.Hidden() && g.Element.Type != "Private") {
			s.Why = g.Reason
		}
	}
	for _, e := range t.Elements {
		if e.Hidden() {
			continue
		}
		if e.TypeUnknown() && s.Why == "" {
			s.Why = e.TypeWhy
		}
		switch {
		case e.IsHeading():
			s.Headings++
			level := e.Type
			if deepHeading(level) {
				level = DeepHeadings
			}
			s.HeadingLevels[level]++
			if len(s.Outline) == limit {
				continue
			}
			p, err := t.located(ctx)
			if err != nil {
				return Summary{}, err
			}
			s.Outline = append(s.Outline, Heading{Type: e.Type, Text: p.start(e.contentStart, e.contentEnd), Page: p.page[e.index]})
		case e.Type == "Table":
			s.Tables++
		case e.Type == "Figure":
			s.Figures++
		case e.Type == "L":
			s.Lists++
		case e.Type == "Link":
			s.Links++
		}
	}
	outline, err := d.Outline(ctx)
	if err != nil {
		return Summary{}, err
	}
	s.Bookmarks = len(outline.Items)
	switch {
	case outline.State == OutlineEntryUnknown:
		s.BookmarksWhy = outline.Why
	case outline.ItemsTruncated:
		s.BookmarksWhy = WhyOutlineItemLimit
	case len(outline.BranchProblems) > 0:
		s.BookmarksWhy = outline.BranchProblems[0].Why
	}
	return s, nil
}
