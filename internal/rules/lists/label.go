package lists

import (
	"context"
	"strings"
	"unicode"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

const (
	// longLabel is from how many letters on a label is more than a number, a mark or a term. The
	// terms of a glossary stay below it, and a line of a paragraph is longer.
	longLabel = 50
	// quoted is how much of a label is read. It has room for longLabel letters with the spaces and
	// signs between them.
	quoted = 100
	// markLength is how long the mark or number of an item is at most, such as "(viii)".
	markLength = 6
)

// LabelIsLabel is advice: ISO 32000-1, Table 336 says that an Lbl holds the name or number of an
// item. When it holds the text of the item, a reader is told the wrong thing as the label.
func LabelIsLabel(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "list-label-is-label", rules.Related, rules.OfType("LI"))
	if err != nil {
		return rule.Result{}, err
	}
	tree, err := doc.Tree(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	text := func(e *facts.Element) (string, bool, error) {
		from, to := e.ContentRange()
		if from == to || e.Alt.State != facts.Absent || e.ActualText.State != facts.Absent {
			return "", false, nil
		}
		q, err := tree.QuoteContent(ctx, tree.Contents()[from], tree.Contents()[to-1], quoted)
		return strings.TrimSpace(q.Text), err == nil && !q.Unread, err
	}
	for _, item := range c.Elements {
		var body *facts.Element
		for _, kid := range item.Children {
			if kid.Type == "LBody" && body == nil {
				body = kid
			}
		}
		for _, kid := range item.Children {
			if kid.Type != "Lbl" {
				continue
			}
			label, known, err := text(kid)
			if err != nil {
				return rule.Result{}, err
			}
			if !known || label == "" {
				continue
			}
			if letters(label) >= longLabel {
				c.Warn(kid, "label-holds-text", "This list label (Lbl) holds a whole line of text or more, not only the number, mark or term of the item.")
				continue
			}
			if body != nil && letters(label) > 1 && !isMark(label) {
				shown, known, err := text(body)
				if err != nil {
					return rule.Result{}, err
				}
				if known && isMark(shown) {
					c.Warn(kid, "label-and-body-exchanged", "This list label (Lbl) holds the text of the item, and the list body (LBody) holds only its number or mark.")
					continue
				}
			}
			c.Pass()
		}
	}
	return c.Decided()
}

func letters(s string) (n int) {
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// isMark reports whether a text is a bullet, or a number or letter with a point or bracket.
func isMark(s string) bool {
	if n := len([]rune(s)); n == 0 || n > markLength {
		return false
	}
	if strings.Contains("•·▪■□◦‣○●➢►", s) {
		return true
	}
	number := strings.TrimRight(s, ".)")
	return number != s && !strings.ContainsFunc(s, unicode.IsSpace) && (letters(number) <= 1 || roman(number))
}

// roman reports whether a text has only the letters of small Roman numbers.
func roman(s string) bool { return strings.Trim(strings.ToLower(s), "(ivxlc") == "" }
