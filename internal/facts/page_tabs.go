package facts

import (
	"cmp"
	"context"

	"ua1.dev/uacheck/internal/pdf"
)

// PageTabOrders holds the per-page annotation presence and Tabs entries of a
// document (ISO 32000-1, Table 30; ISO 14289-1, 7.18.3), together with whether
// the page tree itself was incomplete or unreadable.
type PageTabOrders struct {
	Pages              []PageTabOrder
	PageTreeIncomplete bool
}

// PageTabOrder holds what one page dictionary says about its annotations and
// its own Tabs entry (ISO 32000-1, Table 30; ISO 14289-1, 7.18.3). Tabs is not
// inheritable.
type PageTabOrder struct {
	// Page is 1-based.
	Page int
	// HasAnnots is Present when the page has at least one annotation dictionary,
	// Absent when Annots is absent, empty, or contains only null entries, and
	// Unknown when the page dictionary, Annots, or entries of Annots could not be
	// read without finding an annotation dictionary.
	HasAnnots State
	AnnotsWhy string
	// Tabs is read only when HasAnnots is Present. Present means a readable PDF
	// name (stored in TabsName when len <= maxName, otherwise TabsOverlong is
	// true and TabsName is empty); Absent means missing, null, or a provably
	// undefined reference; Unknown means unreadable (reason in TabsWhy).
	Tabs         State
	TabsName     string
	TabsOverlong bool
	TabsWhy      string
}

// WhyPageTreeCount, WhyPageTreeEntry and WhyPageTreeLeafKids are the reasons of
// PageTreeProblem beside those of a value that could not be read.
const (
	WhyPageTreeCount    = "count-mismatch"
	WhyPageTreeEntry    = "entry-missing"
	WhyPageTreeLeafKids = "page-has-kids"
)

// PageTreeIncomplete reports whether the document's page tree is incomplete,
// ambiguous, or could not be read cleanly. See PageTreeProblem.
func (d *Document) PageTreeIncomplete(ctx context.Context) (bool, error) {
	why, err := d.PageTreeProblem(ctx)
	return why != "", err
}

// PageTreeProblem says why the document's page tree is incomplete, ambiguous, or
// could not be read cleanly (ISO 32000-1, 7.7.3). It verifies Catalog /Pages,
// every /Pages node's /Type, /Count (matching len(Pages) at root) and /Kids (every
// kid resolving to a visited Page/Pages ref without duplicate keys), and every
// page leaf's /Type and absence of /Kids. The reason of the first problem is
// returned, and nothing for a sound tree. WhyUnreadable and WhyMissing mean that
// an object could not be read; every other reason is a mistake in the file. The
// result is cached on first successful check. The error is that of a stop.
func (d *Document) PageTreeProblem(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if d == nil || d.PDF == nil {
		return WhyUnreadable, nil
	}
	if d.pageTreeChecked {
		return d.pageTreeProblem, nil
	}
	src := &source{ctx: ctx, doc: d.PDF}
	why := pageTreeProblem(src, d.PDF)
	if err := src.stopped(); err != nil {
		return "", err
	}
	d.pageTreeChecked, d.pageTreeProblem = true, why
	return why, nil
}

// entryProblem is the reason for a required entry that cannot be used.
func entryProblem(v value, why string) string {
	switch {
	case why != "":
		return why
	case v.Kind == "":
		return WhyPageTreeEntry
	}
	return ""
}

func pageTreeProblem(src *source, doc *pdf.Document) string {
	if doc.PageCountMismatch {
		return WhyPageTreeCount
	}
	if doc.CatalogRef == nil {
		return WhyUnreadable
	}
	cat, why := src.resolve(reference(*doc.CatalogRef), "dictionary")
	if why = entryProblem(cat, why); why != "" {
		return why
	}
	pages, why := src.get(src.newDict(cat), "Pages", "dictionary")
	if why = entryProblem(pages, why); why != "" {
		return why
	}
	if pages.ref == nil {
		return WhyWrongType
	}
	rootRef := *pages.ref
	visited := make(map[pdf.Ref]bool, len(doc.Pages)+len(doc.PageNodes))
	for _, ref := range doc.PageNodes {
		visited[ref] = true
	}
	for _, page := range doc.Pages {
		visited[page.ObjectRef] = true
	}
	if !visited[rootRef] {
		return WhyUnreadable
	}
	for _, ref := range doc.PageNodes {
		if src.stopped() != nil {
			return ""
		}
		v, why := src.resolve(reference(ref), "dictionary")
		if why = entryProblem(v, why); why != "" {
			return why
		}
		nd := src.newDict(v)
		typ, why := src.get(nd, "Type", "name")
		if why = entryProblem(typ, why); why != "" {
			return why
		}
		if typ.Name != "Pages" {
			return WhyWrongType
		}
		cnt, why := src.get(nd, "Count", "integer")
		if why = entryProblem(cnt, why); why != "" {
			return why
		}
		if cnt.Integer == nil || ref == rootRef && *cnt.Integer != int64(len(doc.Pages)) {
			return WhyPageTreeCount
		}
		kids, why := src.get(nd, "Kids", "array")
		if why = entryProblem(kids, why); why != "" {
			return why
		}
		for _, raw := range kids.Array {
			if src.stopped() != nil {
				return ""
			}
			kid, why := src.resolve(raw, "dictionary")
			if why = entryProblem(kid, why); why != "" {
				return why
			}
			if kid.ref == nil {
				return WhyWrongType
			}
			if !visited[*kid.ref] {
				return WhyUnreadable
			}
		}
	}
	for _, page := range doc.Pages {
		if src.stopped() != nil {
			return ""
		}
		v, why := src.resolve(reference(page.ObjectRef), "dictionary")
		if why = entryProblem(v, why); why != "" {
			return why
		}
		pd := src.newDict(v)
		typ, why := src.get(pd, "Type", "name")
		if why = entryProblem(typ, why); why != "" {
			return why
		}
		if typ.Name != "Page" {
			return WhyWrongType
		}
		kids, why := src.get(pd, "Kids")
		if why != "" {
			return why
		}
		if kids.Kind != "" {
			return WhyPageTreeLeafKids
		}
	}
	return ""
}

// PageTabOrders reads the annotation presence and own Tabs entry of each page
// in document order. The result is cached on first successful read. The error
// is that of a stop.
func (d *Document) PageTabOrders(ctx context.Context) (*PageTabOrders, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil || d.PDF == nil {
		return &PageTabOrders{PageTreeIncomplete: true}, nil
	}
	if d.pageTabOrders != nil {
		return d.pageTabOrders, nil
	}
	incomplete, err := d.PageTreeIncomplete(ctx)
	if err != nil {
		return nil, err
	}
	src := &source{ctx: ctx, doc: d.PDF}
	list := make([]PageTabOrder, 0, len(d.PDF.Pages))
	nodes := 0
	for i, page := range d.PDF.Pages {
		if err := src.stopped(); err != nil {
			return nil, err
		}
		p := PageTabOrder{Page: i + 1}
		pageVal, pageWhy := src.resolve(reference(page.ObjectRef), "dictionary")
		switch {
		case pageWhy != "":
			p.HasAnnots, p.AnnotsWhy = Unknown, pageWhy
		case pageVal.Kind == "":
			p.HasAnnots, p.AnnotsWhy = Unknown, WhyMissing
		default:
			pd := src.newDict(pageVal)
			annots, annotsWhy := src.get(pd, "Annots", "array")
			switch {
			case annotsWhy != "":
				p.HasAnnots, p.AnnotsWhy = Unknown, annotsWhy
			case annots.Kind == "" || len(annots.Array) == 0:
				p.HasAnnots = Absent
			default:
				found, firstWhy := false, ""
				for _, raw := range annots.Array {
					if src.stopped() != nil {
						break
					}
					if nodes++; nodes > maxNodes {
						firstWhy = cmp.Or(firstWhy, WhyNodeLimit)
						break
					}
					v, reason := src.resolve(raw, "dictionary")
					if v.Kind == "dictionary" {
						found = true
						break
					}
					if reason != "" {
						firstWhy = cmp.Or(firstWhy, reason)
					}
				}
				switch {
				case found:
					p.HasAnnots = Present
				case firstWhy != "":
					p.HasAnnots, p.AnnotsWhy = Unknown, firstWhy
				default:
					p.HasAnnots = Absent
				}
			}
			if p.HasAnnots == Present {
				tabs, tabsWhy := src.get(pd, "Tabs", "name")
				switch {
				case tabsWhy != "":
					p.Tabs, p.TabsWhy = Unknown, tabsWhy
				case tabs.Kind == "":
					p.Tabs = Absent
				case len(tabs.Name) > maxName:
					p.Tabs, p.TabsOverlong = Present, true
				default:
					p.Tabs, p.TabsName = Present, tabs.Name
				}
			}
		}
		list = append(list, p)
	}
	if err := src.stopped(); err != nil {
		return nil, err
	}
	res := &PageTabOrders{Pages: list, PageTreeIncomplete: incomplete}
	d.pageTabOrders = res
	return res, nil
}
