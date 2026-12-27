package figures

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// Placement and FormulaPlacement check where an element stands. One directly in
// a list belongs to no item, so a reader cannot tell where. One
// at the top belongs to no part of the document. A block in a line of text tears
// the line apart when the page is reflowed or converted.
func Placement(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return placement(ctx, doc, "figure-element-placement", "Figure")
}

func FormulaPlacement(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return placement(ctx, doc, "formula-element-placement", "Formula")
}

func placement(ctx context.Context, doc *facts.Document, id, typeName string) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, id, rules.Related, rules.OfType(typeName))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		switch parent := rules.Parent(e); {
		case parent == nil:
			c.Warn(e, "element-at-top-level", "This element is at the top of the structure tree, not in a document, part or section.")
		case rules.PartOfTable(parent), parent.Type == "TOC": // reported by the rule for the parent
		case rules.HoldsOnlyParts(parent):
			c.Fail(e, "parent-not-suitable", besideParts[parent.Type])
		case rules.HoldsLine(parent):
			inLine(c, e)
		default:
			c.Pass()
		}
	}
	return c.Done()
}

// besideParts has the advice for an element directly in one of the other types that are
// built of parts.
var besideParts = map[string]string{
	"L":       "This element is directly in a list (L), in none of its items. If it belongs to an item, move it into the body (LBody) of that item, otherwise out of the list.",
	"Ruby":    "This element is directly in a Ruby, beside its base and annotation text. If it is part of one of these, move it into the RB or RT, otherwise out of the Ruby.",
	"Warichu": "This element is directly in a Warichu. If it is part of the text of the warichu, move it into the WT, otherwise out of the Warichu.",
}

// inLine judges an element whose parent contains a line of text.
func inLine(c *rules.Check, e *facts.Element) {
	switch layout := e.Attribute("Layout", "Placement"); {
	case layout.State == facts.Unknown, layout.State == facts.Present && layout.Value.Kind != "name":
		c.Undecided(e, "placement-unknown", "The layout attributes of this element could not be read or contradict each other, so uacheck does not know its Placement.")
	case layout.Value.Name == "Block":
		c.Warn(e, "block-in-line", "This element is laid out as a block, but its parent contains a line of text.")
	default: // Inline is also the default
		c.Pass()
	}
}
