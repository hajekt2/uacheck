package rule

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Place is the kind of thing a finding is about.
type Place string

const (
	OnElement    Place = "element"
	OnAnnotation Place = "annotation"
	OnFont       Place = "font"
	OnPage       Place = "page"
	OnDocument   Place = "document"
	// OnUnknown means the place could not be established. Why says the reason.
	OnUnknown Place = "unknown"
)

// The most characters a field of Location may hold, and the most entries of
// MCIDs. A file can hold very long names, very deep trees and very many marked
// content identifiers, and a report repeats them for every finding.
//
// A target cuts Text and Under to the limit. It never cuts the other three,
// because a part of a path or name points to something else. It leaves the field
// empty instead, and does not build a path that gets too long. A target with no
// other place left becomes OnUnknown with a reason. Of MCIDs it keeps the first
// ones and says so.
const (
	MaxLocationText = 60 // Text and Under
	MaxStructPath   = 1000
	MaxElementID    = 256
	MaxFont         = 256
	MaxMCIDs        = 100
)

// Location says where a finding is. On is always set. Every other field is
// left empty when it is not known or does not apply.
type Location struct {
	On Place `json:"on"`
	// Why is the kebab-case reason for an unknown place, such as "content-limit".
	Why string `json:"why,omitempty"`
	// Page is 1-based. Zero means not known.
	Page int `json:"page,omitempty"`
	// StructPath is the path in the structure tree. Each index counts siblings
	// of the same type from 1: "/Document[1]/Figure[2]". Build it from
	// StructPathStep. Not used for fonts.
	StructPath string `json:"struct_path,omitempty"`
	// Text is how the text of the element starts, Under the start of the heading
	// before it. Both lead back to the source of the document. Not used for
	// fonts.
	Text  string `json:"text,omitempty"`
	Under string `json:"under,omitempty"`
	// ElementID is the ID entry of the structure element, as written by
	// ElementIDText. Empty means that there is no such entry, or that it is not
	// known or too long. An entry that is present but empty is "<>". Not used for
	// fonts.
	ElementID string `json:"element_id,omitempty"`
	// Font is the name of a font, as written by EscapeName. Only for fonts, and
	// required there when Page and Object are not known.
	Font string `json:"font,omitempty"`
	// Object is an indirect reference such as "12 0 R", valid for this file only.
	Object string `json:"object,omitempty"`
	// MCIDs are the marked content identifiers in the content of Page itself.
	// Those in a form XObject are left out, because they count on their own.
	MCIDs []int `json:"mcids,omitempty"`
	// MCIDsTruncated says that there are more than the MaxMCIDs in MCIDs.
	MCIDsTruncated bool `json:"mcids_truncated,omitempty"`
	// BBox is x0, y0, x1, y1 on Page, in PDF user space, with x0 <= x1 and
	// y0 <= y1. A PDF rectangle may name any two opposite corners, so the target
	// has to sort them.
	BBox *[4]float64 `json:"bbox,omitempty"`
}

// escapedName matches what EscapeName writes.
const escapedName = `(#|([^#/\[\]\p{Cc}]|#[0-9A-F]{2})+)`

var (
	namePattern       = regexp.MustCompile(`^` + escapedName + `$`)
	structPathPattern = regexp.MustCompile(`^(/` + escapedName + `\[[1-9][0-9]*\])+$`)
	objectPattern     = regexp.MustCompile(`^[1-9][0-9]* (0|[1-9][0-9]*) R$`)
	hexIDPattern      = regexp.MustCompile(`^<([0-9A-F]{2})*>$`)
)

// StructPathStep writes one step of a StructPath, such as "/Figure[2]", from
// the bytes of the type name and the 1-based index.
func StructPathStep(typeName string, index int) string {
	return fmt.Sprintf("/%s[%d]", EscapeName(typeName), index)
}

// EscapeName writes the bytes of a PDF name as text. The characters # / [ ],
// control characters and bytes that are not UTF-8 become #XX, as in a PDF file.
// An empty name becomes a lone #, which no other name can produce.
func EscapeName(name string) string {
	if name == "" {
		return "#"
	}
	var b strings.Builder
	for len(name) > 0 {
		r, size := utf8.DecodeRuneInString(name)
		char := name[:size]
		if !isPlain(char) || strings.ContainsRune("#/[]", r) {
			for _, c := range []byte(char) {
				fmt.Fprintf(&b, "#%02X", c)
			}
		} else {
			b.WriteString(char)
		}
		name = name[size:]
	}
	return b.String()
}

// ElementIDText writes the bytes of an ID entry for Location.ElementID. UTF-8
// without control characters stays as it is. Everything else becomes a PDF
// hexadecimal string such as "<E90041>". So does an ID that already looks like
// one, so that two different IDs never get the same text. An empty ID becomes
// "<>". Do not call it when there is no ID entry.
func ElementIDText(id string) string {
	if id != "" && isPlain(id) && !hexIDPattern.MatchString(id) {
		return id
	}
	return fmt.Sprintf("<%X>", id)
}

// isPlain reports whether s is UTF-8 without control characters.
func isPlain(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// validObject reports whether s is an indirect reference. A generation number
// is at most 65535.
func validObject(s string) bool {
	match := objectPattern.FindStringSubmatch(s)
	if match == nil {
		return false
	}
	_, err := strconv.ParseUint(match[1], 10, 16)
	return err == nil
}

func (l Location) validate() error {
	// First, because the patterns below are slow on long text.
	for _, field := range []struct {
		name, text string
		most       int
	}{
		{"text", l.Text, MaxLocationText},
		{"heading", l.Under, MaxLocationText},
		{"structure path", l.StructPath, MaxStructPath},
		{"element id", l.ElementID, MaxElementID},
		{"font name", l.Font, MaxFont},
	} {
		if utf8.RuneCountInString(field.text) > field.most {
			return fmt.Errorf("%s is longer than %d characters", field.name, field.most)
		}
		if !utf8.ValidString(field.text) {
			return fmt.Errorf("%s %q is not UTF-8", field.name, field.text)
		}
	}
	switch l.On {
	case OnElement, OnAnnotation:
		if l.Page == 0 && l.StructPath == "" && l.Object == "" && l.ElementID == "" {
			return fmt.Errorf("%s location has no page, path, object or element id", l.On)
		}
	case OnFont:
		if l.Page == 0 && l.Object == "" && l.Font == "" {
			return errors.New("font location has no page, object or name")
		}
		if l.StructPath != "" || l.ElementID != "" {
			return errors.New("font location has a path or an element id")
		}
	case OnPage:
		if l.Page == 0 {
			return errors.New("page location has no page")
		}
	case OnDocument:
		if l.Page != 0 || l.StructPath != "" {
			return errors.New("document location has a page or a path")
		}
	case OnUnknown:
		if !kebabCase.MatchString(l.Why) {
			return fmt.Errorf("unknown location has invalid reason %q", l.Why)
		}
	default:
		return fmt.Errorf("invalid location on %q", l.On)
	}
	switch {
	case l.On != OnUnknown && l.Why != "":
		return fmt.Errorf("%s location has a reason for being unknown", l.On)
	case l.On != OnFont && l.Font != "":
		return fmt.Errorf("%s location has a font name", l.On)
	case l.Font != "" && !namePattern.MatchString(l.Font):
		return fmt.Errorf("invalid font name %q", l.Font)
	case l.Page < 0:
		return errors.New("page is negative")
	case l.StructPath != "" && !structPathPattern.MatchString(l.StructPath):
		return fmt.Errorf("invalid structure path %q", l.StructPath)
	case l.Object != "" && !validObject(l.Object):
		return fmt.Errorf("invalid object %q", l.Object)
	case l.Page == 0 && (len(l.MCIDs) > 0 || l.BBox != nil):
		return errors.New("mcids and bbox need a page")
	case len(l.MCIDs) > MaxMCIDs:
		return fmt.Errorf("more than %d mcids", MaxMCIDs)
	case l.MCIDsTruncated && len(l.MCIDs) != MaxMCIDs:
		return fmt.Errorf("mcids are marked as truncated with fewer than %d", MaxMCIDs)
	case !isPlain(l.ElementID):
		return fmt.Errorf("element id %q has control characters", l.ElementID)
	}
	for _, mcid := range l.MCIDs {
		if mcid < 0 {
			return errors.New("mcid is negative")
		}
	}
	if l.BBox != nil {
		return validateBBox(*l.BBox)
	}
	return nil
}

func validateBBox(box [4]float64) error {
	for _, v := range box {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("bbox is not finite")
		}
	}
	if box[0] > box[2] || box[1] > box[3] {
		return errors.New("bbox corners are not in order")
	}
	return nil
}
