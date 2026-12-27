package facts

import (
	"cmp"

	"ua1.dev/uacheck/internal/pdf"
)

// structureLinks are the parts of streams other than pages that structure elements list
// themselves (ISO 32000-1, 14.7.4). The parent tree should have them too, but may lack them.
type structureLinks struct {
	marks   map[pdf.Ref]map[int]bool // by stream and marked content identifier
	objects map[pdf.Ref]bool         // that an element has as a whole
	// lost and lostObject are the reasons why there may be more of either.
	lost, lostObject string
}

func (t *Tree) streamLinks() *structureLinks {
	l := &structureLinks{marks: map[pdf.Ref]map[int]bool{}, objects: map[pdf.Ref]bool{}}
	for _, c := range t.contents {
		switch {
		case c.Object != nil:
			l.objects[*c.Object] = true
		case c.Kind == MarkedContent && c.Stream != nil:
			if l.marks[*c.Stream] == nil {
				l.marks[*c.Stream] = map[int]bool{}
			}
			l.marks[*c.Stream][c.MCID] = true
		}
	}
	for _, g := range t.Gaps() {
		// The root may have content that no element has. What looks like an element without a
		// type can be a reference to content that lacks its Type.
		if g.Loses || g.Element == nil || g.Element.DroppedContent() != nil || g.Element.sourceTypeWhy == WhyNoType {
			l.lost = g.Reason
			break
		}
	}
	l.lostObject = l.lost
	if t.openReference {
		l.lostObject = cmp.Or(l.lost, WhyUnreadable)
	}
	return l
}

// mark adds to what the parent tree says about a marked-content sequence in a stream. Without
// links nothing is known about the elements. What the tree lost is left to object, which is asked
// about each form before its marks.
func (l *structureLinks) mark(stream pdf.Ref, frame *mcFrame) {
	switch {
	case l == nil || frame.assoc == Present:
	case frame.numbered && l.marks[stream][frame.number]:
		frame.assoc, frame.assocWhy = Present, ""
	case frame.assoc == Unknown:
	case frame.numberWhy != "":
		frame.assoc, frame.assocWhy = Unknown, frame.numberWhy
	}
}

// object does the same for an XObject as a whole.
func (l *structureLinks) object(ref pdf.Ref, found structAssoc) structAssoc {
	switch {
	case l == nil || found.state == Present:
	case l.objects[ref]:
		return structAssoc{state: Present}
	case found.state == Absent && l.lostObject != "":
		return structAssoc{state: Unknown, why: l.lostObject}
	}
	return found
}
