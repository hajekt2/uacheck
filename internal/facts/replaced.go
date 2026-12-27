package facts

import (
	"slices"
	"strings"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/pdf"
)

// claim is a form, with wholeObject, or marked content in one, that an element has.
type claim struct {
	stream  pdf.Ref
	mcid    int
	element pdf.Ref
}

// replacedText finds the content that an ActualText replaces (ISO 32000-1, 14.9.4): that of
// a structure element, for everything in it, or that of a marked-content sequence with the
// tag Span. It replaces nothing else, also not what follows in the same text object.
type replacedText struct {
	*source
	// parts has the answer for marked content and for whole XObjects that the structure
	// tree names, and appearances for the streams that draw an annotation on a page, only for
	// that drawing. Both are nil when neither the tree nor the parent tree has an ActualText.
	parts, appearances map[passageKey]pdf.TextReplacement
	elements           []pdf.TextReplacement // by their index
	// claimed has the forms, and the marked content in them, that an element has on pages
	// that are known. The value is false when one of those is not, or has two answers.
	claimed map[claim]bool
	// uneven has the forms and XObjects that the tree says something of its own about on a
	// page, about the whole of them or content in them.
	uneven map[drawnOn]bool
	// unnamed is the answer for what the tree does not name. It may lack elements.
	unnamed pdf.TextReplacement
	parents *parentTree
}

func newReplacedText(s *source, tree *Tree) *replacedText {
	r := &replacedText{source: s, unnamed: pdf.NotReplaced}
	elements, some := replacedElements(tree)
	r.parents = readParentTree(s, tree, elements)
	if tree.openReference || slices.ContainsFunc(tree.Gaps(), func(g *Gap) bool { return g.Loses || g.Element != nil && elements[g.Element.index] != pdf.NotReplaced }) {
		r.unnamed = pdf.ReplacementUnknown
	}
	if !some && !r.parents.any() {
		return r
	}
	r.parts, r.appearances, r.elements = map[passageKey]pdf.TextReplacement{}, map[passageKey]pdf.TextReplacement{}, elements
	for _, c := range tree.contents {
		if c.Page == 0 && elements[c.element.index] != pdf.NotReplaced {
			r.unnamed = pdf.ReplacementUnknown
		}
		if c.Kind == MarkedContent || c.Kind == XObject {
			agree(r.parts, c.passageKey(), elements[c.element.index])
		}
	}
	r.claimed = map[claim]bool{}
	for _, c := range tree.contents {
		if (c.Kind != MarkedContent && c.Kind != XObject) || c.element.Ref == nil {
			continue
		}
		key := c.passageKey()
		if key.stream == (pdf.Ref{}) {
			continue
		}
		its := claim{key.stream, key.mcid, *c.element.Ref}
		if before, found := r.claimed[its]; !found || before {
			r.claimed[its] = key.page != 0 && r.parts[key] == elements[c.element.index]
		}
	}
	r.uneven = map[drawnOn]bool{}
	for key, answer := range r.parts {
		if key.stream != (pdf.Ref{}) && answer != r.unnamed {
			r.uneven[drawnOn{key.page, key.stream}] = true
		}
	}
	return r
}

// replacedElements has an answer for each element, by its index, and says whether one of
// them has an ActualText or may have one.
func replacedElements(tree *Tree) (elements []pdf.TextReplacement, some bool) {
	elements = make([]pdf.TextReplacement, len(tree.Elements))
	for i, e := range tree.Elements { // a parent comes first
		elements[i] = replaces(e.ActualText)
		some = some || elements[i] != pdf.NotReplaced
		if elements[i] == pdf.NotReplaced && e.again { // the other place may have one
			elements[i] = pdf.ReplacementUnknown
		}
		if e.Parent != nil {
			elements[i] = elements[i].Within(elements[e.Parent.index])
		}
	}
	return elements, some
}

// annotation says whether an ActualText replaces what the appearance of an annotation shows.
// The elements that list it and ParentTree are about the same annotation.
func (r *replacedText) annotation(a *Annot) pdf.TextReplacement {
	if r.parts == nil || len(a.Appearance) == 0 {
		return r.unnamed
	}
	answer, some := r.unnamed, false
	join := func(more pdf.TextReplacement) {
		if some && more != answer {
			more = pdf.ReplacementUnknown
		}
		answer, some = more, true
	}
	if a.Listed != Present {
		join(r.unnamed)
	}
	for _, e := range a.Elements {
		join(r.elements[e.index])
	}
	if a.ref == nil {
		return answer
	}
	return r.parents.annotation(*a.ref, a.Elements, answer)
}

// drawn notes that a page draws a stream as the appearance of an annotation. Each annotation
// draws it anew: a replacement for one says nothing about another.
func (r *replacedText) drawn(page int, stream pdf.Ref, answer pdf.TextReplacement) {
	if r.appearances == nil {
		return
	}
	key := passageKey{page, stream, wholeObject}
	if before, known := r.appearances[key]; !known || leaves(answer) < leaves(before) {
		r.appearances[key] = answer
	}
}

// linkedOpen says whether ParentTree leaves it open that an ActualText replaces content for
// which the K entries give none. A form has one way back through ParentTree, but an element has
// it page by page (ISO 32000-1, 14.7.4.3, Table 325). A link to an element that has this form,
// or this content in it, on a page of its own is about that page. The content of a page itself
// is never claimed like that.
func (r *replacedText) linkedOpen(owner pdf.Ref, entry string, mcid int) bool {
	if !r.parents.mayReplace(owner, entry, mcid) {
		return false
	}
	element, found := r.parents.only(owner, entry, mcid)
	return !found || !r.claimed[claim{owner, mcid, element}]
}

// leaves orders the answers by what they leave of a failure: a proven one, a possible one
// and none.
func leaves(r pdf.TextReplacement) int {
	switch r {
	case pdf.NotReplaced:
		return 0
	case pdf.ReplacementUnknown:
		return 1
	}
	return 2
}

// agree notes one more answer about the same thing. Two that differ make it unknown.
func agree[K comparable](answers map[K]pdf.TextReplacement, key K, answer pdf.TextReplacement) {
	if before, known := answers[key]; known && before != answer {
		answer = pdf.ReplacementUnknown
	}
	answers[key] = answer
}

// replaces takes any character, also one that shows nothing: ISO 32000-1, 14.8.2.4.2, note 3,
// has the soft hyphen as an example. The standard does not say whether an empty text gives
// the content its characters.
func replaces(actualText Entry) pdf.TextReplacement {
	gives := func(r rune) bool { return r != 0 && r != utf8.RuneError }
	switch text := actualText.Value; {
	case actualText.State == Absent:
		return pdf.NotReplaced
	case actualText.Readable, strings.ContainsFunc(text[:min(len(text), 64)], gives): // many can share a long one
		return pdf.Replaced
	}
	return pdf.ReplacementUnknown
}

// whole says whether an ActualText replaces all that a stream shows on a page, as content
// shows it or as the appearance of an annotation. There the replacement for the annotation and
// one for the form itself on that page both count, and one is enough.
func (r *replacedText) whole(page int, stream pdf.Ref, appearance bool) pdf.TextReplacement {
	key := passageKey{page, stream, wholeObject}
	answer, named := r.parts[key]
	if drawing, drawn := r.appearances[key]; appearance && drawn {
		if named {
			drawing = drawing.Within(answer)
		}
		answer = drawing
	} else if !named {
		answer = r.unnamed
	}
	if answer == pdf.NotReplaced && r.linkedOpen(stream, "StructParent", wholeObject) {
		answer = pdf.ReplacementUnknown
	}
	return answer
}

func (r *replacedText) replaces(m pdf.ContentMark) pdf.TextReplacement {
	if m.Whole {
		return r.whole(m.Page, m.Stream, m.Appearance)
	}
	span := m.Tag == "Span"
	if m.Properties.Kind == "" || !span && r.parts == nil && r.unnamed == pdf.NotReplaced && !r.parents.any() {
		return pdf.NotReplaced
	}
	properties, why := value{SyntaxValue: m.Properties}, ""
	if m.Properties.Kind == "name" {
		var list value
		if list, why = r.get(r.newDict(value{SyntaxValue: m.Resources}), "Properties", "dictionary"); why == "" {
			properties, why = r.get(r.newDict(list), m.Properties.Name, "dictionary")
		}
	}
	d := r.newDict(properties)
	mcid, idWhy := r.get(d, "MCID", "integer")
	if why != "" || idWhy != "" {
		return pdf.ReplacementUnknown
	}
	answer := pdf.NotReplaced
	if mcid.Kind != "" {
		var named bool
		if answer, named = r.parts[passageKey{m.Page, m.Stream, int(*mcid.Integer)}]; !named {
			answer = r.unnamed
		}
		owner := m.Stream
		if owner == (pdf.Ref{}) {
			owner = r.doc.Pages[m.Page-1].ObjectRef
		}
		if answer == pdf.NotReplaced && r.linkedOpen(owner, "StructParents", int(*mcid.Integer)) {
			answer = pdf.ReplacementUnknown
		}
	}
	if span && answer != pdf.Replaced {
		answer = answer.Within(r.parents.texts.of(r.source, d))
	}
	return answer
}
