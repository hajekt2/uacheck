// Package inspect shows how the structure of a document leads to the content of its pages:
// the tag tree, the reading order, tables, figures and fonts, and the place of one finding.
//
// It judges nothing. Everything it shows is in one of two parts. Observed is what the PDF
// file says, and Interpreted is what uacheck works out from that. Where a link between the
// structure and a page is not known, it says so with a reason.
package inspect

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// SchemaVersion names the format of Result as JSON. docs/usage.md describes it.
const SchemaVersion = "uacheck-inspect-1"

// View is what to look at.
type View string

const (
	ViewTree    View = "tree"
	ViewOrder   View = "reading-order"
	ViewTables  View = "tables"
	ViewFigures View = "figures"
	ViewFonts   View = "fonts"
	ViewFinding View = "finding"
)

// Views are all of them, the default first.
var Views = []string{string(ViewTree), string(ViewOrder), string(ViewTables), string(ViewFigures), string(ViewFonts), string(ViewFinding)}

// Request says what to show.
type Request struct {
	View View `json:"view"`
	// Page is 1-based and leaves out everything that is not on that page. Zero means all.
	Page int `json:"page,omitempty"`
	// NoText leaves out everything that quotes the document.
	NoText bool `json:"no_text,omitempty"`
	// Finding is the ID of a finding or its start, and Rule may name the rule that it has to
	// belong to. Both are only for ViewFinding.
	Finding string `json:"finding,omitempty"`
	Rule    string `json:"rule,omitempty"`
}

var findingID = regexp.MustCompile(`^[0-9a-f]{1,12}$`)

// Complete fills in the view when none is given. It rejects a request that contradicts
// itself.
func (r *Request) Complete() error {
	if r.View == "" {
		if r.View = ViewTree; r.Finding != "" {
			r.View = ViewFinding
		}
	}
	switch {
	case !slices.Contains(Views, string(r.View)):
		return fmt.Errorf("no view is called %q; there are %s", r.View, strings.Join(Views, ", "))
	case r.View != ViewFinding && r.Finding != "":
		return fmt.Errorf("-finding shows one finding and does not go with -view %s", r.View)
	case r.Finding == "" && r.Rule != "":
		return errors.New("-rule is for the rule of a finding and needs -finding ID")
	case r.Finding == "" && r.View == ViewFinding:
		return errors.New("-view finding needs -finding ID")
	case r.Finding != "" && !findingID.MatchString(r.Finding):
		return fmt.Errorf("%q is not an ID: a report shows the ID of a finding as 12 characters from 0-9 and a-f", r.Finding)
	case r.Page < 0:
		return fmt.Errorf("-page %d is not at least 1", r.Page)
	case r.Finding != "" && r.Page != 0:
		return errors.New("-page does not go with -finding, which has a page of its own")
	}
	return nil
}

// Notice goes with every result.
const Notice = "Observed is what the PDF file says. Interpreted is what uacheck worked out from it, and can be wrong. Unavailable names each link that is not known, with the reason. This is a view of the file and no verdict about it."

// Result is what a view shows. Its JSON has everything that its text has.
type Result struct {
	SchemaVersion string           `json:"schema_version"`
	Tool          report.Tool      `json:"tool"`
	Input         report.FileFacts `json:"input"`
	View          View             `json:"view"`
	Page          int              `json:"page,omitempty"`
	Notice        string           `json:"notice"`
	// TextOmitted says that quotes of the document are left out, as with -no-text.
	TextOmitted bool `json:"text_omitted"`
	// Total is the number of elements, items, tables, figures or fonts of the view, and
	// Shown how many are listed. Truncated says that something is missing in the list, or
	// inside one of its members.
	Total     int  `json:"total"`
	Shown     int  `json:"shown"`
	Truncated bool `json:"truncated"`
	// Unavailable are the gaps that are about the document and not about one member.
	Unavailable []Gap `json:"unavailable"`
	// UnavailableTotal is the number of all of them, when that is more.
	UnavailableTotal int `json:"unavailable_total,omitempty"`

	// One of these is set, the one of the view.
	Tree    []Element `json:"tree,omitzero"`
	Order   []Page    `json:"reading_order,omitzero"`
	Tables  []Table   `json:"tables,omitzero"`
	Figures []Figure  `json:"figures,omitzero"`
	Fonts   []Font    `json:"fonts,omitzero"`
	Finding *Trace    `json:"finding,omitempty"`
}

// Gap is something that is not known.
type Gap struct {
	What string `json:"what"`
	// Why is a kebab-case reason, and Message says what it means.
	Why     string `json:"why"`
	Message string `json:"message,omitempty"`
	// StructPath and Page are the place, when the gap is not about the member that has it.
	StructPath string `json:"struct_path,omitempty"`
	Page       int    `json:"page,omitempty"`
	// Count is the number of items with the same gap, when there are several.
	Count int `json:"count,omitempty"`
}

// Text quotes the document.
type Text struct {
	Value string `json:"value,omitempty"`
	// Truncated says that the text goes on.
	Truncated bool `json:"truncated,omitempty"`
	// Blank says that there is nothing in it that somebody can read.
	Blank bool `json:"blank,omitempty"`
	// Incomplete says that some characters could not be read.
	Incomplete bool `json:"incomplete,omitempty"`
	// Omitted is the reason why there is no Value although there is a text.
	Omitted string `json:"omitted,omitempty"`
}

// Reasons in Text.Omitted.
const (
	omittedNoText  = "no-text"
	omittedPrivate = "private-element" // its content is not to be interpreted (ISO 32000-1, Table 333)
)

// Box is x0, y0, x1, y1 in PDF user space.
type Box = [4]float64

// Element is one structure element.
type Element struct {
	Node
	Interpreted InterpretedElement `json:"interpreted"`
}

// Node is what every structure element has, whatever a view works out about it.
type Node struct {
	// Index is the 1-based position in the whole tree, in document order. Parent is the
	// index of the parent and zero at the top. Depth is one at the top.
	Index  int `json:"index"`
	Parent int `json:"parent,omitempty"`
	Depth  int `json:"depth"`
	// StructPath is written as in a finding.
	StructPath  string          `json:"struct_path,omitempty"`
	Observed    ObservedElement `json:"observed"`
	Unavailable []Gap           `json:"unavailable,omitempty"`
}

// ObservedElement has entries of the element as the file has them. One that is missing
// here is not in the file, unless Unread names it.
type ObservedElement struct {
	S string `json:"s,omitempty"`
	// RoleMap is what the RoleMap has for S, one step only.
	RoleMap    string  `json:"role_map,omitempty"`
	Object     string  `json:"object,omitempty"`
	Pg         int     `json:"pg,omitempty"` // as a page number
	ID         *string `json:"id,omitempty"`
	Lang       *string `json:"lang,omitempty"`
	Alt        *Text   `json:"alt,omitempty"`
	ActualText *Text   `json:"actual_text,omitempty"`
	E          *Text   `json:"e,omitempty"`
	// BBox is that of the Layout attributes.
	BBox       *Box        `json:"bbox,omitempty"`
	Attributes []Attribute `json:"attributes,omitempty"`
	// Content is what the K entry of the element itself lists beside elements.
	Content      []ObservedContent `json:"content,omitempty"`
	ContentTotal int               `json:"content_total,omitempty"` // when not all is listed
	// Unread are the entries that could not be read, or not all of them.
	Unread []Unread `json:"unread,omitempty"`
}

type Unread struct {
	Entry string `json:"entry"`
	Why   string `json:"why"`
}

// Attribute is a structure attribute with the value that applies: from A, else from a
// class.
type Attribute struct {
	Owner string `json:"owner"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	// Value is a string for a name or an ID, a number, or a list of these. It is missing for
	// anything else.
	Value     any    `json:"value,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Omitted   string `json:"omitted,omitempty"`
	// Why is the reason when a string could not be decoded.
	Why string `json:"why,omitempty"`
}

// ObservedContent are content items that follow each other.
type ObservedContent struct {
	Kind string `json:"kind"` // marked-content, annotation, xobject or object
	Page int    `json:"page,omitempty"`
	// MCIDs are those of marked content, in the content of the page or in Stream.
	MCIDs  []int  `json:"mcids,omitempty"`
	Stream string `json:"stream,omitempty"`
	Object string `json:"object,omitempty"`
}

type InterpretedElement struct {
	// Role is the standard type after the role map, empty with RoleWhy when there is none
	// or it is not known.
	Role         string    `json:"role,omitempty"`
	RoleWhy      string    `json:"role_why,omitempty"`
	HeadingLevel int       `json:"heading_level,omitempty"`
	Language     *Language `json:"language,omitempty"`
	Page         int       `json:"page,omitempty"`
	// Region is the area on Page that the content of the element itself covers, and Text is
	// how the text of that begins. Those of a table cell and of a figure have the elements
	// in it too. When these are on the page of the request, Page is that one.
	Region *Box  `json:"region,omitempty"`
	Text   *Text `json:"text,omitempty"`
	// Private says that the element is in or below a Private element, or one of unknown type.
	Private bool `json:"private,omitempty"`
}

// Language is the language that applies to an element. Lang of a marked-content sequence is
// not looked at.
type Language struct {
	Value string `json:"value,omitempty"`
	// From says which entry gives it: element, ancestor or document. It is none when there
	// is no Lang anywhere, and unknown with Why when one on the way could not be read.
	From string `json:"from"`
	// StructPath is that of the ancestor.
	StructPath string `json:"struct_path,omitempty"`
	Why        string `json:"why,omitempty"`
}

// Item is a part of the reading order: content of one element that no other element
// interrupts.
type Item struct {
	Element     int             `json:"element"` // its index in the tree
	StructPath  string          `json:"struct_path,omitempty"`
	Observed    ObservedItem    `json:"observed"`
	Interpreted InterpretedItem `json:"interpreted"`
	Unavailable []Gap           `json:"unavailable,omitempty"`
}

type ObservedItem struct {
	S string `json:"s,omitempty"`
	ObservedContent
	// Tag is that of the first marked-content sequence, and Painted its position among all
	// of the page, which is the order of drawing.
	Tag     string `json:"tag,omitempty"`
	Painted int    `json:"painted,omitempty"`
	BBox    *Box   `json:"bbox,omitempty"` // Rect of an annotation
}

type InterpretedItem struct {
	// Order is the 1-based position in the reading order of the page: the order of the
	// structure tree.
	Order  int    `json:"order"`
	Role   string `json:"role,omitempty"`
	Region *Box   `json:"region,omitempty"`
	Text   *Text  `json:"text,omitempty"`
	// ParentTree says whether the parent tree leads from the content back to the element.
	ParentTree string `json:"parent_tree,omitempty"`
	Private    bool   `json:"private,omitempty"`
}

// Page is one page with its reading order and with what is on it, but not in the
// structure tree.
type Page struct {
	Page  int    `json:"page"` // zero for content without a known page
	Items []Item `json:"items"`
	// Artifacts are marked as such. NotInTree has an MCID that no element lists.
	Artifacts []Outside `json:"artifacts,omitempty"`
	NotInTree []Outside `json:"not_in_tree,omitempty"`
	// Untagged is content that is neither tagged nor an artifact.
	Untagged    []Untagged `json:"untagged,omitempty"`
	Unavailable []Gap      `json:"unavailable,omitempty"`
}

// Outside is a marked-content sequence that is not in the structure tree.
type Outside struct {
	Observed struct {
		Tag     string `json:"tag,omitempty"`
		MCID    *int   `json:"mcid,omitempty"`
		Stream  string `json:"stream,omitempty"`
		Painted int    `json:"painted"`
	} `json:"observed"`
	Interpreted struct {
		Region *Box  `json:"region,omitempty"`
		Text   *Text `json:"text,omitempty"`
		// ParentTree is the path of the element that the parent tree leads to.
		ParentTree string `json:"parent_tree,omitempty"`
		// Artifact says that the sequence is an artifact or in one.
		Artifact bool `json:"artifact,omitempty"`
	} `json:"interpreted"`
	Unavailable []Gap `json:"unavailable,omitempty"`
}

type Untagged struct {
	Kind   string `json:"kind"`
	Count  int    `json:"count"`
	Object string `json:"object,omitempty"` // the form that has it
}

type Table struct {
	Node
	Interpreted InterpretedTable `json:"interpreted"`
	Rows        []Row            `json:"rows"`
	// Loose are cells that are in no row.
	Loose []Cell `json:"cells_outside_rows,omitempty"`
}

type InterpretedTable struct {
	InterpretedElement
	Grid Grid `json:"grid"`
}

// Grid is uacheck's view of the table as a whole, also when only a part of it is listed.
type Grid struct {
	Rows    int `json:"rows"`
	Columns int `json:"columns"`
	Headers int `json:"header_cells"`
	Data    int `json:"data_cells"`
	// Linked and Unlinked count the data cells with and without a header cell.
	Linked   int `json:"data_cells_with_header"`
	Unlinked int `json:"data_cells_without_header"`
	// Truncated says that some of the rows and cells that belong here are not listed.
	Truncated bool `json:"truncated,omitempty"`
}

type Row struct {
	Index       int            `json:"index"` // of the TR in the tree
	StructPath  string         `json:"struct_path,omitempty"`
	Interpreted InterpretedRow `json:"interpreted"`
	Cells       []Cell         `json:"cells"`
}

type InterpretedRow struct {
	Group string `json:"group,omitempty"` // THead, TBody or TFoot
}

type Cell struct {
	Node
	Interpreted InterpretedCell `json:"interpreted"`
}

type InterpretedCell struct {
	InterpretedElement
	Position Position `json:"position"`
	// Headers are the header cells that apply to the cell (up to 20 listed). The Headers
	// attribute of the file is among the observed attributes.
	Headers []Header `json:"headers,omitempty"`
	// HeadersTotal is set when more than 20 header cells apply. When headers are resolved
	// through Headers references (including indirect headers-of-header), traversal stops
	// once more than 20 header cells are found (recording too-many-headers in unavailable),
	// so headers_total is a lower bound rather than an exact count.
	HeadersTotal int `json:"headers_total,omitempty"`
}

// Position is where uacheck puts a cell, both from 1. It is zero for a cell in no row.
type Position struct {
	Row     int   `json:"row"`
	Column  int64 `json:"column"`
	Rows    int64 `json:"rows"`
	Columns int64 `json:"columns"`
}

// Header is a header cell of another cell.
type Header struct {
	Index      int    `json:"index"`
	StructPath string `json:"struct_path,omitempty"`
	// Via says what links the two: headers for the Headers attribute, headers-of-header for
	// that of such a header cell, and scope-row or scope-column.
	Via  string `json:"via"`
	Text *Text  `json:"text,omitempty"`
}

type Figure struct {
	Element
	Content ContentLink `json:"content"`
}

// ContentLink leads from an element to the pages.
type ContentLink struct {
	Interpreted InterpretedLink `json:"interpreted"`
	Items       []Item          `json:"items,omitempty"`
	// Total is the number of items when not all are listed.
	Total int `json:"total,omitempty"`
	// Outside is content at the place of a finding that no element has.
	Outside     []Outside `json:"outside,omitempty"`
	Unavailable []Gap     `json:"unavailable,omitempty"`
}

type InterpretedLink struct {
	// State is linked, partly-linked or unavailable.
	State string `json:"state"`
	Pages []int  `json:"pages,omitempty"`
}

type Font struct {
	Observed    ObservedFont    `json:"observed"`
	Interpreted InterpretedFont `json:"interpreted"`
	Unavailable []Gap           `json:"unavailable,omitempty"`
}

type ObservedFont struct {
	BaseFont string `json:"base_font,omitempty"`
	Subtype  string `json:"subtype,omitempty"`
	Object   string `json:"object,omitempty"`
	// Embedded is yes, no or unknown. EmbeddedWhy has the reason when it is not yes.
	Embedded    string       `json:"embedded"`
	EmbeddedWhy string       `json:"embedded_why,omitempty"`
	Symbolic    string       `json:"symbolic,omitempty"` // of a simple font: yes, no or unknown
	Encoding    FontEncoding `json:"encoding"`
	ToUnicode   ToUnicode    `json:"to_unicode"`
	// Descendant is the CIDFont of a composite font.
	Descendant *Descendant `json:"descendant,omitempty"`
}

type FontEncoding struct {
	// Kind is the type of the entry, or missing or unknown.
	Kind string `json:"kind"`
	Why  string `json:"why,omitempty"`
	// Name is the encoding, the BaseEncoding of a dictionary or the CMapName of a stream.
	Name        string `json:"name,omitempty"`
	Object      string `json:"object,omitempty"`
	Differences bool   `json:"differences,omitempty"`
}

type ToUnicode struct {
	Kind   string `json:"kind"` // as in FontEncoding
	Why    string `json:"why,omitempty"`
	Name   string `json:"name,omitempty"`
	Object string `json:"object,omitempty"`
}

type Descendant struct {
	Subtype    string `json:"subtype,omitempty"`
	Object     string `json:"object,omitempty"`
	Collection string `json:"collection,omitempty"` // Registry-Ordering
}

type InterpretedFont struct {
	// Used and Visible are yes, no or unknown. Text in rendering mode 3 is used, but not
	// visible.
	Used      string `json:"used"`
	Visible   string `json:"visible"`
	Pages     []int  `json:"pages,omitempty"`
	PageCount int    `json:"page_count"`
	// Codes is the number of different character codes that the text shows. ByToUnicode and
	// ByEncoding say how many of them have a character by the ToUnicode CMap or else by the
	// encoding.
	Codes       int `json:"codes"`
	ByToUnicode int `json:"codes_by_to_unicode"`
	ByEncoding  int `json:"codes_by_encoding"`
	// Problems are the other codes, and those whose character is of no use.
	Problems []CodeProblem `json:"problems,omitempty"`
}

// CodeProblem is something that several character codes have in common.
type CodeProblem struct {
	Problem string `json:"problem"`
	Why     string `json:"why,omitempty"`
	Message string `json:"message"`
	Count   int    `json:"count"`
	// FirstPage is the first page with one of them.
	FirstPage int `json:"first_page,omitempty"`
	// Codes are the first ones, such as 0x41.
	Codes   []string `json:"codes,omitempty"`
	Omitted string   `json:"codes_omitted,omitempty"`
}

// Trace leads from a finding to its place in the document.
type Trace struct {
	ID    string `json:"id"`
	Found bool   `json:"found"`
	// Interpreted is what the check says. All of it is uacheck's judgement.
	Interpreted TraceFinding `json:"interpreted"`
	// The others are missing when there is no finding.
	Structure *StructureLink `json:"structure,omitempty"`
	Content   *ContentLink   `json:"content,omitempty"`

	// Table has the table that the finding is in, with only the cells that it is about, and
	// Figure the figure. Font and Contrast are for a finding about these.
	Table    *Table    `json:"table,omitempty"`
	Figure   *Figure   `json:"figure,omitempty"`
	Font     *Font     `json:"font,omitempty"`
	Contrast *Contrast `json:"contrast,omitempty"`
}

type TraceFinding struct {
	Verdict rule.Verdict `json:"verdict"`
	// Message says more about the ID, such as why nothing was found.
	Message string        `json:"message,omitempty"`
	Finding *rule.Finding `json:"finding,omitempty"`
	// FactsOmitted says that the finding has facts that may quote the document.
	FactsOmitted bool               `json:"facts_omitted,omitempty"`
	Title        string             `json:"title,omitempty"`
	Clause       string             `json:"clause,omitempty"`
	Remediation  string             `json:"remediation,omitempty"`
	Rule         *report.RuleResult `json:"rule,omitempty"`
}

// StructureLink leads to the structure element of a finding.
type StructureLink struct {
	// State is linked when the finding names the element or marked content that it lists. It
	// is matched-by-area or matched-by-form when uacheck found it by the place on the page or
	// in the form that the finding names, and else unavailable.
	State string `json:"state"`
	// Why and Message say why it is unavailable or how it was found.
	Why     string `json:"why,omitempty"`
	Message string `json:"message,omitempty"`
	// Candidates are the paths of other elements with content at the same place, the best fit
	// first.
	Candidates      []string  `json:"candidates,omitempty"`
	CandidatesTotal int       `json:"candidates_total,omitempty"` // when not all are listed
	Ancestors       []Element `json:"ancestors,omitempty"`        // from the top
	Element         *Element  `json:"element,omitempty"`
	// Before and After are the nearest siblings.
	Before        []Element `json:"siblings_before,omitempty"`
	After         []Element `json:"siblings_after,omitempty"`
	Children      []Element `json:"children,omitempty"`
	ChildrenTotal int       `json:"children_total,omitempty"`
}

// Contrast is the evidence behind an observation about contrast. The file has no such
// values: uacheck draws the page without its text and looks at what is behind each
// character.
type Contrast struct {
	Interpreted ContrastSample `json:"interpreted"`
	Unavailable []Gap          `json:"unavailable,omitempty"`
}

type ContrastSample struct {
	Region     *Box `json:"region,omitempty"`
	Foreground any  `json:"foreground,omitempty"`
	Background any  `json:"background,omitempty"`
	Ratio      any  `json:"contrast_ratio,omitempty"`
	Required   any  `json:"required_ratio,omitempty"`
	FontSize   any  `json:"font_size_pt,omitempty"`
	LargeText  any  `json:"large_text,omitempty"`
}
