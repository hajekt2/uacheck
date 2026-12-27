package rule

// Condition is one failure condition of the Matterhorn Protocol that software
// can decide without a person.
type Condition struct {
	ID string `json:"condition"`
	// Clause names the standard too, as in "ISO 14289-1:2014 7.1", outside this
	// package.
	Clause string `json:"clause"`
	// Title says what is wrong with a file that meets the condition.
	Title string `json:"title"`
}

// NotChecked returns the conditions that no rule in the catalogue claims.
func (c *Catalogue) NotChecked() []Condition {
	claimed := make(map[string]bool)
	for _, def := range c.defs {
		for _, id := range def.Conditions {
			claimed[id] = true
		}
	}
	open := []Condition{}
	for _, condition := range machineConditions {
		if !claimed[condition.ID] {
			open = append(open, condition.withStandard())
		}
	}
	return open
}

// LookupCondition returns the condition with the given number.
func LookupCondition(id string) (Condition, bool) {
	for _, condition := range machineConditions {
		if condition.ID == id {
			return condition.withStandard(), true
		}
	}
	return Condition{}, false
}

func (c Condition) withStandard() Condition {
	c.Clause = standardUA1 + " " + c.Clause
	return c
}

// MachineConditionCount is the number of conditions software can decide.
func MachineConditionCount() int { return len(machineConditions) }

// machineConditions follow the numbers of the Matterhorn Protocol 1.1 (PDF
// Association, CC BY 4.0), with shortened wording. Clauses are those of ISO
// 14289-1:2014, and withStandard adds that name. Where the protocol names a wider
// clause, the exact one is used. A visible annotation is not hidden and lies
// inside the crop box. Visible text is not in text rendering mode 3.
var machineConditions = []Condition{
	{"01-003", "7.1", "An artifact is inside tagged content"},
	{"01-004", "7.1", "Tagged content is inside an artifact"},
	{"01-005", "7.1", "Content is neither tagged nor an artifact"},
	{"02-001", "7.1", "A custom structure type does not lead to a standard type"},
	{"02-003", "7.1", "The role map has a loop"},
	{"02-004", "7.1", "A standard structure type is remapped"},
	{"06-001", "7.1", "The document has no XMP metadata"},
	{"06-002", "5", "The metadata has no PDF/UA identifier"},
	{"06-003", "7.1", "The metadata has no title"},
	{"07-001", "7.1", "DisplayDocTitle is missing"},
	{"07-002", "7.1", "DisplayDocTitle is false"},
	{"08-003", "7.1", "Suspects is true"},
	{"09-004", "7.2", "Table elements are nested wrongly"},
	{"09-005", "7.2", "List elements are nested wrongly"},
	{"09-006", "7.2", "Table of contents elements are nested wrongly"},
	{"09-007", "7.2", "Ruby elements are nested wrongly"},
	{"09-008", "7.2", "Warichu elements are nested wrongly"},
	{"10-001", "7.2", "A character code cannot be mapped to Unicode"},
	{"11-001", "7.2", "The language of page text is unknown"},
	{"11-002", "7.2", "The language of alternative, replacement or expansion text is unknown"},
	{"11-003", "7.2", "The language of a bookmark is unknown"},
	{"11-004", "7.2", "The language of an annotation's Contents is unknown"},
	{"11-005", "7.2", "The language of a form field description is unknown"},
	{"11-006", "7.2", "The language of the metadata is unknown"},
	{"13-004", "7.3", "A figure has no alternative or replacement text"},
	{"14-002", "7.4.2", "The first numbered heading is not H1"},
	{"14-003", "7.4.2", "A numbered heading goes down by more than one level"},
	{"14-006", "7.4.4", "A structure element has more than one H child"},
	{"14-007", "7.4.4", "The document mixes H with numbered headings"},
	{"15-003", "7.5", "A header cell has no Scope and the table does not use Headers and IDs"},
	{"17-002", "7.7", "A formula has no alternative text"},
	{"17-003", "7.7", "A character in a formula cannot be mapped to Unicode"},
	{"19-003", "7.9", "A note has no ID"},
	{"19-004", "7.9", "Two notes have the same ID"},
	{"20-001", "7.10", "An additional layer configuration has no name"},
	{"20-002", "7.10", "The default layer configuration has no name, although there are additional ones"},
	{"20-003", "7.10", "A layer configuration has an AS entry"},
	{"21-001", "7.11", "An embedded file lacks the F or UF name"},
	{"25-001", "7.15", "The form is dynamic XFA"},
	{"26-001", "7.16", "An encrypted file states no permissions"},
	{"26-002", "7.16", "Encryption blocks assistive technology"},
	{"28-002", "7.18.1", "A visible annotation other than a link, form control, popup or printer's mark is not inside an Annot element"},
	{"28-004", "7.18.1", "A visible annotation other than a link, form control, popup or printer's mark has neither Contents nor alternative text"},
	{"28-005", "7.18.1", "A visible form field has no description"},
	{"28-006", "7.18.2", "An annotation of a type unknown to ISO 32000-1 breaks the annotation rules"},
	{"28-007", "7.18.2", "There is a TrapNet annotation"},
	{"28-008", "7.18.3", "A page with annotations has no Tabs entry"},
	{"28-009", "7.18.3", "A page with annotations has a Tabs entry other than S"},
	{"28-010", "7.18.4", "A form control is not inside a Form element"},
	{"28-011", "7.18.5", "A link annotation is not inside a Link element"},
	{"28-012", "7.18.5", "A link annotation has no description in Contents"},
	{"28-014", "7.18.6.2", "A media clip has no CT entry"},
	{"28-015", "7.18.6.2", "A media clip has no Alt entry"},
	{"28-016", "7.18.7", "A file attachment annotation breaks the rules for embedded files"},
	{"28-017", "7.18.8", "A printer's mark is in the structure tree"},
	{"28-018", "7.18.8", "The appearance of a printer's mark is not an artifact"},
	{"30-001", "7.20", "There is a reference XObject"},
	{"30-002", "7.20", "A form XObject with marked content identifiers is used more than once"},
	{"31-001", "7.21.3.1", "A composite font and its CMap, unless Identity-H or Identity-V, name different registries"},
	{"31-002", "7.21.3.1", "A composite font and its CMap, unless Identity-H or Identity-V, name different orderings"},
	{"31-003", "7.21.3.1", "A CIDFont has a lower supplement than its CMap, unless that is Identity-H or Identity-V"},
	{"31-004", "7.21.3.2", "The CIDToGIDMap of an embedded Type 2 CIDFont is neither a stream nor Identity"},
	{"31-005", "7.21.3.2", "An embedded Type 2 CIDFont has no CIDToGIDMap"},
	{"31-006", "7.21.3.3", "A CMap is neither predefined nor embedded"},
	{"31-007", "7.21.3.3", "The writing mode of a CMap differs between dictionary and stream"},
	{"31-008", "7.21.3.3", "A CMap refers to a CMap that is not predefined"},
	{"31-009", "7.21.4.1", "A font used for visible text is not embedded"},
	{"31-011", "7.21.4.1", "An embedded font lacks a glyph that visible text uses"},
	{"31-012", "7.21.4.2", "CharSet leaves out a glyph that the font has"},
	{"31-013", "7.21.4.2", "CharSet lists a glyph that the font lacks"},
	{"31-014", "7.21.4.2", "CIDSet leaves out a glyph that the font has"},
	{"31-015", "7.21.4.2", "CIDSet lists a glyph that the font lacks"},
	{"31-016", "7.21.5", "A glyph width of an embedded font used for visible text differs by more than 1/1000 unit between the PDF and the font program"},
	{"31-017", "7.21.6", "A non-symbolic TrueType font used for visible text has no non-symbolic cmap"},
	{"31-018", "7.21.6", "A glyph of a non-symbolic TrueType font used for visible text is not found through its cmap"},
	{"31-019", "7.21.6", "A non-symbolic TrueType font has no Encoding"},
	{"31-020", "7.21.6", "The Encoding of a non-symbolic TrueType font has no BaseEncoding"},
	{"31-021", "7.21.6", "A non-symbolic TrueType font uses neither MacRomanEncoding nor WinAnsiEncoding"},
	{"31-022", "7.21.6", "Differences of a non-symbolic TrueType font uses a glyph name outside the Adobe Glyph List"},
	{"31-023", "7.21.6", "A non-symbolic TrueType font with Differences has no Microsoft Unicode (3,1) cmap"},
	{"31-024", "7.21.6", "A symbolic TrueType font has an Encoding"},
	{"31-025", "7.21.6", "A symbolic TrueType font has no cmap"},
	{"31-026", "7.21.6", "A symbolic TrueType font has several cmaps but no Microsoft Symbol (3,0) one"},
	{"31-027", "7.21.7", "A font needs a ToUnicode map and has none"},
	{"31-028", "7.21.7", "ToUnicode maps a character to zero"},
	{"31-029", "7.21.7", "ToUnicode maps a character to U+FEFF or U+FFFE"},
	{"31-030", "7.21.8", "Text uses the .notdef glyph"},
}
