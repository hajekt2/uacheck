package facts

import (
	"context"

	"ua1.dev/uacheck/internal/pdf"
)

// TitleDisplay is what the viewer preferences of the catalog say about the
// window title.
type TitleDisplay struct {
	Present bool // there certainly is a viewer preferences dictionary
	// DisplayDocTitle is false when absent (ISO 32000-1, Table 150). Its Why is
	// also set when the dictionary that holds it is not known.
	DisplayDocTitle Flag
}

// TitleDisplay reads the one viewer preference that rules ask about. The error
// is that of a stop.
func (d *Document) TitleDisplay(ctx context.Context) (TitleDisplay, error) {
	src := &source{ctx: ctx, doc: d.PDF}
	v, why := src.resolve(pdf.SyntaxValue{Kind: "reference", Ref: d.PDF.CatalogRef}, "dictionary")
	// What is wrong with the catalog says nothing about the preferences in it.
	switch {
	case why == "" && v.Kind == "":
		why = WhyMissing
	case why == WhyWrongType:
		why = WhyUnreadable
	case why == "":
		v, why = src.get(src.newDict(v), "ViewerPreferences", "dictionary")
	}
	var title TitleDisplay
	switch {
	case why != "":
		title.DisplayDocTitle.Why = why
	case v.Kind != "":
		title.Present = true
		title.DisplayDocTitle = src.flag(src.newDict(v), "DisplayDocTitle")
	}
	return title, src.stopped()
}
