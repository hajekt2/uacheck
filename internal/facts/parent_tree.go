package facts

import (
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

// parentTree has the content that ParentTree leads to an element with an ActualText (ISO
// 32000-1, 14.7.4.4). It is the way back from content to its element, and the K entries say
// which content an element has. Where only ParentTree names an element with an ActualText,
// the two disagree, and the standard does not say which one a reader follows.
type parentTree struct {
	*source
	elements map[pdf.Ref]pdf.TextReplacement // of the structure tree, and others once they are read
	linked   map[parentLink]bool
	// named has the element that a link leads to, zero when it is no object of its own or two
	// entries of the key differ.
	named  map[parentLink]pdf.Ref
	unsure bool // some of its keys could not be read
	keys   map[parentOwner]parentKey
	texts  actualTexts // also for the property lists of marked content
}

// parentLink is a key in ParentTree with an MCID, or with wholeObject. A key that could not
// be read has wholeEntry.
type parentLink struct {
	key  int64
	mcid int
}

const wholeEntry = -2

// parentOwner is an object with StructParent or StructParents. A form can have both.
type parentOwner struct {
	ref   pdf.Ref
	entry string
}

type parentKey struct {
	key         int64
	none, known bool
}

func readParentTree(s *source, tree *Tree, elements []pdf.TextReplacement) *parentTree {
	p := &parentTree{source: s, elements: map[pdf.Ref]pdf.TextReplacement{}, linked: map[parentLink]bool{}, named: map[parentLink]pdf.Ref{}, keys: map[parentOwner]parentKey{},
		texts: actualTexts{left: maxActualTextBytes, known: map[pdf.Ref]pdf.TextReplacement{}}}
	for i, e := range tree.Elements {
		if e.Ref != nil {
			p.elements[*e.Ref] = elements[i]
		}
	}
	catalog, _ := s.resolve(pdf.SyntaxValue{Kind: "reference", Ref: s.doc.CatalogRef}, "dictionary")
	root, why := s.get(s.newDict(catalog), "StructTreeRoot", "dictionary")
	if why != "" || root.Kind == "" { // the tree has a gap then, or there is none
		return p
	}
	d := s.newDict(root)
	p.unsure = d.duplicates["ParentTree"]
	p.walk(d.entries["ParentTree"])
	return p
}

// walk goes through the nodes of the number tree (ISO 32000-1, 7.9.7).
func (p *parentTree) walk(top pdf.SyntaxValue) {
	nodes, seen, count := []pdf.SyntaxValue{top}, map[pdf.Ref]bool{}, 0
	for len(nodes) > 0 && p.stopped() == nil {
		node, why := p.resolve(nodes[len(nodes)-1], "dictionary")
		nodes = nodes[:len(nodes)-1]
		if node.ref != nil {
			if seen[*node.ref] {
				continue
			}
			seen[*node.ref] = true
		}
		d := p.newDict(node)
		kids, kidsWhy := p.get(d, "Kids", "array")
		numbers, numbersWhy := p.get(d, "Nums", "array")
		p.unsure = p.unsure || why != "" || kidsWhy != "" || numbersWhy != ""
		if count += 1 + len(kids.Array) + len(numbers.Array); count > maxNodes {
			p.unsure = true
			return
		}
		nodes = append(nodes, kids.Array...)
		for i := 0; i+1 < len(numbers.Array); i += 2 {
			key, why := p.resolve(numbers.Array[i], "integer")
			if why != "" || key.Kind == "" {
				p.unsure = true
				continue
			}
			if count += p.entry(*key.Integer, numbers.Array[i+1]); count > maxNodes {
				p.unsure = true
				return
			}
		}
	}
}

// entry reads the value of a key and returns how many elements it names.
func (p *parentTree) entry(key int64, raw pdf.SyntaxValue) int {
	if raw.Kind == "reference" && raw.Ref != nil {
		if _, known := p.elements[*raw.Ref]; known {
			p.link(parentLink{key, wholeObject}, raw)
			return 1
		}
	}
	v, why := p.resolve(raw, "array", "dictionary")
	switch {
	case why != "" && why != WhyWrongType: // another type is no element
		p.linked[parentLink{key, wholeEntry}] = true
	case v.Kind == "dictionary":
		p.link(parentLink{key, wholeObject}, raw)
	}
	for mcid, item := range v.Array {
		p.link(parentLink{key, mcid}, item)
	}
	return len(v.Array)
}

func (p *parentTree) link(l parentLink, element pdf.SyntaxValue) {
	var ref pdf.Ref
	if element.Kind == "reference" && element.Ref != nil {
		ref = *element.Ref
	}
	if before, known := p.named[l]; known && before != ref {
		ref = pdf.Ref{}
	}
	p.named[l] = ref
	if p.element(element) != pdf.NotReplaced {
		p.linked[l] = true
	}
}

// element looks for an ActualText on an element and what is above it.
func (p *parentTree) element(raw pdf.SyntaxValue) pdf.TextReplacement {
	var path []pdf.Ref
	answer := pdf.ReplacementUnknown // when it does not end
	for range 64 {
		if raw.Kind == "reference" && raw.Ref != nil {
			if known, found := p.elements[*raw.Ref]; found {
				answer = known
				break
			}
			path = append(path, *raw.Ref)
		}
		v, why := p.resolve(raw, "dictionary")
		if why != "" {
			break
		}
		d := p.newDict(v)
		if answer = p.texts.of(p.source, d); answer != pdf.NotReplaced {
			break
		}
		parent, why := p.get(d, "P", "dictionary")
		if why == "" && parent.Kind == "" { // the root has none
			break
		}
		if answer = pdf.ReplacementUnknown; why != "" {
			break
		}
		if raw = parent.SyntaxValue; parent.ref != nil {
			raw = reference(*parent.ref)
		}
	}
	for _, ref := range path {
		p.elements[ref] = answer
	}
	return answer
}

func (p *parentTree) any() bool { return len(p.linked) > 0 || p.unsure }

// mayReplace says whether ParentTree leads from content in this page, stream or annotation
// to an ActualText. The entry has its key.
func (p *parentTree) mayReplace(owner pdf.Ref, entry string, mcid int) bool {
	if !p.any() {
		return false
	}
	k := p.key(owner, entry)
	return !k.none && (p.unsure || !k.known || p.linked[parentLink{k.key, mcid}] || p.linked[parentLink{k.key, wholeEntry}])
}

// only returns the element that ParentTree leads to from some content, when that is certain.
func (p *parentTree) only(owner pdf.Ref, entry string, mcid int) (pdf.Ref, bool) {
	k := p.key(owner, entry)
	if p.unsure || !k.known || p.linked[parentLink{k.key, wholeEntry}] {
		return pdf.Ref{}, false
	}
	element := p.named[parentLink{k.key, mcid}]
	return element, element != pdf.Ref{}
}

// key reads the entry of an object with its key in ParentTree.
func (p *parentTree) key(owner pdf.Ref, entry string) parentKey {
	place := parentOwner{owner, entry}
	k, seen := p.keys[place]
	if !seen {
		v, why := p.resolve(reference(owner), "dictionary", "stream")
		key, keyWhy := p.get(p.newDict(v), entry, "integer")
		k = parentKey{none: why == "" && keyWhy == "" && key.Kind == "", known: key.Integer != nil}
		if k.known {
			k.key = *key.Integer
		}
		p.keys[place] = k
	}
	return k
}

// annotation joins what the elements that list an annotation say about it with the element
// that ParentTree leads to from it. A replacement needs the two to agree, or ParentTree to
// have nothing for it. When only ParentTree has one, nothing is certain.
func (p *parentTree) annotation(owner pdf.Ref, listed []*Element, answer pdf.TextReplacement) pdf.TextReplacement {
	may := p.mayReplace(owner, "StructParent", wholeObject)
	if answer == pdf.Replaced {
		k := p.key(owner, "StructParent")
		element, named := p.named[parentLink{k.key, wholeObject}]
		if k.known && named {
			same := slices.ContainsFunc(listed, func(e *Element) bool { return e.Ref != nil && *e.Ref == element })
			if !same || p.unsure || p.linked[parentLink{k.key, wholeEntry}] {
				return pdf.ReplacementUnknown
			}
			return answer
		}
	}
	if may {
		return pdf.ReplacementUnknown
	}
	return answer
}
