package pdf

import "slices"

// maxKeptPages is for how many pages a document keeps the content for another reader.
const maxKeptPages = 16

// keptContent is what a read of all pages had found when it came to their end. The syntax
// report and the readers of texts and geometry all start with that read. Only one that no
// limit stopped is kept.
type keptContent struct {
	limits      ContentLimits
	facts       ContentFacts // without the links, which depend on the structure
	fonts       FontFacts
	problems    [2][]GraphDiagnostic // of the content and the font reader
	events      int
	nodes       [2]int
	copied      int64
	diagnostics int
	cost        readCost
}

// keepable reports whether the read is one that others repeat. A stream that was refused
// can cost another reader more or less.
func (c *contentReader) keepable(pages []Page) bool {
	same := func(a, b Page) bool { return a.Index == b.Index && a.ObjectRef == b.ObjectRef }
	return !c.trace && !c.fontsOnly && len(pages) > 0 && len(pages) <= maxKeptPages &&
		slices.EqualFunc(pages, c.g.w.doc.Pages, same) && len(c.g.w.work.steps.refused) == 0
}

// keepContent keeps what the read of all pages found.
func (c *contentReader) keepContent(cost readCost) {
	fg := c.fonts.g
	if c.g.w.ctx.Err() != nil || c.g.err != nil || fg.err != nil || c.g.w.work.stopped != nil || len(c.g.w.work.steps.refused) > 0 {
		return
	}
	k := &keptContent{limits: c.limits, facts: *c.f, fonts: *c.fonts.f, events: c.events, nodes: [2]int{c.g.w.nodes, fg.w.nodes}, copied: c.g.copiedBytes, diagnostics: c.g.w.work.diagnostics, cost: cost}
	k.problems = [2][]GraphDiagnostic{slices.Clip(c.g.facts.Diagnostics), slices.Clip(fg.facts.Diagnostics)}
	k.fonts.Resources = slices.Clone(k.fonts.Resources) // the end of the read completes them
	k.fonts.Diagnostics = slices.Clip(k.fonts.Diagnostics)
	k.facts.Diagnostics = slices.Clip(k.facts.Diagnostics)
	c.g.w.doc.content = k
}

// takeContent continues after what another reader found, and pays for it. It reports false
// when the pages have to be read.
func (c *contentReader) takeContent() bool {
	k := c.g.w.doc.content
	// The font reader pays its nodes together with those before the first page.
	if k == nil || k.limits != c.limits || c.g.err != nil || !c.g.w.pay(k.cost) {
		return false
	}
	c.g.w.doc.content = nil // there is no third reader
	facts, fonts := k.facts, k.fonts
	*c.f, c.fonts.f = facts, &fonts
	c.f.Fonts = &fonts
	c.events, c.g.copiedBytes, c.g.w.work.diagnostics = k.events, k.copied, k.diagnostics
	c.g.w.nodes, c.fonts.g.w.nodes = k.nodes[0], k.nodes[1]
	c.g.facts.Diagnostics, c.fonts.g.facts.Diagnostics = k.problems[0], k.problems[1]
	return true
}
