package facts

import (
	"context"

	"ua1.dev/uacheck/internal/pdf"
)

// Flag is a boolean entry of a dictionary. One that is not Set and has no Why is
// absent, which means false for the entries read here (ISO 32000-1, Tables 150
// and 321).
type Flag struct {
	Set   bool // the entry holds a boolean
	Value bool
	Why   string // the entry is not known
}

// MarkInfo is the mark information dictionary and StructTreeRoot presence of
// the catalog.
type MarkInfo struct {
	NoCatalog        bool // the catalog is not known, so no catalog entry is
	Present          bool // there certainly is a MarkInfo dictionary
	Marked, Suspects Flag
	// StructTreeRoot is Present when the catalog has a StructTreeRoot
	// dictionary, Absent when absent/null/undefined, and Unknown when unreadable.
	StructTreeRoot    State
	StructTreeRootWhy string
}

// MarkInfo reads the two flags and StructTreeRoot presence that rules ask about,
// each on its own: one that cannot be read does not hide the others. The error
// is that of a stop.
func (d *Document) MarkInfo(ctx context.Context) (MarkInfo, error) {
	src := &source{ctx: ctx, doc: d.PDF}
	catalog, why := src.resolve(pdf.SyntaxValue{Kind: "reference", Ref: d.PDF.CatalogRef}, "dictionary")
	// Every file has a catalog, which is a dictionary. Nothing found in its
	// place does not show that the catalog has no MarkInfo or StructTreeRoot.
	switch {
	case why == "" && catalog.Kind == "":
		why = WhyMissing
	case why == WhyWrongType:
		why = WhyUnreadable
	}
	info := MarkInfo{NoCatalog: why != ""}
	if why != "" {
		info.Marked.Why, info.Suspects.Why = why, why
		info.StructTreeRoot, info.StructTreeRootWhy = Unknown, why
		return info, src.stopped()
	}
	catDict := src.newDict(catalog)
	v, mWhy := src.get(catDict, "MarkInfo", "dictionary")
	switch {
	case mWhy != "":
		info.Marked.Why, info.Suspects.Why = mWhy, mWhy
	case v.Kind != "":
		info.Present = true
		entries := src.newDict(v)
		info.Marked = src.flag(entries, "Marked")
		info.Suspects = src.flag(entries, "Suspects")
	}
	root, rWhy := src.get(catDict, "StructTreeRoot", "dictionary")
	switch {
	case rWhy != "":
		info.StructTreeRoot, info.StructTreeRootWhy = Unknown, rWhy
	case root.Kind != "":
		info.StructTreeRoot = Present
	default:
		info.StructTreeRoot = Absent
	}
	return info, src.stopped()
}

func (s *source) flag(d dict, key string) Flag {
	v, why := s.get(d, key, "boolean")
	return Flag{Set: why == "" && v.Kind != "", Value: v.Boolean, Why: why}
}
