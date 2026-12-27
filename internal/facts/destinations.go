package facts

import (
	"cmp"
	"context"
	"math"

	"ua1.dev/uacheck/internal/pdf"
)

// Reasons why the place a link leads to is not known.
const (
	WhyActionTypeMissing    = "action-type-missing"        // an action without the required S
	WhyDestinationMissing   = "destination-missing"        // a go-to action without D
	WhyDestinationNotFound  = "destination-name-not-found" // no entry for the name
	WhyDestinationAmbiguous = "destination-name-ambiguous" // the name is there more than once
	WhyDestinationInvalid   = "destination-invalid"        // not a destination of Table 151
	WhyDestinationPage      = "destination-page-unknown"   // not a page of this document
	WhyDestinationTreeLimit = "destination-tree-limit"
)

const (
	// maxDestinationName is the longest string a PDF processor has to support
	// (ISO 32000-1, Annex C).
	maxDestinationName = 32_767
	// maxDestinationKeys bounds the bytes of all keys of the name tree. Entries
	// may share one long string.
	maxDestinationKeys = 16 << 20
)

// Destination is an explicit destination in this document (ISO 32000-1, 12.3.2,
// Table 151).
type Destination struct {
	// Page is 1-based.
	Page int
	// Fit is the name that says how the page is shown, such as "XYZ" or "FitH".
	Fit string
	// The coordinates in default user space. Each is nil when Fit has no such
	// value or the file writes null for it.
	Left, Bottom, Right, Top *float64
}

// LinkAnnotation says where one annotation leads inside the document.
type LinkAnnotation struct {
	// Link is Present for a link annotation (12.5.6.5), Absent for another object
	// and Unknown when the object could not be read.
	Link State
	// Destination is nil when the link leads to no place in this document, or
	// when that place is not known. Only the latter has a reason in Why.
	Destination *Destination
	Why         string
	// Action is the type of the action of the link, empty when it has none or when that
	// is not known.
	Action string
	// Chained is set when the action has other actions after it (12.6.2), or something in
	// their place that is not known. Those can lead on to somewhere else.
	Chained bool
	// MayWork is set when some viewers get further than the destination, or elsewhere: it
	// names its page by number, as for another document (12.3.2.2), or the entry for its
	// name is where those for strings belong, or the other way round (12.3.2.3), or the
	// action or the named destination has a structure destination in SD too (ISO 32000-2,
	// 12.6.4.2 and 12.3.2.4).
	MayWork bool
	// Structure is what a structure destination names (ISO 32000-2, 12.3.2.3), which
	// should be a structure element.
	Structure *pdf.Ref
}

type destinationReader struct {
	*source
	pages map[pdf.Ref]int
	links map[pdf.Ref]LinkAnnotation
	// strings finds a string that many links share without reading it again.
	strings map[stringData]destinationAnswer
	tree    *nameTree
}

type stringData struct {
	data   *byte
	length int
}

type destinationAnswer struct {
	destination *Destination
	why         string
	mayWork     bool     // see LinkAnnotation
	structure   *pdf.Ref // the same
}

// leads reports whether a viewer that follows this gets somewhere.
func (a destinationAnswer) leads() bool { return a.destination != nil || a.structure != nil }

// nameTree is the Dests name tree of the catalog (ISO 32000-1, 7.9.6).
type nameTree struct {
	values    map[string]pdf.SyntaxValue
	ambiguous map[string]bool
	// why is set when the tree may have more entries than values.
	why string
}

// LinkAnnotation reads the annotation ref and follows its destination. The
// destination of a go-to action counts (12.6.4.2). A link without an action, or
// with an action of another kind, is read by its Dest entry. The only error is
// that of a stop, and nothing that was stopped is kept.
func (d *Document) LinkAnnotation(ctx context.Context, ref pdf.Ref) (LinkAnnotation, error) {
	if err := ctx.Err(); err != nil {
		return LinkAnnotation{}, err
	}
	r := d.destinations
	if r == nil {
		r = &destinationReader{
			source:  &source{doc: d.PDF},
			pages:   make(map[pdf.Ref]int, len(d.PDF.Pages)),
			links:   map[pdf.Ref]LinkAnnotation{},
			strings: map[stringData]destinationAnswer{},
		}
		for i, page := range d.PDF.Pages {
			r.pages[page.ObjectRef] = i + 1
		}
		d.destinations = r
	}
	if known, ok := r.links[ref]; ok {
		return known, nil
	}
	r.ctx, r.stop = ctx, nil
	answer := r.link(ref)
	if err := r.stopped(); err != nil {
		return LinkAnnotation{}, err
	}
	r.links[ref] = answer
	return answer, nil
}

func (r *destinationReader) link(ref pdf.Ref) LinkAnnotation {
	v, why := r.resolve(reference(ref))
	switch {
	case why != "":
		return LinkAnnotation{Why: why}
	case v.Kind == "":
		return LinkAnnotation{Why: WhyMissing}
	case v.Kind != "dictionary":
		return LinkAnnotation{Link: Absent}
	}
	annotation := r.newDict(v)
	subtype, why := r.get(annotation, "Subtype", "name")
	switch {
	case why != "":
		return LinkAnnotation{Why: why}
	case subtype.Name != "Link":
		return LinkAnnotation{Link: Absent}
	}
	link := LinkAnnotation{Link: Present}
	unknown := func(why string) LinkAnnotation {
		link.Why = why
		return link
	}
	follow := func(raw value) LinkAnnotation {
		answer := r.destination(raw)
		link.Destination, link.Why, link.MayWork = answer.destination, answer.why, link.MayWork || answer.mayWork
		if link.Structure == nil {
			link.Structure = answer.structure
		}
		return link
	}
	action, why := r.get(annotation, "A", "dictionary")
	if why != "" {
		return unknown(why)
	}
	if action.Kind != "" {
		entries := r.newDict(action)
		kind, why := r.get(entries, "S", "name")
		switch {
		case why != "":
			return unknown(why)
		case kind.Kind == "":
			return unknown(WhyActionTypeMissing)
		}
		link.Action = kind.Name
		if kind.Name == "GoTo" {
			next, why := r.get(entries, "Next")
			link.Chained = why != "" || next.Kind != ""
			link.Structure, link.MayWork = r.structure(entries)
			to, why := r.get(entries, "D")
			switch {
			case why != "":
				return unknown(why)
			case to.Kind == "":
				return unknown(WhyDestinationMissing)
			}
			return follow(to)
		}
	}
	own, why := r.get(annotation, "Dest")
	switch {
	case why != "":
		return unknown(why)
	case own.Kind == "":
		return link
	}
	return follow(own)
}

// structure reads the structure destination in SD of a go-to action or a named
// destination. Found is also set when there is something else in its place.
func (r *destinationReader) structure(d dict) (element *pdf.Ref, found bool) {
	v, why := r.get(d, "SD", "array")
	if len(v.Array) > 0 {
		first, _ := r.resolve(v.Array[0], "dictionary")
		element = first.ref
	}
	return element, why != "" || v.Kind != ""
}

// destination reads a D or Dest value: an explicit destination, or the name or
// string that a destination is known by (12.3.2.3).
func (r *destinationReader) destination(v value) destinationAnswer {
	switch v.Kind {
	case "array":
		return r.explicit(v.Array)
	case "name":
		answer := r.byName(v.Name)
		answer.mayWork = answer.mayWork || answer.why == WhyDestinationNotFound && r.byString(v.Name).leads()
		return answer
	case "string":
		if len(v.Bytes) > maxDestinationName {
			return destinationAnswer{why: WhyLongName}
		}
		var key stringData
		if len(v.Bytes) > 0 {
			key = stringData{&v.Bytes[0], len(v.Bytes)}
		}
		if answer, ok := r.strings[key]; ok {
			return answer
		}
		answer := r.byString(string(v.Bytes))
		answer.mayWork = answer.mayWork || answer.why == WhyDestinationNotFound && r.byName(string(v.Bytes)).leads()
		if r.stopped() == nil {
			r.strings[key] = answer
		}
		return answer
	}
	return destinationAnswer{why: WhyWrongType}
}

// byName looks a name up in the Dests dictionary of the catalog.
func (r *destinationReader) byName(name string) destinationAnswer {
	if len(name) > maxName {
		return destinationAnswer{why: WhyLongName}
	}
	catalog, why := r.catalog()
	if why != "" {
		return destinationAnswer{why: why}
	}
	dests, why := r.get(catalog, "Dests", "dictionary")
	if why != "" {
		return destinationAnswer{why: why}
	}
	entries := r.newDict(dests)
	if entries.duplicates[name] {
		return destinationAnswer{why: WhyDestinationAmbiguous}
	}
	raw, ok := entries.entries[name]
	if !ok {
		return destinationAnswer{why: WhyDestinationNotFound}
	}
	return r.named(raw)
}

// byString looks a string up in the Dests name tree of the catalog.
func (r *destinationReader) byString(name string) destinationAnswer {
	if r.tree == nil {
		tree := r.readNameTree()
		if r.stopped() != nil {
			return destinationAnswer{}
		}
		r.tree = tree
	}
	raw, ok := r.tree.values[name]
	switch {
	case r.tree.ambiguous[name]:
		return destinationAnswer{why: WhyDestinationAmbiguous}
	case !ok:
		return destinationAnswer{why: cmp.Or(r.tree.why, WhyDestinationNotFound)}
	}
	return r.named(raw)
}

// named reads the value of a named destination: the array, or a dictionary with
// the array in D, and perhaps a structure destination in SD.
func (r *destinationReader) named(raw pdf.SyntaxValue) destinationAnswer {
	var structure *pdf.Ref
	mayWork := false
	v, why := r.resolve(raw, "array", "dictionary")
	if why == "" && v.Kind == "dictionary" {
		d := r.newDict(v)
		structure, mayWork = r.structure(d)
		v, why = r.get(d, "D", "array")
	}
	var answer destinationAnswer
	switch {
	case why != "":
		answer.why = why
	case v.Kind == "":
		answer.why = WhyDestinationMissing
	default:
		answer = r.explicit(v.Array)
	}
	answer.mayWork = answer.mayWork || mayWork
	if structure != nil {
		answer.structure = structure
	}
	return answer
}

func (r *destinationReader) explicit(array []pdf.SyntaxValue) destinationAnswer {
	invalid := destinationAnswer{why: WhyDestinationInvalid}
	if len(array) < 2 {
		return invalid
	}
	page, why := r.resolve(array[0])
	switch {
	case why != "":
		return destinationAnswer{why: why}
	case page.ref == nil || r.pages[*page.ref] == 0:
		answer := destinationAnswer{why: WhyDestinationPage, mayWork: page.Kind == "integer"}
		if page.Kind == "dictionary" {
			answer.structure = page.ref
		}
		return answer
	}
	fit, why := r.resolve(array[1], "name")
	if why != "" {
		return destinationAnswer{why: why}
	}
	out := &Destination{Page: r.pages[*page.ref], Fit: fit.Name}
	var operands []**float64
	switch fit.Name {
	case "XYZ": // zoom does not say where on the page
		operands = []**float64{&out.Left, &out.Top}
	case "FitH", "FitBH":
		operands = []**float64{&out.Top}
	case "FitV", "FitBV":
		operands = []**float64{&out.Left}
	case "FitR":
		operands = []**float64{&out.Left, &out.Bottom, &out.Right, &out.Top}
	case "Fit", "FitB":
	default:
		return invalid
	}
	if len(array) < 2+len(operands) {
		return invalid
	}
	for i, operand := range operands {
		v, why := r.resolve(array[2+i])
		if why != "" {
			return destinationAnswer{why: why}
		}
		if v.Kind == "" && fit.Name != "FitR" { // null keeps the current value
			continue
		}
		number, ok := syntaxNumber(v.SyntaxValue)
		if !ok || math.IsNaN(number) || math.IsInf(number, 0) {
			return invalid
		}
		*operand = &number
	}
	return destinationAnswer{destination: out}
}

func (r *destinationReader) catalog() (dict, string) {
	if r.doc.CatalogRef == nil {
		return dict{}, WhyMissing
	}
	v, why := r.resolve(reference(*r.doc.CatalogRef), "dictionary")
	if why == "" && v.Kind == "" {
		why = WhyMissing
	}
	if why != "" {
		return dict{}, why
	}
	return r.newDict(v), ""
}

// readNameTree reads all entries at once. The Limits entries are not relied on.
func (r *destinationReader) readNameTree() *nameTree {
	t := &nameTree{values: map[string]pdf.SyntaxValue{}, ambiguous: map[string]bool{}}
	note := func(why string) { t.why = cmp.Or(t.why, why) }
	catalog, why := r.catalog()
	if why != "" {
		note(why)
		return t
	}
	names, why := r.get(catalog, "Names", "dictionary")
	if why != "" {
		note(why)
		return t
	}
	dests, why := r.get(r.newDict(names), "Dests", "dictionary")
	if why != "" {
		note(why)
		return t
	}
	if dests.Kind == "" {
		return t
	}
	type node struct {
		raw   pdf.SyntaxValue
		depth int
	}
	root := dests.SyntaxValue
	if dests.ref != nil {
		root = reference(*dests.ref)
	}
	stack := []node{{raw: root}}
	seen := map[pdf.Ref]bool{}
	count, keys := 0, 0
	for len(stack) > 0 && r.stopped() == nil {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		v, why := r.resolve(next.raw, "dictionary")
		if why == "" && v.Kind == "" {
			why = WhyBadKid
		}
		if why != "" {
			note(why)
			continue
		}
		if v.ref != nil {
			if seen[*v.ref] {
				note(WhyKidLoop)
				continue
			}
			seen[*v.ref] = true
		}
		d := r.newDict(v)
		entries, why := r.get(d, "Names", "array")
		note(why)
		kids, why := r.get(d, "Kids", "array")
		note(why)
		if count += 1 + len(entries.Array) + len(kids.Array); count > maxNodes {
			note(WhyNodeLimit)
			break
		}
		if len(entries.Array)%2 != 0 {
			note(WhyDestinationInvalid)
		}
		for i := 0; i+1 < len(entries.Array) && r.stopped() == nil; i += 2 {
			key, why := r.resolve(entries.Array[i], "string")
			switch {
			case why != "" || key.Kind == "":
				note(cmp.Or(why, WhyWrongType))
			case len(key.Bytes) > maxDestinationName || keys+len(key.Bytes) > maxDestinationKeys:
				note(WhyDestinationTreeLimit)
			default:
				keys += len(key.Bytes)
				name := string(key.Bytes)
				if _, twice := t.values[name]; twice {
					t.ambiguous[name] = true
				}
				t.values[name] = entries.Array[i+1]
			}
		}
		if next.depth == maxDepth && len(kids.Array) > 0 {
			note(WhyDepthLimit)
			continue
		}
		for _, kid := range kids.Array {
			stack = append(stack, node{kid, next.depth + 1})
		}
	}
	return t
}
