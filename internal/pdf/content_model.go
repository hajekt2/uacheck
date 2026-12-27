package pdf

// ContentLimits applies to an entire observation, including repeated Forms.
// Bytes bounds the cumulative decoded input, not only each individual stream.
type ContentLimits struct {
	Depth, Events, Work int
	Bytes               int64
}

// ContentPosition is a zero-based offset in an identity-checked decoded stream.
// End positions are exclusive. Physical file offsets remain in the source slot.
// Segment indexes the context's Streams, distinguishing repeated page segments.
type ContentPosition struct {
	Stream  Ref `json:"stream"`
	Offset  int `json:"offset"`
	Segment int `json:"segment"`
}

type ContentStream struct {
	Path   string    `json:"path"`
	Slot   GraphSlot `json:"slot"`
	Start  int       `json:"logical_start"`
	Length int       `json:"decoded_length"`
}

type MarkedSpan struct {
	Tag             []byte           `json:"tag_bytes"`
	Properties      GraphSlot        `json:"properties"`
	PropertyName    []byte           `json:"property_name_bytes,omitempty"`
	MCID            *int64           `json:"mcid,omitempty"`
	MCIDSource      GraphSlot        `json:"mcid_source"`
	Artifact        bool             `json:"artifact"`
	ArtifactType    GraphSlot        `json:"artifact_type"`
	ArtifactSubtype GraphSlot        `json:"artifact_subtype"`
	Parent          *int             `json:"parent,omitempty"`
	Start           ContentPosition  `json:"start"`
	End             *ContentPosition `json:"end,omitempty"`
}

type TextSpan struct {
	Operator      string          `json:"operator"`
	Start         ContentPosition `json:"start"`
	End           ContentPosition `json:"end"`
	Marked        []int           `json:"marked"`
	Font          TextFont        `json:"font"`
	RenderingMode GraphSlot       `json:"rendering_mode"`
	Strings       []TextCodes     `json:"strings"`
}

// ContentOperator retains source order and direct typed operands. Unknown
// compatibility operators retain their spelling and Known=false.
type ContentOperator struct {
	InlineDictionary *GraphValue     `json:"inline_dictionary,omitempty"`
	InlineData       []byte          `json:"inline_data,omitempty"`
	Operator         string          `json:"operator"`
	Known            bool            `json:"known"`
	Operands         []GraphValue    `json:"operands"`
	Start            ContentPosition `json:"start"`
	End              ContentPosition `json:"end"`
}

type OperatorTrace struct {
	Complete  bool              `json:"complete"`
	Operators []ContentOperator `json:"operators"`
}

type ContentContext struct {
	Operators     *OperatorTrace   `json:"operators,omitempty"`
	Path          string           `json:"path"`
	Page          Ref              `json:"page"`
	Form          *Ref             `json:"form,omitempty"`
	InvokedAt     *ContentPosition `json:"invoked_at,omitempty"`
	StructParents GraphSlot        `json:"struct_parents"`
	Resources     GraphSlot        `json:"resources"`
	Fonts         []FontBinding    `json:"fonts"`
	FontResources GraphSlot        `json:"font_resources"`
	Streams       []ContentStream  `json:"streams"`
	Complete      bool             `json:"complete"`
	Marked        []MarkedSpan     `json:"marked"`
	Text          []TextSpan       `json:"text"`
	TextInside    int              `json:"text_inside"`
	TextOutside   int              `json:"text_outside"`
	InlineImages  int              `json:"inline_images"`
	// PageResources says that a form or glyph uses the resources of the page, because
	// it has none.
	PageResources bool `json:"-"`
	// Glyph says that this is a glyph of a Type 3 font. Only PageFonts reads them. When
	// GlyphsUnknown is set, it stands for glyphs that cannot be told or found, and Fonts
	// has those that they may use.
	Glyph, GlyphsUnknown bool `json:"-"`
	// SaveUnclosed and RestoreUnmatched say that q and Q do not balance in this
	// content (ISO 32000-1, 8.4.2). SaveUnclosed is only set for content read to
	// its end.
	SaveUnclosed, RestoreUnmatched bool `json:"-"`
	// Data has the decoded streams one after another. Only PageContent keeps it.
	Data []byte `json:"-"`
}

// ContentLink retains both directions, including unmatched syntax references.
// Context/Marked are nil for an unmatched structure or ParentTree occurrence.
type ContentLink struct {
	Context         *int     `json:"context,omitempty"`
	Marked          *int     `json:"marked,omitempty"`
	MCID            int64    `json:"mcid"`
	StructurePaths  []string `json:"structure_paths"`
	ParentTreePaths []string `json:"parent_tree_paths"`
	Conclusive      bool     `json:"conclusive"`
}

type ContentDiagnostic struct {
	Code     string           `json:"code"`
	Path     string           `json:"path"`
	Position *ContentPosition `json:"position,omitempty"`
	// Unresolved says that the code is about a value that could not be resolved, so
	// it proves no mistake in the content.
	Unresolved bool `json:"-"`
}

// Complete means observation finished without syntax/linkage diagnostics. It
// is not an accessibility result. Parsed distinguishes traversal from linkage.
type ContentFacts struct {
	OperatorsComplete *bool               `json:"operators_complete,omitempty"`
	Schema            string              `json:"schema,omitempty"`
	Complete          bool                `json:"complete"`
	Parsed            bool                `json:"parsed"`
	Contexts          []ContentContext    `json:"contexts"`
	Links             []ContentLink       `json:"links"`
	Diagnostics       []ContentDiagnostic `json:"diagnostics"`
	Fonts             *FontFacts          `json:"fonts"`
	// Stopped means that a limit on the work or the diagnostics of the read was
	// reached. Something that the file has may be missing here then: pages, fonts,
	// texts or links. The other limits do not set it.
	Stopped bool `json:"-"`
}
