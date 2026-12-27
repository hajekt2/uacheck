package pdf

// Font facts describe syntax and decoding only. Embedded says a verified
// program stream is referenced, not that the program or glyphs are valid.
type FontProgram struct {
	Kind   string               `json:"kind"`
	Slot   GraphSlot            `json:"slot"`
	Fields map[string]GraphSlot `json:"fields"`
}

type FontDescriptor struct {
	Slot     GraphSlot     `json:"slot"`
	Flags    GraphSlot     `json:"flags"`
	Programs []FontProgram `json:"programs"`
}

type FontDifference struct {
	Code int    `json:"code"`
	Name []byte `json:"name_bytes"`
}

type FontEncoding struct {
	Slot         GraphSlot        `json:"slot"`
	BaseEncoding GraphSlot        `json:"base_encoding"`
	Differences  GraphSlot        `json:"differences"`
	Entries      []FontDifference `json:"entries"`
	Complete     bool             `json:"complete"`
	CMap         *CMapFacts       `json:"cmap,omitempty"`
}

type CMapFacts struct {
	Slot        GraphSlot   `json:"slot"`
	State       string      `json:"state"`
	Name        []byte      `json:"name_bytes,omitempty"`
	CodeSpaces  []CodeSpace `json:"codespaces"`
	Mappings    int         `json:"mappings"`
	Diagnostics []string    `json:"diagnostics"`
}

type FontDescendant struct {
	Slot          GraphSlot            `json:"slot"`
	Fields        map[string]GraphSlot `json:"fields"`
	CIDSystemInfo map[string]GraphSlot `json:"cid_system_info"`
	Descriptor    FontDescriptor       `json:"descriptor"`
}

type FontResource struct {
	Path            string               `json:"path"`
	Slot            GraphSlot            `json:"slot"`
	Fields          map[string]GraphSlot `json:"fields"`
	Type3           *Type3FontResources  `json:"type3,omitempty"`
	Encoding        FontEncoding         `json:"encoding"`
	Descriptor      FontDescriptor       `json:"descriptor"`
	Descendants     []FontDescendant     `json:"descendants"`
	ToUnicode       CMapFacts            `json:"to_unicode"`
	Standard14      *bool                `json:"standard_14,omitempty"`
	Embedded        string               `json:"embedded"`
	Complete        bool                 `json:"complete"`
	UsedCodes       int                  `json:"used_codes"`
	MappedCodes     int                  `json:"mapped_codes"`
	UsageComplete   bool                 `json:"usage_complete"`
	UnicodeComplete *bool                `json:"unicode_complete_for_used_codes,omitempty"`
	// Digest is equal for dictionaries with the same entries. Only PageFonts has it, for
	// a font that is written inside another object. It is not for reports.
	Digest string `json:"-"`
	// Dictionary is the font as the file has it. Only PageFonts has it, and it is empty when
	// the font cannot be read. It is read-only.
	Dictionary SyntaxValue `json:"-"`
	// Shown is what text shows with it, nil when there is none. Only PageFonts has it.
	Shown *ShownText `json:"-"`
}

// Type3FontResources retains the nested resource dictionary used by a Type 3
// font. Its bindings use the same document-local font resource table.
type Type3FontResources struct {
	Resources     GraphSlot     `json:"resources"`
	FontResources GraphSlot     `json:"font_resources"`
	Fonts         []FontBinding `json:"fonts"`
}

type FontBinding struct {
	Name     []byte    `json:"name_bytes"`
	Slot     GraphSlot `json:"slot"`
	Resource int       `json:"resource"`
}

type TextFont struct {
	State    string   `json:"state"`
	Name     []byte   `json:"name_bytes,omitempty"`
	Resource *int     `json:"resource,omitempty"`
	Size     *float64 `json:"size,omitempty"`
	// Origin names the operator that selected the font when it is not Tf. A
	// font chosen through a gs ExtGState Font entry is "gs"; its source is an
	// unread input for the font checks.
	Origin string `json:"origin,omitempty"`
}

type TextCode struct {
	Offset    int     `json:"offset"`
	Bytes     []byte  `json:"bytes"`
	CID       *int64  `json:"cid,omitempty"`
	Unicode   *string `json:"unicode,omitempty"`
	Mapping   string  `json:"mapping"`
	GlyphName []byte  `json:"glyph_name_bytes,omitempty"`
}

// Each string in TJ remains separate. A code cannot straddle string operands.
type TextCodes struct {
	ByteLength int        `json:"byte_length"`
	Codes      []TextCode `json:"codes"`
	Complete   bool       `json:"complete"`
	Reason     string     `json:"reason,omitempty"`
}

type PageFontCounts struct {
	Page           Ref  `json:"page"`
	Operators      int  `json:"operators"`
	Codes          int  `json:"codes"`
	MappedCodes    int  `json:"mapped_codes"`
	UnmappedCodes  int  `json:"unmapped_codes"`
	UndecodedBytes int  `json:"undecoded_bytes"`
	Complete       bool `json:"complete"`
}

// Complete concerns font syntax and code boundaries. Missing Unicode mappings
// have their own counts and diagnostics and do not alter content linkage facts.
type FontFacts struct {
	Complete    bool              `json:"complete"`
	Resources   []FontResource    `json:"resources"`
	Pages       []PageFontCounts  `json:"pages"`
	Diagnostics []GraphDiagnostic `json:"diagnostics"`
}
