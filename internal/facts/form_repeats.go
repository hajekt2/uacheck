package facts

import (
	"maps"
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

// resourcesID tells resource dictionaries apart. The document keeps its values, so the first key
// identifies a direct one. An empty one has no ID, and no names either.
type resourcesID struct {
	ref   pdf.Ref
	first *string
}

func idOf(resources value) resourcesID {
	switch {
	case resources.ref != nil:
		return resourcesID{ref: *resources.ref}
	case len(resources.Keys) > 0:
		return resourcesID{first: &resources.Keys[0]}
	}
	return resourcesID{}
}

type choiceKey struct {
	resources  resourcesID
	kind, name string
}

// choice is a pattern, font or graphics state that content chooses by its name in Resources.
type choice struct {
	choiceKey
	page int // the first one
	from cachedResources
}

// choices are those of all contents that one reader reads, each once.
type choices struct {
	list  []choice
	noted map[choiceKey]bool
	left  int // how many more can be noted
}

// choose notes the name that an operator has at a position. What it stands for is read later,
// apart from the content of pages.
func (r *contentMarkingReader) choose(page int, kind string, from cachedResources, scanner *pdf.ContentScanner, operands []pdf.ContentValue, at int) {
	if r.rootState == Absent || r.choices == nil || at < 0 || at >= len(operands) || operands[at].Kind != pdf.KindName {
		return
	}
	r.out.forms.lookUp(from)
	key := choiceKey{from.id, kind, scanner.Name(operands[at])}
	switch {
	case from.why != "":
		r.out.forms.gap(page, from.why, 0)
	case from.id == resourcesID{} || r.choices.noted[key]:
	case r.choices.left <= 0:
		r.out.forms.gap(page, WhyContentLimit, 0)
	default:
		r.choices.left--
		r.choices.noted[key] = true
		r.choices.list = append(r.choices.list, choice{key, page, from})
	}
}

// drawingKey is a stream as repeated reads it. A glyph has the resources of its font.
type drawingKey struct {
	stream    pdf.Ref
	form      bool
	resources resourcesID
}

// repeated reads the tiling patterns, glyphs of Type 3 fonts and soft masks that the choices of
// pages and appearances lead to, each once, and those that these choose in turn. It calls note for
// each form in them.
func (r *appearanceReader) repeated(ofPages *choices, note func(*formMark)) {
	drawn, fonts := map[drawingKey]bool{}, map[resourcesID]bool{}
	spend := func(page int) bool {
		if r.steps--; r.steps <= 0 {
			r.budgetHit = true
			r.gaps.gap(page, WhyContentLimit, 0)
		}
		return r.stopped() == nil && !r.budgetHit
	}
	for i := 0; i < len(ofPages.list)+len(r.choices.list); i++ { // the second list grows
		var c choice
		if i < len(ofPages.list) {
			c = ofPages.list[i]
		} else if c = r.choices.list[i-len(ofPages.list)]; ofPages.noted[c.choiceKey] {
			continue
		}
		if !spend(c.page) {
			return
		}
		get := func(d dict, key string, kinds ...string) value {
			v, why := r.get(d, key, kinds...)
			if why != "" {
				r.gaps.gap(c.page, why, 0)
			}
			return v
		}
		draw := func(stream value, form bool, own *cachedResources) {
			if stream.ref == nil || stream.Kind != "stream" {
				return
			}
			key := drawingKey{stream: *stream.ref, form: form}
			if own != nil {
				key.resources = own.id
			}
			if drawn[key] || !spend(c.page) {
				return
			}
			drawn[key] = true
			found := r.readOnce(c.page, *stream.ref, form, own)
			for _, g := range found.forms.gaps {
				r.gaps.gap(g.Page, g.Why, g.Later)
			}
			for _, m := range found.forms.list {
				note(m)
			}
			// Each page can have another form by that name, and only one page was looked at.
			if found.forms.ofPage {
				r.gaps.gap(c.page, WhyPartUnreadable, 0)
			}
		}
		font := func(v value) {
			d := r.newDict(v)
			if v.Kind == "" || get(d, "Subtype", "name").Name != "Type3" {
				return
			}
			if fonts[idOf(v)] {
				return
			}
			fonts[idOf(v)] = true
			glyphs, resources := get(d, "CharProcs", "dictionary"), get(d, "Resources", "dictionary")
			var own *cachedResources
			if resources.Kind != "" {
				own = &cachedResources{id: idOf(resources), dict: r.newDict(resources)}
			}
			all := r.newDict(glyphs)
			for _, name := range slices.Sorted(maps.Keys(glyphs.Dict)) {
				if !spend(c.page) {
					return
				}
				draw(get(all, name, "stream"), false, own)
			}
		}
		state := func(v value) {
			d := r.newDict(v)
			if mask := get(d, "SMask", "dictionary", "name"); mask.Kind == "dictionary" {
				draw(get(r.newDict(mask), "G", "stream"), true, nil)
			}
			if chosen := get(d, "Font", "array"); len(chosen.Array) > 0 {
				v, why := r.resolve(chosen.Array[0], "dictionary")
				if why != "" {
					r.gaps.gap(c.page, why, 0)
				}
				font(v)
			}
		}

		named := r.newDict(get(c.from.dict, c.kind, "dictionary"))
		switch c.kind {
		case "Font":
			font(get(named, c.name, "dictionary"))
		case "ExtGState":
			state(get(named, c.name, "dictionary"))
		case "Pattern":
			v := get(named, c.name, "stream", "dictionary")
			draw(v, false, nil)
			if v.Kind == "dictionary" { // a shading pattern
				state(get(r.newDict(v), "ExtGState", "dictionary"))
			}
		}
	}
}
