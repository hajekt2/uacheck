package report

// Structure is what a reader can navigate by. It lets a later report show that a heading
// is gone although no rule minds and the pages look the same. It names no object of the
// file, so a file with other object numbers has the same one. The number of pages is in
// FileFacts.
type Structure struct {
	Tree TreeState `json:"tree"`
	// Incomplete is why the document may have more elements than were counted.
	Incomplete string `json:"incomplete,omitempty"`
	Headings   int    `json:"headings"`
	// HeadingLevels is the number of headings by type: H, H1 to H6, and H7+ for all
	// others. Only types that occur.
	HeadingLevels map[string]int `json:"heading_levels,omitempty"`
	Tables        int            `json:"tables"`
	Figures       int            `json:"figures"`
	Lists         int            `json:"lists"`
	Links         int            `json:"links"`
	Bookmarks     int            `json:"bookmarks"`
	// BookmarksIncomplete is why the document may have more bookmarks.
	BookmarksIncomplete string `json:"bookmarks_incomplete,omitempty"`
	// Outline has the headings in document order. It is absent without the outcome of
	// every rule, and OutlineOmitted counts those past the limit.
	Outline        []Heading `json:"outline,omitzero"`
	OutlineOmitted int       `json:"outline_omitted,omitempty"`
	// NoText says that the text of the headings was left out on request. Otherwise a
	// heading without text has none that can be read.
	NoText bool `json:"no_text,omitempty"`
}

// TreeState says whether the document has a structure tree.
type TreeState string

const (
	TreePresent TreeState = "present"
	TreeAbsent  TreeState = "absent"
	TreeUnknown TreeState = "unknown"
)

// Heading is one heading. Text is how it starts.
type Heading struct {
	Level string `json:"level"`
	Text  string `json:"text,omitempty"`
	Page  int    `json:"page,omitempty"`
}

// AddStructure adds the structure to a report with results, as its options ask.
func (f *File) AddStructure(s Structure) {
	switch {
	case !f.opts.Rules:
		s.Outline, s.OutlineOmitted = nil, 0
	case f.opts.NoText:
		s.NoText = true
		outline := make([]Heading, len(s.Outline))
		for i, h := range s.Outline {
			outline[i] = Heading{Level: h.Level, Page: h.Page}
		}
		s.Outline = outline
	case s.Outline == nil:
		s.Outline = []Heading{}
	}
	f.Structure = &s
}
