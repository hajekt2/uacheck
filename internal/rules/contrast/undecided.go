package contrast

import (
	"fmt"
	"strings"

	"ua1.dev/uacheck/internal/rule"
)

// undecidedPage records a page whose contrast could not be decided.
type undecidedPage struct {
	// page is 1-based.
	page  int
	code  string
	why   string
	later int
}

const (
	gapRenderBudget  = "render-budget"
	gapRenderStopped = "render-stopped"
	gapPageTime      = "page-time"
)

// undecidedCauses maps internal page-evaluation gaps to reader-facing finding
// codes and explanations.
var undecidedCauses = []struct{ code, why, gaps string }{
	{"page-content-invalid", "its content has a syntax error or an operator that is not allowed in its place",
		`content-scan content-operator content-operands restore-without-save cm-operands tf-operands tr-operands tr-range
		text-state-operands tm-operands td-operands tj-operands quote-operands double-quote-operands tj-array-operands
		tj-array-element marked-operands marked-underflow compatibility-underflow inline-image-dictionary cs-operands
		gray-operands rgb-operands cmyk-operands do-operands colour-last-operand colour-components`},
	{"page-content-limit", "it or the document has more content, or content nested more deeply, than uacheck reads",
		"content-budget work-limit form-depth"},
	{"inline-image-not-supported", "uacheck cannot tell where the data of an inline image on it ends",
		"inline-image-unsupported"},
	{"page-parts-unreadable", "the page, a form XObject on it or a resource it uses is missing, damaged or too large",
		`page-dictionary page-content xobject xobject-subtype xobject-form form-stream form-resources form-matrix
		form-cycle`},
	{"form-not-supported", "a form XObject on it shows text or has no resources of its own, which uacheck does not support yet",
		"form-leaf-geometry form-resources-absent"},
	{"font-unreadable", "a font on it is missing or damaged, or lacks the measurements that say where the text is",
		`font font-subtype font-bold font-descriptor font-ascent font-descent font-box font-widths font-widths-range
		font-encoding-missing descendant-fonts font-code-width`},
	{"font-not-supported", "it uses a Type 3 font, vertical writing or a character map that uacheck does not support yet",
		"type3-font vertical-writing font-cmap"},
	{"page-text-unreadable", "the characters of some text on it are not known", "text-decoder code-split simple-font-table"},
	{"text-position-unresolved", "the position or size of some text on it is not known",
		"zero-size glyph-box text-box text_box membership"},
	{"text-colour-unresolved", "a colour space on it is damaged or not supported yet, or the colour of some text is not known",
		"colour-space colour-branch text-colour text-channel-precondition site_results"},
	{"page-box-unresolved", "it is rotated or its size is not known", "page-box page_box page-rotate"},
	{"image-too-large", "it can show an image that is too large for the renderer", "image-too-large"},
	{"page-not-drawn", "the renderer could not draw it", "render-failed render-cancelled"},
	{"page-drawing-timeout", "the renderer needed more than its 20 seconds to draw it, which can happen on a busy computer", "render-deadline"},
	{"page-drawing-stopped", "uacheck stops drawing pages after one that took too long or three that could not be drawn", gapRenderStopped},
	{"page-drawing-stopped", "the time for reading and drawing the pages of this file was used up, and a longer -timeout gives more", gapPageTime},
	{"page-drawing-limit", "uacheck looks at the background of at most 100 pages of a document", gapRenderBudget},
	{"contrast-borderline", "the background changes behind a character, so part of it has enough contrast and part has not",
		"contrast-site-proportion"},
}

var causeOfGap = func() map[string]int {
	rows := map[string]int{}
	for i, cause := range undecidedCauses {
		for _, gap := range strings.Fields(cause.gaps) {
			rows[gap] = i
		}
	}
	return rows
}()

// appendUndecidedPage records one undecided page, collapsing consecutive
// document-wide drawing stops/limits into a single entry with a later_pages
// count.
func appendUndecidedPage(pages []undecidedPage, index int, gap string) []undecidedPage {
	page := undecidedPage{page: index + 1, code: "page-unresolved", why: "something on it is not known"}
	if row, ok := causeOfGap[gap]; ok {
		page.code, page.why = undecidedCauses[row].code, undecidedCauses[row].why
	}
	if gap == gapRenderBudget || gap == gapRenderStopped || gap == gapPageTime {
		for i := range pages {
			if pages[i].code == page.code {
				pages[i].later++
				return pages
			}
		}
	}
	return append(pages, page)
}

func undecidedPageFinding(page undecidedPage) rule.Finding {
	f := rule.Finding{
		RuleID:  RuleID,
		Outcome: rule.OutcomeUndecided,
		Code:    page.code,
		Target:  rule.PageTarget(page.page),
		Message: "The text on this page was not checked, because " + page.why + ".",
	}
	if page.later > 0 {
		f.Message += fmt.Sprintf(" The same is true for later pages: %d.", page.later)
		f.Facts = map[string]any{"later_pages": page.later}
	}
	return f
}
