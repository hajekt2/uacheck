package facts

import (
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

// A drawing that several pages share is read for one of them, with the steps for the fonts.
// What is replaced in it can differ on another page, which matters to the codes of its text
// and to nothing else. Such pages are read again after everything else, with steps of their
// own, and the reads note codes only: no fonts, pages, gaps or drawings. So the reads for
// all other font rules are the same, in the same order, whatever the tree says. When these
// steps end, the codes of the fonts in such a drawing may be replaced or not.

// maxElsewhereSteps bounds these reads for one document.
const maxElsewhereSteps = 16 << 20

// sharedDrawing is a drawing that was read for the first of its pages, for all of them.
type sharedDrawing struct {
	pages []int // all that have it, the one that was read first
	// streams are the drawing, first, and the forms and glyphs in it, each once.
	streams    []pdf.Ref
	fonts      []*Font // that it shows text with
	appearance bool    // an annotation draws it, else it may not be painted
	missed     int     // the first page that there were no steps left to read, or 0
}

func (d *sharedDrawing) miss(page int) {
	if d.missed == 0 || page < d.missed {
		d.missed = page
	}
}

func (r *fontReader) noteShared(contexts []pdf.ContentContext, uses []use, pages []int) {
	d := sharedDrawing{pages: slices.Clone(pages), appearance: r.notes.Appearances}
	seen := map[pdf.Ref]bool{}
	for i := range contexts {
		if form := contexts[i].Form; form != nil && !seen[*form] {
			seen[*form] = true
			d.streams = append(d.streams, *form)
		}
	}
	listed := map[*Font]bool{}
	for _, u := range uses {
		if u.font != nil && !listed[u.font] {
			listed[u.font] = true
			d.fonts = append(d.fonts, u.font)
		}
	}
	r.shared = append(r.shared, d)
}

// elsewhere returns the pages of a drawing, in their order, where text in it may be plain
// although it is not on the first one. Two pages for which the tree says nothing of its own
// about any of its streams, and the same about the drawing as a whole, are alike. None
// follows one where the drawing is plain like that, as it shows all there is to find. Missed
// is a page that the steps do not suffice for, or 0.
func (r *fontReader) elsewhere(d *sharedDrawing, steps *pdf.ContentSteps) (pages []int, missed int) {
	look := func(page int) (answer pdf.TextReplacement, own, ok bool) {
		if steps.Left -= 1 + len(d.streams); steps.Left < 0 {
			steps.Left = 0
			return pdf.ReplacementUnknown, false, false
		}
		own = slices.ContainsFunc(d.streams, func(s pdf.Ref) bool {
			// A form in the drawing can be an appearance of its own on the page.
			_, drawn := r.replaced.appearances[passageKey{page, s, wholeObject}]
			return r.replaced.uneven[drawnOn{page, s}] || d.appearance && drawn && s != d.streams[0]
		})
		return r.replaced.whole(page, d.streams[0], d.appearance), own, true
	}
	first, rest := d.pages[0], slices.Sorted(slices.Values(d.pages[1:]))
	answer, own, ok := look(first)
	if !ok {
		return nil, rest[0]
	}
	if answer == pdf.NotReplaced && !own {
		return nil, 0
	}
	var seen [pdf.Replaced + 1]bool
	seen[answer] = !own
	for _, page := range rest {
		answer, own, ok := look(page)
		switch {
		case !ok:
			return pages, page
		case answer == pdf.Replaced || !own && seen[answer]: // nothing in it is new
			continue
		}
		pages = append(pages, page)
		if !own {
			if seen[answer] = true; answer == pdf.NotReplaced {
				break
			}
		}
	}
	return pages, 0
}

// readElsewhere reads the shared drawings again where they can differ.
func (r *fontReader) readElsewhere(steps int) error {
	left := pdf.ContentSteps{Left: steps}
	for _, appearance := range []bool{true, false} {
		streams, wanted := map[pdf.Ref][]pdf.Ref{}, map[pdf.Ref][]*sharedDrawing{}
		for i := range r.shared {
			d := &r.shared[i]
			if d.appearance != appearance {
				continue
			}
			pages, page := r.elsewhere(d, &left)
			if page != 0 {
				d.miss(page)
			}
			for _, page := range pages {
				ref := r.doc.Pages[page-1].ObjectRef
				streams[ref], wanted[ref] = append(streams[ref], d.streams[0]), append(wanted[ref], d)
			}
		}
		if len(streams) == 0 {
			continue
		}
		unread := func(pages []pdf.Page) {
			for _, p := range pages {
				for _, d := range wanted[p.ObjectRef] {
					d.miss(r.pages[p.ObjectRef])
				}
			}
		}
		r.notes.Appearances = appearance
		pages := slices.DeleteFunc(slices.Clone(r.doc.Pages), func(p pdf.Page) bool { return streams[p.ObjectRef] == nil })
		rest, err := inBatches(pages, &left, func(pages []pdf.Page) (*pdf.ContentFacts, error) {
			return r.doc.PageFonts(r.ctx, pages, streams, &left, &r.notes)
		}, func(pages []pdf.Page, content *pdf.ContentFacts, early bool) {
			r.noteText(content, painting(appearance))
			if early {
				unread(pages)
			}
		})
		if err != nil {
			return err
		}
		unread(rest)
	}
	r.notes.Appearances = false
	// After all reads, so that every code is noted that these add.
	r.leaveMissedOpen()
	return r.stopped()
}

// leaveMissedOpen goes through the codes of a font once, whatever the number of drawings and
// pages that were missed, as only the first of these pages is noted.
func (r *fontReader) leaveMissedOpen() {
	first := map[*pdf.ShownText]int{}
	for i := range r.shared {
		d := &r.shared[i]
		if d.missed == 0 {
			continue
		}
		for _, f := range d.fonts {
			shown := &f.shown.perhaps
			if d.appearance {
				shown = &f.shown.certain
			}
			if page := first[shown]; page == 0 || d.missed < page {
				first[shown] = d.missed
			}
		}
	}
	for shown, page := range first {
		leaveOpen(shown, page)
	}
}

func painting(appearance bool) State {
	if appearance {
		return Present
	}
	return Unknown
}

// leaveOpen notes that any of the text may stand on a page where it is not known to be
// replaced. What is known to be plain somewhere stays so.
func leaveOpen(shown *pdf.ShownText, page int) {
	for code, pages := range shown.Codes {
		pages.Add(pdf.ReplacementUnknown, page)
		shown.Codes[code] = pages
	}
	if shown.Unread != (pdf.FirstPages{}) {
		shown.Unread.Add(pdf.ReplacementUnknown, page)
	}
}
