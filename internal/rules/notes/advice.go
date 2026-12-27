package notes

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// Label advises that a Note has a label of its own. ISO 32000-1 lets a Note have
// an Lbl but does not require one, so this is quality advice.
func Label(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "note-label", rules.Alone, rules.OfType("Note"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		switch label(e) {
		case facts.Present:
			c.Pass()
		case facts.Unknown:
			c.Undecided(e, "label-unknown", "uacheck does not know whether this Note has a label, because something in it could not be read or has no known type.")
		default:
			c.Warn(e, "label-missing", "This Note has no label (Lbl) of its own.")
		}
	}
	return c.Done()
}

// ownsLabels selects the elements in which an Lbl names them or what they list,
// not the note around them.
var ownsLabels = rules.OfType("Note", "L", "LI", "TOC", "TOCI", "Table", "Caption", "Figure", "Formula", "Form", "BibEntry")

// label says whether e or a wrapper in it holds a label. It stops at a nested
// Note, so all calls for a document together visit each element once.
func label(e *facts.Element) facts.State {
	state := facts.Absent
	if !e.HasEveryChild() {
		state = facts.Unknown
	}
	for _, kid := range e.Children {
		switch {
		case kid.Type == "Lbl":
			return facts.Present
		case kid.TypeUnknown():
			state = facts.Unknown
		case kid.Type != "Private" && !ownsLabels(kid):
			switch label(kid) {
			case facts.Present:
				return facts.Present
			case facts.Unknown:
				state = facts.Unknown
			}
		}
	}
	return state
}

// OutsideParagraph advises about a Note directly in a paragraph, where it can
// interrupt a reader in the middle of the text. ISO 32000-1, Table 338 permits a
// Note there. Where the Note is otherwise, and which text refers to it, is not
// judged.
func OutsideParagraph(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "note-sits-beside-paragraph", rules.Upward, rules.OfType("Note"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		if p := rules.Parent(e); p != nil && p.Type == "P" {
			c.Warn(e, "in-paragraph", "This Note is directly in a paragraph (P), so it may interrupt a person who hears the paragraph read. The standard allows that.")
		} else {
			c.Pass()
		}
	}
	return c.Done()
}
