package facts

import (
	"slices"

	"ua1.dev/uacheck/internal/pdf"
)

// Element is one structure element (ISO 32000-1, Table 323). It implements
// rule.Target.
type Element struct {
	// OriginalType is the S entry as written.
	OriginalType string
	// Type is the standard type it stands for: OriginalType after the role map,
	// or a heading type from H7 up. It is empty in two different cases, which
	// only TypeWhy tells apart. With NotMapped or RoleMapLoop it is known that
	// there is no standard type. With any other reason the type is not known: the
	// element may be of any type, and it has a gap.
	//
	// It answers what the element acts as, not whether the role map is allowed:
	// a rule about the role map has to read the map itself.
	Type    string
	TypeWhy string

	// sourceTypeWhy records a reason when the element's own S entry could not be
	// read (as opposed to RoleMap resolution failure).
	sourceTypeWhy string

	// Parent is nil for a top-level element.
	Parent *Element
	// Children are the child elements and Content the content items of this
	// element itself, each in document order. When either list may be
	// incomplete, Gap says so.
	Children []*Element
	Content  []*Content

	// The entries of the element itself. Nothing is inherited. ID is a byte
	// string, the others are text.
	Alt, ActualText, E, Lang, ID Entry

	// Ref is the object of the element, nil when it is written inside its parent.
	Ref *pdf.Ref

	tree    *Tree
	index   int  // in Tree.Elements
	hidden  bool // see Hidden
	again   bool // see ListedAgain
	twice   bool // see ListedTwice
	looped  bool // see ListedInItself
	missing int  // see HasEveryChild
	stretch int  // counts the breaks in the sequence of numbered headings up to here
	page    int  // named by Pg, 0 when not known
	entries dict // of the element itself
	ownGap  *Gap // without those below it
	gap     *Gap
	// The content of the element and everything below it, in Tree.contents.
	contentStart, contentEnd int
	dropped                  *Content // see DroppedContent
}

// Entry is a string entry of an element.
type Entry struct {
	State State
	// Value is set when the entry is present. It may be empty.
	Value string
	// Readable says whether a text has a character that somebody can read. It is
	// worked out once for a string that many share, and never for a byte string.
	Readable bool
	// Why is the reason when the entry is unknown. A present entry has
	// WhyBadText when bytes that stand for no character became U+FFFD. Then a
	// value that is not empty may still hold no readable character.
	Why string

	// nulOnly is true when a PDFDocEncoding string failed decoding solely because
	// it contained NUL (0x00) bytes alongside optional whitespace.
	nulOnly bool
	// hasLangEscape is true when a decoded Unicode text string contained one or
	// more inline language escape sequences (ISO 32000-1, 7.9.2.2).
	hasLangEscape bool
	// blankState caches IsBlankText(Value) once per shared non-empty,
	// non-readable, well-decoded text string inside stringEntry so repeated
	// checks do not rescan large blank or default-ignorable strings:
	// 0 = unchecked (or trivial via Value=="" / Readable), 1 = blank, 2 = non-blank.
	blankState uint8
}

const (
	entryBlankUnchecked uint8 = iota
	entryBlank
	entryNonBlank
)

// ContentKind is what a content item refers to.
type ContentKind int

const (
	// MarkedContent is a marked-content sequence.
	MarkedContent ContentKind = iota
	Annotation
	XObject
	// OtherObject is a referenced object that is neither, or cannot be read.
	OtherObject
)

// Content is one content item of an element (ISO 32000-1, 14.7.4).
type Content struct {
	Kind ContentKind
	// Page is 1-based. Zero means the file does not name a page of the document.
	Page int
	// MCID identifies marked content on the page, or in Stream when that is set.
	MCID   int
	Stream *pdf.Ref
	// Object is the referenced annotation, XObject or other object.
	Object *pdf.Ref

	element *Element
	index   int // in Tree.contents, -1 for DroppedContent
}

// Gap returns the first gap at or below the element, or nil when the types,
// children and content items of the whole branch are known. A string entry or an
// attribute that cannot be read is not a gap: it says so itself.
func (e *Element) Gap() *Gap { return e.gap }

// ChildrenKnown reports whether Children has every element that this one lists, as
// often as it does. The type of a child may still be unknown.
func (e *Element) ChildrenKnown() bool { return e.ownGap == nil || !e.ownGap.Hides }

// HasEveryChild reports the same, but does not mind a child that this element lists
// more than once: it has a ListedTwice child then, and Children has that only once.
func (e *Element) HasEveryChild() bool { return e.missing == 0 }

// DroppedContent stands for the content items that this element itself lists, but Content
// lacks, because a reference is too damaged to say which content it means. It is nil when
// there are none. As the target of a finding it has the place of the element, but no page,
// marked content or text. What may be an element, and not content, does not count: that
// is a gap that Hides.
func (e *Element) DroppedContent() *Content { return e.dropped }

// TypeUnknown reports whether the element may be of any type. One that is known to
// have no standard type is not meant.
func (e *Element) TypeUnknown() bool {
	return e.TypeWhy != "" && e.TypeWhy != NotMapped && e.TypeWhy != RoleMapLoop
}

// SourceType returns the element's written S name, or a reason why the S entry
// itself could not be read. Unlike Type and TypeWhy, it does not apply RoleMap.
func (e *Element) SourceType() (string, string) {
	return e.OriginalType, e.sourceTypeWhy
}

// Hidden reports whether the element is somewhere below a Private element, where
// types are not to be interpreted (ISO 32000-1, Table 333), or below one of
// unknown type, which may be Private.
func (e *Element) Hidden() bool { return e.hidden }

// ListedAgain reports whether another element, or the root, lists this one too.
// Parent is the one that comes first in document order, and only that one has it
// among its Children. A place in a Private element does not count, unless
// something around it there is listed elsewhere too. Elements in an array of kids
// that is listed again count as well, whoever lists it.
func (e *Element) ListedAgain() bool { return e.again }

// ListedTwice reports whether Parent lists the element more than once. Children has
// it once.
func (e *Element) ListedTwice() bool { return e.twice }

// ListedInItself reports whether the element, or one that it lists, leads back to it.
func (e *Element) ListedInItself() bool { return e.looped || e.Parent != nil && e.Parent.looped }

// NumberedHeadingsKnownSince reports whether Elements has every numbered heading
// between an earlier element and this one, apart from those that are Hidden. The
// start of the tree is meant when earlier is nil. One may be missing where a kid
// could not be read, where the type of an element is not known, and where a kid is
// listed that Elements has in another place, with a numbered heading at or below it.
// The heading in that other place is not certain either, so nothing is known from
// before it to it, and from it to after it.
func (e *Element) NumberedHeadingsKnownSince(earlier *Element) bool {
	return earlier == nil && e.stretch == 0 || earlier != nil && e.stretch == earlier.stretch
}

// Attribute is the value an attribute object gives.
type Attribute struct {
	State State
	// Value is resolved, and so are the members when it is an array.
	Value pdf.SyntaxValue
	// Why is the reason when the attribute is unknown.
	Why string
}

// Attribute looks up a structure attribute such as "Table", "Scope". The A entry
// takes precedence over the classes in C (ISO 32000-1, 14.7.5.2). Nothing is
// inherited and no default is applied (14.8.5.3). It reads from the document, so
// look at Tree.Err afterwards: after a stop, an answer may be unknown for that
// reason only.
func (e *Element) Attribute(owner, name string) Attribute {
	for _, key := range []string{"A", "C"} {
		if a := e.tree.attribute(e.entries, key, attributeKey{holder: key, owner: owner, name: name}); a.State != Absent {
			return a
		}
	}
	return Attribute{State: Absent}
}

// attributeKey names a result that is kept. Any number of elements may share an
// array, and reading it for each would make a small file slow. The array is
// identified by its first member, as in source.duplicates.
type attributeKey struct {
	// holder is "A", "C", or "class" for an entry of the class map. It is empty
	// for the value of an attribute.
	holder      string
	array       *pdf.SyntaxValue
	owner, name string
	// shared is set below a reference and in the class map. Everything else
	// belongs to one element, and keeping it would only cost memory.
	shared bool
}

func (t *Tree) once(array []pdf.SyntaxValue, key attributeKey, read func() Attribute) Attribute {
	if len(array) == 0 || !key.shared {
		return read()
	}
	key.array = &array[0]
	a, known := t.attributes[key]
	if !known {
		if a = read(); t.source.stopped() == nil {
			t.attributes[key] = a
		}
	}
	return a
}

// attribute looks in the attribute objects or, for C, in the classes that an
// entry holds: one, or an array of them.
func (t *Tree) attribute(d dict, entry string, key attributeKey) Attribute {
	kinds := []string{"array", "dictionary", "stream"}
	if key.holder == "C" {
		kinds = []string{"array", "name"}
	}
	v, reason := t.source.get(d, entry, kinds...)
	key.shared = key.shared || v.ref != nil
	switch {
	case reason != "":
		return Attribute{Why: reason}
	case v.Kind == "":
		return Attribute{State: Absent}
	case v.Kind != "array":
		return t.member(v, key)
	}
	return t.once(v.Array, key, func() Attribute { return t.members(v.Array, kinds[1:], key) })
}

// members combines what the members of an array say. In A and C, but not in the
// class map, a revision number may follow each member (ISO 32000-1, 14.7.5.3). It
// is not compared with the R entry of the element: an older one only says that
// the attributes may be out of date.
func (t *Tree) members(array []pdf.SyntaxValue, kinds []string, key attributeKey) Attribute {
	found := Attribute{State: Absent}
	number := false // may follow
	for _, raw := range array {
		member, reason := t.source.resolve(raw)
		if member.Kind == "integer" && number {
			number = false
			continue
		}
		number = false
		switch {
		case reason != "": // it may give the attribute another value
			return Attribute{Why: reason}
		case member.Kind == "":
			continue
		case !slices.Contains(kinds, member.Kind):
			return Attribute{Why: WhyWrongType}
		}
		number = key.holder != "class"
		a := t.member(member, key)
		switch {
		case a.State == Unknown:
			return a
		case a.State == Present && found.State == Present:
			// Neither of two values wins. The order of the objects in A has no
			// meaning (ISO 32000-1, 14.7.5.1), and for classes the standard does
			// not say what happens (14.7.5.2).
			return Attribute{Why: WhyConflict}
		case a.State == Present:
			found = a
		}
	}
	return found
}

// member looks in one attribute object, or in the class with that name.
func (t *Tree) member(v value, key attributeKey) Attribute {
	if v.Kind == "name" {
		switch {
		case len(v.Name) > maxName:
			return Attribute{Why: WhyLongName}
		case t.classesWhy != "":
			return Attribute{Why: t.classesWhy}
		}
		key.holder, key.shared = "class", true
		return t.attribute(t.classes, v.Name, key)
	}
	d := t.source.newDict(v)
	owner, reason := t.source.get(d, "O", "name")
	if reason != "" {
		return Attribute{Why: reason}
	}
	if owner.Name != key.owner {
		return Attribute{State: Absent}
	}
	a, reason := t.source.get(d, key.name)
	switch {
	case reason != "":
		return Attribute{Why: reason}
	case a.Kind == "":
		return Attribute{State: Absent}
	}
	shared := key.shared || v.ref != nil || a.ref != nil
	return t.once(a.Array, attributeKey{shared: shared}, func() Attribute { return t.resolveMembers(a.SyntaxValue) })
}

func (t *Tree) resolveMembers(v pdf.SyntaxValue) Attribute {
	copied := false
	for i, raw := range v.Array {
		member, reason := t.source.resolve(raw)
		if reason != "" {
			return Attribute{Why: reason}
		}
		if raw.Kind != "reference" {
			continue
		}
		if member.Kind == "" {
			member.Kind = "null" // as it is written for a direct member
		}
		if !copied { // the array belongs to the document
			v.Array, copied = slices.Clone(v.Array), true
		}
		v.Array[i] = member.SyntaxValue
	}
	return Attribute{State: Present, Value: v}
}
