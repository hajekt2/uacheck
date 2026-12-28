// Package contrast implements the native text-contrast quality rule.
//
// It evaluates visible text runs against their rendered page backgrounds using
// WCAG 2.1 contrast thresholds (4.5:1 for regular text, 3.0:1 for large text at
// 18pt or 14pt bold and larger). Low-contrast text emits warnings (never
// conformance failures), and pages whose contrast cannot be determined are
// reported as undecided with their cause.
package contrast

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/raster"
	"ua1.dev/uacheck/internal/rule"
)

// RuleID is the catalogue identifier of the text-contrast quality rule.
const RuleID = "text-contrast"

// documentRenderPageBudget is the maximum number of pages of one document whose
// backgrounds are sampled. Later pages are reported as undecided. Tests may
// lower this value.
var documentRenderPageBudget = 100

// maxRenderFailures is the number of failed page renders after which drawing
// stops for the remainder of the document.
const maxRenderFailures = 3

// renderPageBudget tracks remaining page renders, failure counts, and the time
// deadline allotted to contrast checking for one document.
type renderPageBudget struct {
	remaining int
	failures  int
	until     time.Time
}

func newPageBudget(ctx context.Context) (*renderPageBudget, context.Context, context.CancelFunc) {
	budget := &renderPageBudget{remaining: documentRenderPageBudget}
	deadline, limited := ctx.Deadline()
	if !limited {
		return budget, ctx, func() {}
	}
	now := time.Now()
	budget.until = now.Add(deadline.Sub(now) / 2)
	ctx, cancel := context.WithDeadline(ctx, budget.until)
	return budget, ctx, cancel
}

func (b *renderPageBudget) timeUp() bool {
	return !b.until.IsZero() && !time.Now().Before(b.until)
}

func (b *renderPageBudget) takePage() string {
	switch {
	case b.failures >= maxRenderFailures:
		return gapRenderStopped
	case b.timeUp():
		return gapPageTime
	case b.remaining <= 0:
		return gapRenderBudget
	}
	b.remaining--
	return ""
}

func (b *renderPageBudget) failed(err error) string {
	b.failures++
	if errors.Is(err, raster.ErrRenderDeadline) {
		if b.timeUp() {
			return gapPageTime
		}
		b.failures = maxRenderFailures
		return "render-deadline"
	}
	return "render-failed"
}

// TextContrast checks that visible text has sufficient contrast against its
// background. Low-contrast runs emit OutcomeWarn findings with page locations,
// bounding boxes, and measured contrast facts. Pages that cannot be evaluated
// emit OutcomeUndecided findings without discarding proven findings on other
// pages.
func TextContrast(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	if err := ctx.Err(); err != nil {
		return rule.Result{}, err
	}
	if doc == nil || doc.PDF == nil || len(doc.Data) == 0 {
		return documentUndecided("document-unavailable", "The document could not be read, so text contrast was not checked."), nil
	}
	whole := ctx
	budget, ctx, cancel := newPageBudget(whole)
	defer cancel()

	content, err := doc.PDF.ContentSyntaxWithoutTrace(ctx, nil)
	if ctxErr := whole.Err(); ctxErr != nil {
		return rule.Result{}, ctxErr
	}
	if err != nil && !budget.timeUp() {
		return documentUndecided("content-syntax-unavailable", "The page content could not be read, so text contrast was not checked."), nil
	}
	if content == nil {
		content = &pdf.ContentFacts{}
	}
	if content.Stopped {
		return documentUndecided("content-work-limit", "The document has more content than uacheck reads, so text contrast was not checked."), nil
	}

	pageTreeIncomplete := doc.PDF.PageCountMismatch
	if !pageTreeIncomplete && !budget.timeUp() {
		allPages, err := doc.AllPagesRead(ctx)
		if ctxErr := whole.Err(); ctxErr != nil {
			return rule.Result{}, ctxErr
		}
		if !budget.timeUp() && (err != nil || !allPages) {
			pageTreeIncomplete = true
		}
	}

	decoded := indexDecodedShows(content)
	reader := newPageReader(ctx, doc.PDF)
	reader.simpleSource = contentLimitReached(content) || simpleSourceUsed(content)
	reader.fontSources = fontSourcesFrom(content.Fonts)

	result := rule.Result{RuleID: RuleID}
	var undecidedPages []undecidedPage

	pages := raster.NewDocument(doc.Data)
	defer pages.Close()

	for _, page := range doc.PDF.Pages {
		if budget.timeUp() {
			undecidedPages = appendUndecidedPage(undecidedPages, page.Index, gapPageTime)
			continue
		}
		// Each page starts with a fresh lookup budget so one complex page does
		// not starve later pages.
		reader.budget = pdf.DefaultLimits().Nodes
		pageOutcome, gap := reader.evaluatePage(ctx, pages, page, decoded, budget)
		if err := whole.Err(); err != nil {
			return rule.Result{}, err
		}
		if budget.timeUp() {
			gap = gapPageTime
		}
		if gap != "" {
			undecidedPages = appendUndecidedPage(undecidedPages, page.Index, gap)
			continue
		}
		result.Counts.Passed += pageOutcome.passed
		result.Counts.Warned += pageOutcome.warned
		result.Findings = append(result.Findings, pageOutcome.findings...)
	}

	if pageTreeIncomplete {
		result.Findings = append(result.Findings, rule.Finding{
			RuleID:  RuleID,
			Outcome: rule.OutcomeUndecided,
			Code:    "page-tree-incomplete",
			Message: "The page tree does not account for every page, so some pages may not have been checked.",
			Target:  rule.DocumentTarget(),
		})
	} else if len(doc.PDF.Pages) == 0 && budget.timeUp() {
		return documentUndecided("page-drawing-stopped", "The time for reading and drawing the pages of this file was used up, so text contrast was not checked."), nil
	}
	for _, up := range undecidedPages {
		result.Findings = append(result.Findings, undecidedPageFinding(up))
	}

	switch {
	case result.Counts.Warned > 0:
		result.Outcome = rule.OutcomeWarn
	case len(result.Findings) > 0:
		result.Outcome = rule.OutcomeUndecided
	case result.Counts.Passed > 0:
		result.Outcome = rule.OutcomePass
	default:
		result.Outcome = rule.OutcomeNotApplicable
	}
	return result, nil
}

func documentUndecided(code, message string) rule.Result {
	return rule.Result{
		RuleID:  RuleID,
		Outcome: rule.OutcomeUndecided,
		Findings: []rule.Finding{{
			RuleID:  RuleID,
			Outcome: rule.OutcomeUndecided,
			Code:    code,
			Message: message,
			Target:  rule.DocumentTarget(),
		}},
	}
}

type pageResult struct {
	passed   int
	warned   int
	findings []rule.Finding
}

// pageProjection holds one page's visible box, origin, text runs, and lazy
// background bitmap.
type pageProjection struct {
	origin pageOrigin
	box    *rect
	runs   []pdfRun
	render func(context.Context) (bitmap, string)
	bitmap *pageBitmap
}

type pageBitmap struct {
	rendered bool
	value    bitmap
	gap      string
}

func (p pageProjection) pageBitmap(ctx context.Context) (bitmap, string) {
	if p.bitmap != nil && p.bitmap.rendered {
		return p.bitmap.value, p.bitmap.gap
	}
	value, gap := p.render(ctx)
	if p.bitmap != nil {
		p.bitmap.rendered, p.bitmap.value, p.bitmap.gap = true, value, gap
	}
	return value, gap
}

func (r *pageReader) evaluatePage(
	ctx context.Context,
	pages *raster.Document,
	page pdf.Page,
	decoded map[pdf.Ref]decodedShows,
	budget *renderPageBudget,
) (pageResult, string) {
	projection, gap := r.projectPage(ctx, pages, page, decoded, budget)
	if gap != "" {
		if r.budget <= 0 || r.decodedBudget <= 0 {
			gap = "work-limit"
		}
		return pageResult{}, gap
	}
	for _, run := range projection.runs {
		if reason := withheldBeforeSites(projection, run); reason != "" {
			return pageResult{}, reason
		}
	}

	var out pageResult
	pageNumber := page.Index + 1
	checkedOnPage := 0

	for _, run := range projection.runs {
		eval := evaluateRun(ctx, projection, run, r.simpleSource)
		if eval.gap != "" {
			drawing := ""
			if projection.bitmap != nil {
				drawing = projection.bitmap.gap
			}
			return pageResult{}, cmp.Or(drawing, eval.gap)
		}
		if eval.skipped {
			continue
		}
		checkedOnPage++
		if eval.lowContrast {
			out.warned++
			out.findings = append(out.findings, lowContrastFinding(pageNumber, checkedOnPage, run, eval))
		} else {
			out.passed++
		}
	}
	return out, ""
}

func (r *pageReader) projectPage(
	ctx context.Context,
	pages *raster.Document,
	page pdf.Page,
	decoded map[pdf.Ref]decodedShows,
	budget *renderPageBudget,
) (pageProjection, string) {
	projection := pageProjection{}
	ref := page.ObjectRef
	dict, err := r.value(pdf.SyntaxValue{Kind: "reference", Ref: &ref})
	if err != nil || dict.Kind != "dictionary" {
		return projection, "page-dictionary"
	}
	if _, present := dict.Dict["Contents"]; !present {
		// A page with no Contents has no text.
		return projection, ""
	}
	boxes, err := r.pageBoxes(dict)
	if err != nil {
		return projection, "page-box"
	}
	rectangle, ok := visiblePage(boxes)
	if !ok {
		return projection, "page-box"
	}
	projection.box = &rectangle
	projection.origin = pageOrigin{Left: rectangle.left, Bottom: rectangle.top}

	chain, err := r.ancestors(dict)
	if err != nil {
		return projection, "page-rotate"
	}
	if rotate, present, rerr := r.inherited(dict, chain, "Rotate", "page-rotate"); rerr != nil {
		return projection, "page-rotate"
	} else if present {
		if rotate.Kind != "integer" || rotate.Integer == nil || *rotate.Integer%360 != 0 {
			return projection, "page-rotate"
		}
	}
	holder, err := r.pageHolder(fmt.Sprintf("page/%d", page.Index), dict)
	if err != nil {
		return projection, "page-content"
	}
	state := initialState()
	margin := r.readPageMargin(dict)
	runs, notes, gap := r.contrastWalk(holder, rectangle, margin, state, decoded[page.ObjectRef])
	if gap != "" {
		return projection, gap
	}
	projection.runs = runs
	pageIndex := page.Index
	knowable := r.doc.Facts.XRefEntriesVerified &&
		pages.Size() <= blankMaxFile && len(holder.data) <= blankMaxContent
	projection.bitmap = &pageBitmap{}
	projection.render = func(ctx context.Context) (bitmap, string) {
		if err := ctx.Err(); err != nil {
			return nil, "render-cancelled"
		}
		if gap := budget.takePage(); gap != "" {
			return nil, gap
		}
		knowable := knowable && !r.misread
		if knowable && notes == nil {
			if blank, known := r.blankPageBitmap(dict, chain, boxes); known {
				return blank, ""
			}
		}
		if gap := r.imageGap(dict, chain, rectangle); gap != "" {
			return nil, gap
		}
		if knowable && notes != nil && !notes.lost && margin > 0 {
			if size, known := r.blankPageBitmap(dict, chain, boxes); known {
				if b := newBackdrop(ctx, notes.paints, rectangle, size); b != nil && b.decides(runs, projection.origin, r.simpleSource) {
					return b, ""
				}
			}
		}
		bm, rerr := pages.RenderPageTextOff(ctx, pageIndex, 1)
		if rerr != nil {
			return nil, budget.failed(rerr)
		}
		return rasterBitmap{bitmap: bm}, ""
	}
	return projection, ""
}

// withheldBeforeSites checks whether a run leaves the page undecided before any
// page bitmap needs to be rendered.
func withheldBeforeSites(projection pageProjection, run pdfRun) string {
	if run.formDepth > 0 {
		return "form-leaf-geometry"
	}
	if run.type3 {
		return "type3-font"
	}
	if run.textUndecided {
		return "simple-font-table"
	}
	if isNullOrWhitespace(&run.text) || run.artifact || run.mode == renderModeInvisible {
		return ""
	}
	if projection.box == nil {
		return "page_box"
	}
	if run.textBox == nil {
		return "text_box"
	}
	overlaps, ok := rectOverlaps(run.textBox, projection.box)
	if !ok {
		return "membership"
	}
	if !overlaps {
		return ""
	}
	if run.mode != 0 && run.mode != 1 && run.mode != 2 {
		return ""
	}
	if !run.colourOK {
		return "text-colour"
	}
	return ""
}

type runEvaluation struct {
	skipped     bool
	lowContrast bool
	gap         string
	required    float64
	largeText   bool
	worstRatio  float64
	worstBg     [3]uint8
	hasWorst    bool
}

// evaluateRun evaluates one projected text run against the page background.
func evaluateRun(ctx context.Context, projection pageProjection, run pdfRun, simpleSource bool) runEvaluation {
	if isNullOrWhitespace(&run.text) || run.artifact || run.mode == renderModeInvisible {
		return runEvaluation{skipped: true}
	}
	if projection.box == nil {
		return runEvaluation{gap: "page_box"}
	}
	if run.textBox == nil {
		return runEvaluation{gap: "text_box"}
	}
	overlaps, ok := rectOverlaps(run.textBox, projection.box)
	if !ok {
		return runEvaluation{gap: "membership"}
	}
	if !overlaps {
		return runEvaluation{skipped: true}
	}
	if run.mode != 0 && run.mode != 1 && run.mode != 2 {
		return runEvaluation{skipped: true}
	}
	if !run.colourOK {
		return runEvaluation{gap: "text-colour"}
	}
	if len(run.glyphs) == 0 {
		return runEvaluation{}
	}

	required := requiredRatio(run.effective, run.bold)
	large := required == largeTextRatio

	bm, gap := projection.pageBitmap(ctx)
	if gap != "" || bm == nil {
		return runEvaluation{gap: cmp.Or(gap, "site_results")}
	}

	samples := make([]glyphSample, len(run.glyphs))
	text := newTextContrast(run.colour, required)
	for i, glyph := range run.glyphs {
		sample, ok := sampleSites(bm, glyph.box, projection.origin, text)
		if !ok {
			return runEvaluation{gap: "site_results"}
		}
		samples[i] = sample
	}

	marginal := simpleSource && proportionMarginal(run.glyphs, samples)
	for i, glyph := range run.glyphs {
		if isNullOrWhitespace(glyph.text) {
			continue
		}
		if !proportionContinues(samples[i].sites[:]) {
			if marginal {
				return runEvaluation{gap: "contrast-site-proportion"}
			}
			return runEvaluation{
				lowContrast: true,
				required:    required,
				largeText:   large,
				worstRatio:  samples[i].worstRatio,
				worstBg:     samples[i].worstBg,
				hasWorst:    samples[i].hasWorst,
			}
		}
	}
	if marginal {
		return runEvaluation{gap: "contrast-site-proportion"}
	}
	return runEvaluation{required: required, largeText: large}
}

// textRunTarget identifies one checked text run on a page.
type textRunTarget struct {
	page int
	n    int
	bbox *[4]float64
}

func (t textRunTarget) Locate(context.Context) (rule.Location, rule.Identity, error) {
	loc := rule.Location{
		On:   rule.OnPage,
		Page: t.page,
		BBox: t.bbox,
	}
	id := rule.Identity{
		Type:    "text-run",
		Content: fmt.Sprintf("page:%d", t.page),
		N:       t.n,
		MayMove: true,
	}
	return loc, id, nil
}

func bboxOf(box *rect) *[4]float64 {
	if box == nil {
		return nil
	}
	x0, x1 := min(box.left, box.right), max(box.left, box.right)
	y0, y1 := min(box.top, box.bottom), max(box.top, box.bottom)
	if !isFinite(x0, y0, x1, y1) {
		return nil
	}
	rx0, ry0, rx1, ry1 := round2(x0), round2(y0), round2(x1), round2(y1)
	if !isFinite(rx0, ry0, rx1, ry1) || rx0 > rx1 || ry0 > ry1 {
		return nil
	}
	return &[4]float64{rx0, ry0, rx1, ry1}
}

func lowContrastFinding(pageNumber, runOrdinal int, run pdfRun, eval runEvaluation) rule.Finding {
	sizeKind := "regular text"
	if eval.largeText {
		sizeKind = "large text"
	}
	factsMap := map[string]any{
		"required_ratio": eval.required,
		"large_text":     eval.largeText,
	}
	var message string
	if eval.hasWorst && isFinite(eval.worstRatio) {
		shown := roundRatioDown(eval.worstRatio, eval.required)
		if isFinite(shown) {
			factsMap["contrast_ratio"] = shown
			factsMap["background"] = rgbHex(eval.worstBg[0], eval.worstBg[1], eval.worstBg[2])
			message = fmt.Sprintf("Text contrast is %s:1, below the %.1f:1 minimum for %s.", formatRatio(shown), eval.required, sizeKind)
		}
	}
	if message == "" {
		message = fmt.Sprintf("Text contrast is below the %.1f:1 minimum for %s.", eval.required, sizeKind)
	}
	if sz := round2(run.effective); isFinite(sz) && sz > 0 {
		factsMap["font_size_pt"] = sz
	}
	if run.colourOK && isFinite(run.colour[0], run.colour[1], run.colour[2]) {
		factsMap["foreground"] = rgbHex(
			uint8(math.Round(clamp01(run.colour[0])*255)),
			uint8(math.Round(clamp01(run.colour[1])*255)),
			uint8(math.Round(clamp01(run.colour[2])*255)),
		)
	}
	return rule.Finding{
		RuleID:  RuleID,
		Outcome: rule.OutcomeWarn,
		Code:    "low-contrast",
		Message: message,
		Facts:   factsMap,
		Target: textRunTarget{
			page: pageNumber,
			n:    runOrdinal,
			bbox: bboxOf(run.textBox),
		},
	}
}
