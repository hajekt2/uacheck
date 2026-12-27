package lists

import (
	"context"
	"strconv"
	"strings"
	"unicode"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// quoted is how much of a label or body is read. A mark or number is shorter.
const quoted = 60

// LabelIsLabel is advice: ISO 32000-1, Table 336 says that an Lbl holds the name or number of an
// item. A name can have any length and a body can be a number, such as a price, so neither proves
// anything. The item itself or the ones beside it have to show that the two are exchanged.
func LabelIsLabel(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "list-label-is-label", rules.Related, rules.OfType("LI"))
	if err != nil {
		return rule.Result{}, err
	}
	r := labelReader{doc: doc, items: map[*facts.Element]*listItem{}}
	if r.tree, err = doc.Tree(ctx); err != nil {
		return rule.Result{}, err
	}
	before, after := map[*facts.Element]*facts.Element{}, map[*facts.Element]*facts.Element{} // in the same list
	last := map[*facts.Element]*facts.Element{}
	for _, e := range c.Elements {
		if other := last[e.Parent]; other != nil {
			before[e], after[other] = other, e
		}
		last[e.Parent] = e
	}
	for _, e := range c.Elements {
		item, err := r.item(ctx, e)
		if err != nil {
			return rule.Result{}, err
		}
		if item.label == nil || !item.labelKnown || item.labelText == "" || !item.bodyKnown {
			continue
		}
		exchanged := false
		if letters(item.labelText) >= 2 && !isMark(item.labelText) {
			switch {
			case item.empty && !strings.HasSuffix(item.labelText, ":"): // a colon announces something that stands elsewhere
				c.Warn(item.label, "label-holds-text", "This list label (Lbl) holds the text of the item, and its body (LBody) is empty. Put the text into the body.")
				continue
			case bullets[item.bodyText]:
				exchanged = true
			case isMark(item.bodyText):
				previous, err := r.item(ctx, before[e])
				if err != nil {
					return rule.Result{}, err
				}
				next, err := r.item(ctx, after[e])
				if err != nil {
					return rule.Result{}, err
				}
				exchanged = follows(previous.labelText, item.bodyText) || follows(item.bodyText, next.labelText)
			}
		}
		if exchanged {
			c.Warn(item.label, "label-and-body-exchanged", "This list label (Lbl) holds the text of the item, and the list body (LBody) holds only its number or mark. Exchange the two.")
			continue
		}
		c.Pass()
	}
	return c.Decided()
}

// listItem is what an LI has in its label and body. Text that is not known is empty.
type listItem struct {
	label                 *facts.Element
	labelText, bodyText   string
	labelKnown, bodyKnown bool
	empty                 bool // the body, which is there
}

type labelReader struct {
	doc   *facts.Document
	tree  *facts.Tree
	items map[*facts.Element]*listItem
}

// item reads an item with one label and at most one body, and nothing else. In any other the parts
// do not tell what belongs to what. It is empty then, and for no item.
func (r *labelReader) item(ctx context.Context, e *facts.Element) (*listItem, error) {
	if item := r.items[e]; item != nil {
		return item, nil
	}
	item := &listItem{}
	r.items[e] = item
	if e == nil || len(e.Content) > 0 || !e.ChildrenKnown() {
		return item, nil
	}
	var label, body *facts.Element
	for _, kid := range e.Children {
		switch {
		case kid.Type == "Lbl" && label == nil:
			label = kid
		case kid.Type == "LBody" && body == nil:
			body = kid
		default:
			return item, nil
		}
	}
	if label == nil {
		return item, nil
	}
	item.label = label
	var err error
	if item.labelText, item.labelKnown, err = r.text(ctx, label); err != nil {
		return nil, err
	}
	if body == nil {
		item.bodyKnown = true // an item may have a label only
		return item, nil
	}
	if item.bodyText, item.bodyKnown, err = r.text(ctx, body); err != nil || !item.bodyKnown || item.bodyText != "" {
		return item, err
	}
	item.empty, err = r.paintsNothing(ctx, body)
	return item, err
}

// text returns the start of the text in an element, and whether that is what is read.
func (r *labelReader) text(ctx context.Context, e *facts.Element) (string, bool, error) {
	if e.Alt.State != facts.Absent || e.ActualText.State != facts.Absent || e.Gap() != nil {
		return "", false, nil
	}
	from, to := e.ContentRange()
	if from == to {
		return "", true, nil
	}
	q, err := r.tree.QuoteContent(ctx, r.tree.Contents()[from], r.tree.Contents()[to-1], quoted)
	return strings.TrimSpace(q.Text), err == nil && !q.Unread, err
}

// paintsNothing reports whether an element without text has no image, drawing or link either.
func (r *labelReader) paintsNothing(ctx context.Context, e *facts.Element) (bool, error) {
	geo, err := r.doc.ContentGeometry(ctx)
	if err != nil {
		return false, err
	}
	from, to := e.ContentRange()
	if to-from > quoted { // an empty body has no reason to have so many parts
		return false, nil
	}
	for _, c := range r.tree.Contents()[from:to] {
		page := geo.Page(c.Page)
		if c.Kind != facts.MarkedContent || page == nil || page.ContentWhy != "" || page.Truncated {
			return false, nil
		}
		sequences := geo.SequencesOf(c)
		if len(sequences) != 1 || sequences[0].ItemsWhy != "" {
			return false, nil
		}
		for _, item := range sequences[0].Items {
			if item.Kind != facts.ItemTextRun || item.HasNonWS || item.TextWhy != "" {
				return false, nil
			}
		}
	}
	return true, nil
}

func letters(s string) (n int) {
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// bullets are the signs that are nothing but the mark of an item. A dash also stands for "none", and
// an empty or filled box or circle for "no" or "yes".
var bullets = map[string]bool{"•": true, "‣": true, "▪": true, "◦": true, "➢": true, "►": true}

// isMark reports whether a text is a bullet or has the form of a number of an item.
func isMark(s string) bool {
	_, _, number := numbered(s)
	return number || bullets[s] || s == "-" || s == "–" || s == "o" || s == "■" || s == "□" || s == "○" || s == "●" || s == "·"
}

// numbered splits the number of an item, such as "(iv)" or "12.", into the number and what is around
// it, with a % for the number.
func numbered(s string) (form, number string, ok bool) {
	number = strings.TrimRight(strings.TrimPrefix(s, "("), ".)")
	if number == "" || len(number) == len(s) || len(number) > 6 {
		return "", "", false
	}
	form = strings.Replace(s, number, "%", 1)
	if _, err := strconv.ParseUint(number, 10, 16); err == nil {
		return form, number, true
	}
	return form, number, len(number) == 1 && letters(number) == 1 || romanValue(number) > 0
}

// follows reports whether two marks are those of an item and the next one: "2." and "3.", "(a)" and
// "(b)", or "iii." and "iv.". Two bullets say nothing about their order, and are the same.
func follows(first, second string) bool {
	if first == second {
		_, _, ok := numbered(first)
		return isMark(first) && !ok
	}
	form, a, ok := numbered(first)
	otherForm, b, also := numbered(second)
	if !ok || !also || form != otherForm {
		return false
	}
	x, errA := strconv.Atoi(a)
	y, errB := strconv.Atoi(b)
	if errA == nil || errB == nil {
		return errA == nil && errB == nil && y == x+1
	}
	if (strings.ToLower(a) == a) != (strings.ToLower(b) == b) {
		return false
	}
	return len(a) == 1 && len(b) == 1 && b[0] == a[0]+1 || romanValue(a) > 0 && romanValue(b) == romanValue(a)+1
}

// romanValue returns the value of a Roman number up to 39, all in small or all in capital letters,
// and 0 for anything else.
func romanValue(s string) int {
	if lower := strings.ToLower(s); lower != s && strings.ToUpper(s) != s {
		return 0
	} else {
		s = lower
	}
	tens := len(s) - len(strings.TrimLeft(s, "x"))
	for i, ones := range []string{"", "i", "ii", "iii", "iv", "v", "vi", "vii", "viii", "ix"} {
		if s[tens:] == ones && tens <= 3 {
			return tens*10 + i
		}
	}
	return 0
}
