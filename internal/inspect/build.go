package inspect

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// Limits of one result. A document can have 500,000 elements, and each of them a path and
// texts that are longer than all the rest of it.
const (
	// MaxItems is the most elements, items, rows or cells that a view lists. docs/usage.md
	// names it.
	MaxItems = 10_000
	// maxBytes is the size as JSON after which nothing more is listed.
	maxBytes = 32 << 20
	maxGaps  = 100

	maxText   = 200 // characters of the text of an element
	maxAlt    = 500 // and of Alt, ActualText and E
	maxString = 256 // and of other strings in an attribute
	maxValues = 100 // in an array
	maxRuns   = 20  // of content that one element, figure or finding lists
	maxPages  = 100 // that one figure or font lists
	maxCodes  = 10
	// maxKids and maxSiblings are the neighbours of the element of a finding.
	maxKids     = 20
	maxSiblings = 3
	// maxTraced is the most rows and cells of a table that a finding is about.
	maxTraced = 200
)

// PageError is about a page that the document does not have.
type PageError struct{ Page, Pages int }

func (e *PageError) Error() string {
	return fmt.Sprintf("-page %d: the document has %d pages", e.Page, e.Pages)
}

// Build shows one view of a document. The error is that of a stop, a *PageError or a
// mistake of the caller. The caller fills in Tool and Input. For ViewFinding, about is what
// the check says.
func Build(ctx context.Context, doc *facts.Document, request Request, about *About) (*Result, error) {
	if err := request.Complete(); err != nil {
		return nil, err
	}
	if pages := len(doc.PDF.Pages); request.Page > pages {
		return nil, &PageError{request.Page, pages}
	}
	if (request.View == ViewFinding) != (about != nil) {
		return nil, fmt.Errorf("inspect: view %s with the wrong arguments", request.View)
	}
	b := &builder{ctx: ctx, doc: doc, request: request, items: MaxItems, bytes: maxBytes, out: &Result{
		SchemaVersion: SchemaVersion, View: request.View, Page: request.Page, Notice: Notice, TextOmitted: request.NoText, Unavailable: []Gap{},
	}}
	if err := b.build(about); err != nil {
		return nil, err
	}
	// Reading on demand does not return an error of its own.
	if err := b.tree.Err(); err != nil {
		return nil, err
	}
	return b.out, ctx.Err()
}

type builder struct {
	ctx     context.Context
	doc     *facts.Document
	request Request
	out     *Result

	tree     *facts.Tree
	roles    *facts.RoleMap
	geometry *facts.ContentGeometry
	runs     []run // see allRuns

	on           []bool                    // see onPage
	byID         map[string]*facts.Element // see elementsByID
	documentLang *Language                 // of the catalog, nil until it is asked for

	items, bytes int // left
}

func (b *builder) build(about *About) (err error) {
	if b.tree, err = b.doc.Tree(b.ctx); err != nil {
		return err
	}
	if b.roles, err = b.doc.RoleMap(b.ctx); err != nil {
		return err
	}
	if b.geometry, err = b.doc.ContentGeometry(b.ctx); err != nil {
		return err
	}
	if b.request.View != ViewFonts {
		b.treeGaps()
	}
	switch b.request.View {
	case ViewTree:
		return b.showTree()
	case ViewOrder:
		return b.showOrder()
	case ViewTables:
		return b.showTables()
	case ViewFigures:
		return b.showFigures()
	case ViewFonts:
		return b.showFonts()
	}
	return b.showFinding(about)
}

// full reports whether nothing more can be listed. The caller then only counts.
func (b *builder) full() bool { return b.items <= 0 || b.bytes <= 0 }

// admit counts one more member of a list, and reports whether there is room for it.
func (b *builder) admit(member any) (bool, error) {
	if b.full() {
		b.out.Truncated = true
		return false, nil
	}
	data, err := json.Marshal(member)
	if err != nil {
		return false, fmt.Errorf("inspect: %w", err)
	}
	if b.items, b.bytes = b.items-1, b.bytes-len(data); b.bytes < 0 {
		b.out.Truncated = true
		return false, nil
	}
	return true, nil
}

// treeGaps lists what is not known about the structure tree.
func (b *builder) treeGaps() {
	if b.tree.State == facts.Absent {
		b.gap(gapOf("structure-tree", whyNoTree))
		return
	}
	for _, g := range b.tree.Gaps() {
		if g.Element != nil && !g.Hides { // the element says so itself
			continue
		}
		gap := gapOf("structure-tree", g.Reason)
		if g.Hides {
			gap.Message = "There may be structure elements that are not shown here. " + gap.Message
		}
		if g.Element != nil && !b.full() {
			if l, _, err := g.Element.Locate(b.ctx); err == nil {
				gap.StructPath = l.StructPath
			}
		}
		b.gap(gap)
	}
}

func (b *builder) gap(g Gap) {
	if len(b.out.Unavailable) == maxGaps {
		b.out.UnavailableTotal = max(b.out.UnavailableTotal, maxGaps) + 1
		return
	}
	b.out.Unavailable = append(b.out.Unavailable, g)
}

// Reasons that are not of package facts.
const (
	whyNoTree      = "structure-tree-absent"
	whyPathTooLong = "path-too-long"
	whyEmpty       = "element-empty"
	whyNoContent   = "element-has-no-content"
)

// reasons says what a reason means. One that is not here speaks for itself.
var reasons = map[string]string{
	whyNoTree:                     "The document has no structure tree, so nothing leads from a tag to the content of a page.",
	whyPathTooLong:                "The path of the element is too long to be written.",
	whyEmpty:                      "The element has neither content nor other elements.",
	whyNoContent:                  "Neither the element nor anything in it lists content on a page.",
	facts.WhyUnreadable:           "The object is damaged or could not be read.",
	facts.WhyMissing:              "The object that a reference names was not found in the file.",
	facts.WhyWrongType:            "The value has a type that the entry does not allow.",
	facts.WhyDuplicateKey:         "The dictionary has the key more than once, and nothing says which value counts.",
	facts.WhyBadText:              "Some bytes stand for no character.",
	facts.WhyNoType:               "The element has no S entry.",
	facts.WhyLongName:             "The name is longer than 127 bytes.",
	facts.WhyConflict:             "Two values contradict each other.",
	facts.WhyBadMCID:              "A reference to marked content has no usable MCID.",
	facts.WhySharedKid:            "The structure tree lists something in more than one place. It is shown in the first one.",
	facts.WhyKidLoop:              "An element lists one of its own ancestors.",
	facts.WhyBadKid:               "Something in the K entry is neither an element nor content.",
	facts.WhyDepthLimit:           "The structure tree is deeper than uacheck reads.",
	facts.WhyNodeLimit:            "The structure tree has more elements than uacheck reads.",
	facts.NotMapped:               "The type is not a standard one, and the role map does not lead to one.",
	facts.RoleMapLoop:             "The role map leads in a circle and never to a standard type.",
	facts.WhyNoPage:               "The file names no page of the document for this content, so uacheck cannot tell where it is.",
	facts.WhyNotOnPage:            "The page was read, but nothing on it has this MCID or paints this object.",
	facts.WhyNothingPainted:       "The content is on the page, but paints nothing that has an area.",
	facts.WhyNotContent:           "The reference leads to an object that is neither an annotation nor painted on a page.",
	facts.WhyPageContentUnread:    "The content of the page is damaged, or has something that uacheck does not read. What follows it is not known.",
	facts.WhyPageContentLimit:     "The page or the document has more content than uacheck reads.",
	facts.WhyFormRecursion:        "A form XObject paints itself.",
	facts.WhyFontMetricsMissing:   "The font lacks the measurements that say where its text is.",
	facts.WhyVerticalWriting:      "uacheck does not work out the area of vertical text.",
	facts.WhyTextBoxInvalid:       "The text has no finite area.",
	facts.WhyPathBoxInvalid:       "The drawing has no finite area.",
	facts.WhyImageBoxInvalid:      "The image has no finite area.",
	facts.WhyParentTreeUnreadable: "The parent tree could not be read.",
	facts.WhyOwnerUnreadable:      "The element that the parent tree names for a part of the content could not be read.",
	facts.WhyPageTreeIncomplete:   "The page tree does not account for every page.",
	facts.WhyContentInvalid:       "The content of the page has a syntax error, and what follows was not read.",
	facts.WhyPartUnreadable:       "Something on the page with content of its own is missing or damaged.",
	facts.WhyFontUnresolved:       "The font of some text on the page is not known or not there.",

	facts.WhyFontUse:         "uacheck does not know whether the text is painted.",
	facts.WhyReplacement:     "The text may have an ActualText that uacheck could not read.",
	facts.WhyCodesUnread:     "The character codes of some text could not be read: nothing in the font separates them, or there are too many.",
	facts.WhyMapPart:         "Something in the ToUnicode CMap was not understood.",
	facts.WhyOutsideSpace:    "The ToUnicode CMap has a row for the code, but none of its codespace ranges has the code.",
	facts.WhyMapLimit:        "The fonts of the document have more character data than uacheck reads.",
	facts.WhyBuiltIn:         "Only the font program tells which characters the codes stand for, and uacheck did not read that.",
	facts.WhyUnknownEncoding: "The Encoding is none that ISO 32000-1 defines.",
	facts.WhyMethod:          "The code has a name, but it is not certain that this name gives the character.",

	facts.WhyInvisibleFontUnresolved: "The font of some invisible text on the page is not known or not there.",
}

func gapOf(what, why string) Gap { return Gap{What: what, Why: why, Message: reasons[why]} }

// gapList joins the gaps of many things. Each reason is there once.
type gapList []Gap

func (l *gapList) add(what, why string) {
	for i := range *l {
		if g := &(*l)[i]; g.What == what && g.Why == why {
			g.Count = max(g.Count, 1) + 1
			return
		}
	}
	*l = append(*l, gapOf(what, why))
}

// quoted makes a Text of what the reader found, or nil when that is nothing.
func (b *builder) quoted(q facts.Quote) *Text {
	switch {
	case q.Text == "" && !q.Unread:
		return nil
	case b.request.NoText && q.Text != "":
		return &Text{Omitted: omittedNoText, Incomplete: q.Unread}
	}
	return &Text{Value: q.Text, Truncated: q.Cut, Incomplete: q.Unread}
}

// entry makes a Text of an entry of an element.
func (b *builder) entry(e facts.Entry, private bool) *Text {
	if e.State != facts.Present {
		return nil
	}
	t := &Text{Blank: !e.Readable && e.Why == "", Incomplete: e.Why != ""}
	switch {
	case e.Value == "":
	case b.request.NoText:
		t.Omitted = omittedNoText
	case private:
		t.Omitted = omittedPrivate
	default:
		t.Value, t.Truncated = cut(e.Value, maxAlt)
	}
	return t
}

// cut returns the first characters of a text.
func cut(text string, most int) (string, bool) {
	n := 0
	for i := range text {
		if n == most {
			return strings.ToValidUTF8(text[:i], "�"), true
		}
		n++
	}
	return strings.ToValidUTF8(text, "�"), false
}

// boxOf rounds an area. JSON has no number for one that is not finite.
func boxOf(r *facts.Rect) *Box {
	if r == nil {
		return nil
	}
	box := r.BBox()
	for i, v := range box {
		if box[i] = math.Round(v*100) / 100; math.IsNaN(box[i]) || math.IsInf(box[i], 0) {
			return nil
		}
	}
	return &box
}

func yesNo(s facts.State) string {
	switch s {
	case facts.Present:
		return "yes"
	case facts.Absent:
		return "no"
	}
	return "unknown"
}

// name writes the bytes of a PDF name, and nothing for one that is missing.
func name(raw string) string {
	if raw == "" {
		return ""
	}
	return rule.EscapeName(raw)
}

// About is what the check says about the finding to show. Finding has everything that the
// rule reported, also what Shown leaves out.
type About struct {
	Shown   report.Shown
	Finding *rule.Finding
}
