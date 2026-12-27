package pdf

// GraphLimits bounds one structure observation separately from PDF loading.
// Work includes physical parsing, copying syntax, and following graph edges.
type GraphLimits struct {
	Depth int
	Nodes int
	Work  int
}

// GraphValue is preserved syntax. Name and dictionary-key bytes are base64 in
// JSON because PDF names need not be UTF-8. References here are unexpanded edges.
type GraphValue struct {
	Kind      string       `json:"kind"`
	Name      []byte       `json:"name_bytes,omitempty"`
	Bytes     []byte       `json:"bytes,omitempty"`
	Integer   *int64       `json:"integer,omitempty"`
	Real      *float64     `json:"real,omitempty"`
	Boolean   *bool        `json:"boolean,omitempty"`
	Ref       *Ref         `json:"ref,omitempty"`
	Array     []GraphValue `json:"array,omitempty"`
	Entries   []GraphEntry `json:"entries,omitempty"`
	Duplicate bool         `json:"duplicate_keys,omitempty"`
}

type GraphEntry struct {
	Name  []byte     `json:"name_bytes"`
	Value GraphValue `json:"value"`
}

// GraphReference records each hop, including failed identities. Source is the
// parser-selected physical location, never a revision-lineage certificate.
type GraphReference struct {
	Ref      Ref           `json:"ref"`
	Verified bool          `json:"verified"`
	Source   *ObjectSource `json:"source,omitempty"`
}

// GraphSlot separates source form from resolved state and type. State is
// absent, null, present, wrong_type or unverified. Text is populated only for
// fields declared as PDF text strings; Bytes always retains the string bytes.
type GraphSlot struct {
	State      string           `json:"state"`
	Form       string           `json:"form,omitempty"`
	Value      *GraphValue      `json:"value,omitempty"`
	References []GraphReference `json:"references,omitempty"`
	Text       *TextString      `json:"text,omitempty"`
	TextError  string           `json:"text_error,omitempty"`
}

type GraphDiagnostic struct {
	Code string `json:"code"`
	Path string `json:"path"`
	Ref  *Ref   `json:"ref,omitempty"`
}

// GraphNode identifies a visited dictionary or a content-reference occurrence.
// Slot retains the complete input provenance of number-tree dictionaries.
// Children contains source-slot paths in PDF order, including repeated edges.
type GraphNode struct {
	Path       string               `json:"path"`
	Ref        *Ref                 `json:"ref,omitempty"`
	Source     *ObjectSource        `json:"source,omitempty"`
	Slot       *GraphSlot           `json:"slot,omitempty"`
	Kind       string               `json:"kind"`
	Fields     map[string]GraphSlot `json:"fields"`
	Children   []string             `json:"children"`
	Attributes *StructureAttributes `json:"attributes,omitempty"`
}

// StructureAttributes keeps direct attributes and class references separate.
// Nothing here selects an effective attribute, role, category or revision.
type StructureAttributes struct {
	Direct  []StructureAttribute `json:"direct"`
	Classes []StructureClass     `json:"classes"`
}

// StructureAttribute is one dictionary occurrence (or malformed source item).
// Revision is only a following integer in an /A array; no default is supplied.
// Fields includes every dictionary key, with typed O, Headers and Scope slots.
// Headers retains each array member as a byte string slot, without text decoding.
type StructureAttribute struct {
	Path     string               `json:"path"`
	Slot     GraphSlot            `json:"slot"`
	Revision GraphSlot            `json:"revision"`
	Fields   map[string]GraphSlot `json:"fields"`
	Headers  []GraphSlot          `json:"headers"`
}

// StructureClass records one /C occurrence and its plain ClassMap lookup.
// Missing mappings, invalid items and reference failures are never inherited or
// replaced. Attributes retains all mapped dictionaries in their stored order.
type StructureClass struct {
	Path       string               `json:"path"`
	Name       GraphSlot            `json:"name"`
	Revision   GraphSlot            `json:"revision"`
	Mapping    GraphSlot            `json:"mapping"`
	Attributes []StructureAttribute `json:"attributes"`
}

type RoleMapEdge struct {
	Name     []byte    `json:"name_bytes"`
	Mapping  GraphSlot `json:"mapping"`
	Target   []byte    `json:"target_bytes,omitempty"`
	Terminal bool      `json:"terminal_candidate"`
}

type GraphEdge struct {
	Path string    `json:"path"`
	Slot GraphSlot `json:"slot"`
}

type NumberTreeEntry struct {
	Path    string      `json:"path"`
	Key     GraphSlot   `json:"key"`
	Value   GraphSlot   `json:"value"`
	Targets []GraphSlot `json:"targets"`
}

type ParentKeyFacts struct {
	Ref           Ref       `json:"ref"`
	StructParent  GraphSlot `json:"struct_parent"`
	StructParents GraphSlot `json:"struct_parents"`
}

// StructureFacts reports syntax only. Complete means every selected graph edge
// was traversed without diagnostics. A declared text field whose bytes do not
// decode is the one exception: it keeps Complete and records its failure on that
// slot alone, because an undecodable string is a value-level unknown and not a
// truncated walk. It does not certify PDF conformance.
type StructureFacts struct {
	Complete   bool                 `json:"complete"`
	Catalog    GraphSlot            `json:"catalog"`
	Root       GraphSlot            `json:"root"`
	RootFields map[string]GraphSlot `json:"root_fields"`
	Nodes      []GraphNode          `json:"nodes"`
	Edges      []GraphEdge          `json:"edges"`
	RoleMap    GraphSlot            `json:"role_map"`
	// RoleMapComplete means all source keys and immediate edge slots were
	// copied. Individual values may still be unverified or malformed. Later
	// diagnostics in other observations do not change this local fact.
	RoleMapComplete bool                 `json:"role_map_complete"`
	RoleEdges       []RoleMapEdge        `json:"role_edges"`
	ClassMap        GraphSlot            `json:"class_map"`
	ParentTree      []NumberTreeEntry    `json:"parent_tree"`
	ParentTreeNodes []GraphNode          `json:"parent_tree_nodes"`
	ParentKeys      []ParentKeyFacts     `json:"parent_keys"`
	Outlines        GraphSlot            `json:"outlines"`
	OutlineRoot     map[string]GraphSlot `json:"outline_root"`
	OutlineNodes    []GraphNode          `json:"outline_nodes"`
	Destinations    map[string]GraphSlot `json:"destinations"`
	Diagnostics     []GraphDiagnostic    `json:"diagnostics"`
}
