package facts

import "strings"

// Values of Element.TypeWhy for a type that is known to have no standard
// equivalent. All other values are reasons why the type is not known.
const (
	NotMapped   = "type-not-mapped"
	RoleMapLoop = "role-map-loop"
)

// standardTypes are the standard structure types of ISO 32000-1, 14.8.4.
var standardTypes = func() map[string]bool {
	types := map[string]bool{}
	for _, name := range strings.Fields(`
		Document Part Art Sect Div BlockQuote Caption TOC TOCI Index NonStruct Private
		P H H1 H2 H3 H4 H5 H6 L LI Lbl LBody Table TR TH TD THead TBody TFoot
		Span Quote Note Reference BibEntry Code Link Annot Ruby RB RT RP Warichu WT WP
		Figure Formula Form`) {
		types[name] = true
	}
	return types
}()

// inlineTypes continue the line of text they stand in (ISO 32000-1, 14.8.4.4).
var inlineTypes = map[string]bool{
	"Span": true, "Quote": true, "Note": true, "Reference": true, "BibEntry": true, "Code": true, "Link": true,
	"Annot": true, "Ruby": true, "RB": true, "RT": true, "RP": true, "Warichu": true, "WT": true, "WP": true,
}

// IsStandardStructureType reports whether name is one of the 49 standard
// structure types defined in ISO 32000-1:2008, 14.8.4. Numbered headings above
// H6 (ISO 14289-1, 7.4.3) are not standard ISO 32000-1 types.
func IsStandardStructureType(name string) bool { return standardTypes[name] }

// IsDeepHeadingType reports whether name is a numbered heading above H6 as
// defined in ISO 14289-1, 7.4.3 (H7, H8, ...).
func IsDeepHeadingType(name string) bool { return deepHeading(name) }

// deepHeading reports a heading type above H6. ISO 14289-1, 7.4.3 defines H7
// and up as headings of their own, whatever the role map says about them.
func deepHeading(name string) bool {
	digits, ok := strings.CutPrefix(name, "H")
	if !ok || digits == "" || digits[0] == '0' || digits < "7" && len(digits) == 1 {
		return false
	}
	return strings.Trim(digits, "0123456789") == ""
}

// IsHeading reports whether the element is H or a numbered heading of any level.
func (e *Element) IsHeading() bool {
	name := e.Type
	return name == "H" || len(name) == 2 && name[0] == 'H' && name[1] >= '1' && name[1] <= '6' || deepHeading(name)
}

// IsNumberedHeading reports whether the element is H1 or up. ISO 14289-1, 7.4.3 sets
// no limit.
func (e *Element) IsNumberedHeading() bool { return e.IsHeading() && e.Type != "H" }

type role struct{ name, why string }

// roleMap finds the standard type an element's own type stands for.
type roleMap struct {
	source  *source
	entries dict
	why     string // the whole map is unknown
	targets map[string]role
}

func newRoleMap(s *source, root dict) roleMap {
	m := roleMap{source: s, targets: map[string]role{}}
	v, reason := s.get(root, "RoleMap", "dictionary")
	m.entries, m.why = s.newDict(v), reason
	return m
}

// resolve applies the role map to the type of an element. An element's type is
// always mapped, even a standard one (ISO 32000-1, 14.7.3, note 3). PDF/UA
// forbids to remap a standard type (ISO 14289-1, 7.1); a file that does so still
// means the type it maps to. From there on the chain ends at the first standard
// type. A heading from H7 up keeps its level, but only a role map that can be
// read shows that.
func (m *roleMap) resolve(name string) (string, string) {
	if standardTypes[name] || deepHeading(name) {
		next, r := m.next(name)
		switch {
		case r.why == NotMapped, r.why == "" && deepHeading(name):
			return name, ""
		case r.why != "":
			return "", r.why
		case next == name:
			return name, ""
		}
		name = next
	}
	r := m.target(name)
	return r.name, r.why
}

// next makes one step through the role map.
func (m *roleMap) next(name string) (string, role) {
	if m.why != "" {
		return "", role{why: m.why}
	}
	v, reason := m.source.get(m.entries, name, "name")
	switch {
	case reason != "":
		return "", role{why: reason}
	case v.Kind == "":
		return "", role{why: NotMapped}
	case len(v.Name) > maxName:
		return "", role{why: WhyLongName}
	}
	return v.Name, role{}
}

// target follows the chain from name. Every name on it gets the same answer, so
// a long chain is walked once.
func (m *roleMap) target(name string) role {
	var chain []string
	var result role
	for {
		if standardTypes[name] || deepHeading(name) {
			result = role{name: name}
			break
		}
		if known, ok := m.targets[name]; ok {
			result = known
			break
		}
		// Until the end is known, meeting the name again means a loop.
		m.targets[name] = role{why: RoleMapLoop}
		chain = append(chain, name)
		var stop role
		if name, stop = m.next(name); stop.why != "" {
			result = stop
			break
		}
	}
	for _, member := range chain {
		m.targets[member] = result
	}
	return result
}
