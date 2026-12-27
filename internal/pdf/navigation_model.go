package pdf

// NavigationFacts is standard syntax; it says nothing about link correctness.
// Navigation, joins and source closure have separate completeness states.
// CompleteContext additionally requires an already granted NoRepair certificate.
type NavigationFacts struct {
	Schema                string                  `json:"schema"`
	Complete              bool                    `json:"complete"`
	JoinsComplete         bool                    `json:"joins_complete"`
	SourceContextComplete bool                    `json:"source_context_complete"`
	JoinDiagnostics       []GraphDiagnostic       `json:"join_diagnostics"`
	ContextDiagnostics    []GraphDiagnostic       `json:"context_diagnostics"`
	CompleteContext       bool                    `json:"complete_context"`
	Certificate           bool                    `json:"no_repair_verified"`
	HeaderVersion         string                  `json:"header_version"`
	Trailers              []GraphSlot             `json:"trailers"`
	Context               []SourceObject          `json:"context"`
	Annotations           []AnnotationFacts       `json:"annotations"`
	OBJRs                 []AnnotationJoin        `json:"objrs"`
	ContentLinks          []AnnotationContentJoin `json:"content_links"`
	CatalogDests          GraphSlot               `json:"catalog_dests"`
	CatalogNames          GraphSlot               `json:"catalog_names"`
	NameTreeRoot          GraphSlot               `json:"name_tree_root"`
	NameTree              []NavigationNameNode    `json:"name_tree"`
	Named                 []NamedDestination      `json:"named"`
	Destinations          []DestinationFacts      `json:"destinations"`
	Pages                 []NavigationPage        `json:"pages"`
	Diagnostics           []GraphDiagnostic       `json:"diagnostics"`
}

type SourceObject struct {
	Path         string    `json:"path"`
	Slot         GraphSlot `json:"slot"`
	PayloadState string    `json:"payload_state"`
	Payload      []byte    `json:"payload,omitempty"`
}

type DictionarySlot struct {
	Name []byte    `json:"name_bytes"`
	Slot GraphSlot `json:"slot"`
}
type NavigationNameNode struct {
	GraphNode
	Entries []DictionarySlot `json:"entries"`
}

type AnnotationFacts struct {
	Entries         []DictionarySlot     `json:"entries"`
	ActionEntries   []DictionarySlot     `json:"action_entries"`
	Path            string               `json:"path"`
	Slot            GraphSlot            `json:"slot"`
	Fields          map[string]GraphSlot `json:"fields"`
	ActionFields    map[string]GraphSlot `json:"action_fields"`
	PagePaths       []string             `json:"page_paths"`
	ParentTreePaths []string             `json:"parent_tree_paths"`
}

type AnnotationJoin struct {
	Path       string    `json:"path"`
	OwnerPath  string    `json:"owner_path"`
	Object     GraphSlot `json:"object"`
	Annotation *int      `json:"annotation,omitempty"`
	Conclusive bool      `json:"conclusive"`
}

// Content indexes the preexisting ContentFacts.Links. All shared containing
// element joins are retained without selecting a role or preferred owner.
type AnnotationContentJoin struct {
	Content     int      `json:"content"`
	OBJRPaths   []string `json:"objr_paths"`
	Annotations []int    `json:"annotations"`
	Conclusive  bool     `json:"conclusive"`
}

type NamedDestination struct {
	Path        string    `json:"path"`
	Namespace   string    `json:"namespace"`
	Key         GraphSlot `json:"key"`
	Destination int       `json:"destination"`
}

type DestinationFacts struct {
	Path        string      `json:"path"`
	Slot        GraphSlot   `json:"slot"`
	State       string      `json:"state"`
	Mode        GraphSlot   `json:"mode"`
	Operands    []GraphSlot `json:"operands"`
	Target      GraphSlot   `json:"target"`
	Page        *int        `json:"page,omitempty"`
	Matches     []int       `json:"matches"`
	TargetPages []int       `json:"target_pages"`
}

type NavigationPage struct {
	Index    int         `json:"index"`
	Slot     GraphSlot   `json:"slot"`
	Geometry []GraphNode `json:"geometry"`
}
