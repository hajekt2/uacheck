package inspect

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

func (b *builder) showTree() error {
	b.out.Tree = []Element{}
	on := b.onPage()
	for i, e := range b.tree.Elements {
		if on != nil && !on[i] {
			continue
		}
		b.out.Total++
		if b.full() {
			b.out.Truncated = true
			continue
		}
		one, err := b.element(e)
		if err != nil {
			return err
		}
		if ok, err := b.admit(one); err != nil {
			return err
		} else if ok {
			b.out.Tree = append(b.out.Tree, one)
		}
	}
	b.out.Shown = len(b.out.Tree)
	return nil
}

// onPage says which elements have content on the page of the request, themselves or below
// them. One without any content is on the page that its Pg names. It is nil without a page.
func (b *builder) onPage() []bool {
	if b.request.Page == 0 || b.on != nil {
		return b.on
	}
	elements, contents := b.tree.Elements, b.tree.Contents()
	before := make([]int, len(contents)+1) // content items on the page
	for i, c := range contents {
		if before[i+1] = before[i]; c.Page == b.request.Page {
			before[i+1]++
		}
	}
	on := make([]bool, len(elements))
	for i := len(elements) - 1; i >= 0; i-- { // children first
		e := elements[i]
		from, to := e.ContentRange()
		on[i] = on[i] || before[to] > before[from] || from == to && e.NamedPage() == b.request.Page
		if on[i] && e.Parent != nil {
			on[e.Parent.Index()] = true
		}
	}
	b.on = on
	return on
}

// path is the structure path of an element, empty when it is too long.
func (b *builder) path(e *facts.Element) (string, error) {
	l, _, err := e.Locate(b.ctx)
	return l.StructPath, err
}

// contentOf are the content items of an element or, for the whole of it, also those of
// everything below it.
func (b *builder) contentOf(e *facts.Element, whole bool) []*facts.Content {
	if !whole {
		return e.Content
	}
	from, to := e.ContentRange()
	return b.tree.Contents()[from:to]
}

func (b *builder) quote(e *facts.Element, whole bool, most int) (facts.Quote, error) {
	if contents := b.contentOf(e, true); whole && len(contents) > 0 {
		return b.tree.QuoteContent(b.ctx, contents[0], contents[len(contents)-1], most)
	}
	return e.Quote(b.ctx, most)
}

func (b *builder) element(e *facts.Element) (Element, error) { return b.elementWith(e, false) }

// elementWith shows an element. For the whole of it, its text and region have those of the
// elements in it too.
func (b *builder) elementWith(e *facts.Element, whole bool) (Element, error) {
	l, _, err := e.Locate(b.ctx)
	if err != nil {
		return Element{}, err
	}
	quote, err := b.quote(e, whole, maxText)
	if err != nil {
		return Element{}, err
	}
	private := isPrivate(e)
	out := Element{Node: Node{Index: e.Index() + 1, Depth: 1, StructPath: l.StructPath, Observed: b.observed(e, private)}}
	if e.Parent != nil {
		out.Parent = e.Parent.Index() + 1
	}
	for p := e.Parent; p != nil; p = p.Parent {
		out.Depth++
	}
	read := &out.Interpreted
	read.Role, read.RoleWhy, read.HeadingLevel, read.Page, read.Private = e.Type, e.TypeWhy, headingLevel(e), l.Page, private
	if read.Language, err = b.language(e); err != nil {
		return Element{}, err
	}
	var gaps gapList
	if l.StructPath == "" {
		gaps.add("struct_path", whyPathTooLong)
	}
	if e.TypeWhy != "" {
		gaps.add("role", e.TypeWhy)
	}
	if g := e.OwnGap(); g != nil && g.Reason != e.TypeWhy {
		gaps.add("kids", g.Reason)
	}
	if len(e.Content) == 0 && len(e.Children) == 0 && e.OwnGap() == nil {
		gaps.add("content", whyEmpty)
	}
	contents := b.contentOf(e, whole)
	if here := func(c *facts.Content) bool { return c.Page == b.request.Page }; whole && b.request.Page != 0 && slices.ContainsFunc(contents, here) {
		read.Page = b.request.Page
		contents = slices.DeleteFunc(slices.Clone(contents), func(c *facts.Content) bool { return !here(c) })
	}
	if read.Region, err = b.region(contents, read.Page, &gaps); err != nil {
		return Element{}, err
	}
	if private && quote.Unread {
		quote = facts.Quote{} // not a word about what is not to be interpreted
	}
	read.Text = b.quoted(quote)
	out.Unavailable = gaps
	return out, nil
}

// region is the area of content items on a page. When a part of it is not known there is
// none, and the gaps say why. Those of items on other pages are there too.
func (b *builder) region(contents []*facts.Content, page int, gaps *gapList) (*Box, error) {
	var area *facts.Rect
	known := true
	for _, c := range contents {
		box, why, err := b.geometry.ContentBox(b.ctx, c)
		if err != nil {
			return nil, err
		}
		if why != "" {
			gaps.add("content", why)
			known = known && (c.Page != page || why == facts.WhyNothingPainted)
			continue
		}
		if c.Page == page {
			area = union(area, box)
		}
	}
	if !known {
		return nil, nil
	}
	return boxOf(area), nil
}

func union(a, b *facts.Rect) *facts.Rect {
	if a == nil || b == nil {
		return cmp.Or(a, b)
	}
	u := a.Union(*b)
	return &u
}

// isPrivate reports whether an element is in or below a Private one, or below one that may
// be.
func isPrivate(e *facts.Element) bool { return e.Hidden() || e.Type == "Private" }

func headingLevel(e *facts.Element) int {
	if !e.IsNumberedHeading() {
		return 0
	}
	level, err := strconv.Atoi(e.Type[1:])
	if err != nil { // more digits than a number has
		return 0
	}
	return level
}

func (b *builder) observed(e *facts.Element, private bool) ObservedElement {
	s, why := e.SourceType()
	out := ObservedElement{S: name(s), Object: facts.ObjectName(e.Ref), Pg: e.NamedPage(),
		Alt: b.entry(e.Alt, private), ActualText: b.entry(e.ActualText, private), E: b.entry(e.E, private)}
	unread := func(entry, why string) {
		if why != "" {
			out.Unread = append(out.Unread, Unread{entry, why})
		}
	}
	if s == "" && why == "" { // an empty name is one too
		out.S = rule.EscapeName(s)
	}
	unread("S", why)
	if entry := b.roles.Lookup(s); why == "" && entry != nil {
		if entry.State == facts.Present {
			out.RoleMap = rule.EscapeName(entry.Target)
		}
		unread("RoleMap", entry.Why)
	}
	unread("Alt", e.Alt.Why)
	unread("ActualText", e.ActualText.Why)
	unread("E", e.E.Why)
	unread("ID", e.ID.Why)
	unread("Lang", e.Lang.Why)
	if e.ID.State == facts.Present {
		if len(e.ID.Value) > 4*rule.MaxElementID {
			unread("ID", "id-too-long")
		} else {
			id := rule.ElementIDText(e.ID.Value)
			out.ID = &id
		}
	}
	if e.Lang.State == facts.Present {
		if lang, ok := b.lang(e.Lang.Value); ok {
			out.Lang = &lang
		} else {
			unread("Lang", omittedNoText)
		}
	}
	for _, a := range shownAttributes {
		found := e.Attribute(a.owner, a.name)
		if found.State == facts.Unknown {
			unread(a.owner+"/"+a.name, found.Why)
		}
		if found.State != facts.Present {
			continue
		}
		if a.name == "BBox" {
			if out.BBox = numbers4(found.Value); out.BBox != nil {
				continue
			}
		}
		out.Attributes = append(out.Attributes, b.attribute(a.owner, a.name, found.Value, private))
	}
	for i := 0; i < len(e.Content); {
		one, n := observedContent(e.Content[i:])
		if len(out.Content) < maxRuns {
			out.Content = append(out.Content, one)
		} else {
			out.ContentTotal = len(e.Content)
			break
		}
		i += n
	}
	if e.DroppedContent() != nil && e.OwnGap() != nil {
		unread("K", e.OwnGap().Reason)
	}
	return out
}

var languageTag = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8})*$`)

// lang returns the text of a Lang entry. It is false when that is no language and could be
// any text, and no text is wanted.
func (b *builder) lang(value string) (string, bool) {
	if b.request.NoText && value != "" && !languageTag.MatchString(value) {
		return "", false
	}
	value, _ = cut(value, maxString)
	return value, true
}

// language finds the Lang entry that applies (ISO 32000-1, 14.9.2).
func (b *builder) language(e *facts.Element) (*Language, error) {
	from := "element"
	for at := e; at != nil; at, from = at.Parent, "ancestor" {
		if at.Lang.State == facts.Absent {
			continue
		}
		out := b.declared(at.Lang, from)
		if at != e {
			path, err := b.path(at)
			if err != nil {
				return nil, err
			}
			out.StructPath = path
		}
		return out, nil
	}
	if b.documentLang == nil {
		entry, err := b.doc.CatalogLangEntry(b.ctx)
		if err != nil {
			return nil, err
		}
		b.documentLang = b.declared(entry, "document")
	}
	return b.documentLang, nil
}

func (b *builder) declared(entry facts.Entry, from string) *Language {
	switch facts.EntryLang(entry) {
	case facts.LangAbsent:
		return &Language{From: "none"}
	case facts.LangUnknown:
		return &Language{From: "unknown", Why: cmp.Or(entry.Why, "language-escape")}
	case facts.LangEmpty:
		return &Language{From: from, Why: "language-empty"}
	}
	value, ok := b.lang(entry.Value)
	if !ok {
		return &Language{From: from, Why: omittedNoText}
	}
	return &Language{From: from, Value: value}
}

// shownAttributes are those that say how the parts of a table, list, figure or form belong
// together (ISO 32000-1, 14.8.5).
var shownAttributes = []struct{ owner, name string }{
	{"Table", "Scope"}, {"Table", "Headers"}, {"Table", "RowSpan"}, {"Table", "ColSpan"}, {"Table", "Summary"},
	{"Layout", "Placement"}, {"Layout", "BBox"},
	{"List", "ListNumbering"},
	{"PrintField", "Role"}, {"PrintField", "checked"}, {"PrintField", "Desc"},
}

func (b *builder) attribute(owner, key string, v pdf.SyntaxValue, private bool) Attribute {
	out := Attribute{Owner: owner, Name: key, Kind: v.Kind}
	if v.Kind != "array" {
		out.Value, out.Truncated, out.Omitted, out.Why = b.value(key, v, private)
		return out
	}
	list := []any{}
	for i, item := range v.Array {
		if i == maxValues {
			out.Truncated = true
			break
		}
		one, long, omitted, why := b.value(key, item, private)
		if one == nil {
			one = item.Kind // says at least what is there
		}
		list, out.Truncated = append(list, one), out.Truncated || long
		out.Omitted, out.Why = cmp.Or(out.Omitted, omitted), cmp.Or(out.Why, why)
	}
	out.Value = list
	return out
}

// value writes a name, string or number. The strings in Headers are IDs, and all others are
// text. Why is the reason when a text could not be decoded.
func (b *builder) value(key string, v pdf.SyntaxValue, private bool) (value any, truncated bool, omitted, why string) {
	switch v.Kind {
	case "name":
		value, truncated = cut(rule.EscapeName(v.Name), maxString)
	case "string":
		if key == "Headers" {
			if len(v.Bytes) > 4*rule.MaxElementID {
				return nil, true, "", ""
			}
			return rule.ElementIDText(string(v.Bytes)), false, "", ""
		}
		switch {
		case b.request.NoText:
			return nil, false, omittedNoText, ""
		case private:
			return nil, false, omittedPrivate, ""
		}
		text, ok := startOfText(v.Bytes)
		if !ok {
			return nil, false, "", facts.WhyBadText
		}
		value, truncated = cut(text, maxString)
		truncated = truncated || len(v.Bytes) > maxStringBytes
	case "integer":
		if v.Integer != nil {
			value = *v.Integer
		}
	case "real":
		if box := boxOf(&facts.Rect{X0: v.Number}); box != nil {
			value = box[0]
		}
	case "boolean":
		value = v.Boolean
	}
	return value, truncated, omitted, why
}

// maxStringBytes is enough for maxString characters in every encoding of a text string.
const maxStringBytes = 4*maxString + 4

// startOfText decodes the bytes of a text string that a value shows.
func startOfText(data []byte) (string, bool) {
	start := data[:min(len(data), maxStringBytes)]
	decoded, err := pdf.DecodeTextString(start)
	var bad *pdf.TextStringError
	if errors.As(err, &bad) && len(start) < len(data) && bad.Offset > len(start)-4 { // the cut goes through a character
		decoded, err = pdf.DecodeTextString(start[:bad.Offset])
	}
	return decoded.Text, err == nil
}

// numbers4 reads the array of a rectangle, whose corners can be in any order.
func numbers4(v pdf.SyntaxValue) *Box {
	if v.Kind != "array" || len(v.Array) != 4 {
		return nil
	}
	var n [4]float64
	for i, item := range v.Array {
		switch {
		case item.Kind == "integer" && item.Integer != nil:
			n[i] = float64(*item.Integer)
		case item.Kind == "real":
			n[i] = item.Number
		default:
			return nil
		}
	}
	return boxOf(&facts.Rect{X0: min(n[0], n[2]), Y0: min(n[1], n[3]), X1: max(n[0], n[2]), Y1: max(n[1], n[3])})
}

// find returns the element at a structure path, or nil.
func (b *builder) find(path string) *facts.Element {
	var found *facts.Element
	for kids := b.tree.Children; path != ""; kids = found.Children {
		counts, next := map[string]int{}, (*facts.Element)(nil)
		for _, kid := range kids {
			counts[kid.OriginalType]++
			if step := rule.StructPathStep(kid.OriginalType, counts[kid.OriginalType]); strings.HasPrefix(path, step) {
				path, next = path[len(step):], kid
				break
			}
		}
		if found = next; found == nil {
			return nil
		}
	}
	return found
}
