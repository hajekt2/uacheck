// Package engine runs every rule of the catalogue over one document.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/annotations"
	"ua1.dev/uacheck/internal/rules/contrast"
	"ua1.dev/uacheck/internal/rules/document"
	"ua1.dev/uacheck/internal/rules/figures"
	"ua1.dev/uacheck/internal/rules/fonts"
	"ua1.dev/uacheck/internal/rules/forms"
	"ua1.dev/uacheck/internal/rules/headings"
	"ua1.dev/uacheck/internal/rules/layout"
	"ua1.dev/uacheck/internal/rules/lists"
	"ua1.dev/uacheck/internal/rules/notes"
	"ua1.dev/uacheck/internal/rules/quality"
	"ua1.dev/uacheck/internal/rules/structure"
	"ua1.dev/uacheck/internal/rules/tables"
	"ua1.dev/uacheck/internal/rules/text"
	"ua1.dev/uacheck/internal/rules/toc"
)

// Rule is the check behind one catalogue entry.
type Rule struct {
	ID string
	// Run fills the targets of its findings; the engine derives their locations
	// and IDs. A finding may leave out its RuleID.
	//
	// An error that is a cancellation or a deadline ends the whole run, without any
	// result, so a rule returns one only when the caller stopped it. After any other
	// error the engine keeps the part of the result that is returned with it. A panic
	// loses that part, because nothing is returned.
	Run func(context.Context, *facts.Document) (rule.Result, error)
}

// rules lists the check of every rule in the catalogue.
var rules = []Rule{
	{"figure-alternative-text", figures.AlternativeText},
	{"alternative-text-not-path", figures.AlternativeTextNotPath},
	{"text-elements-carry-no-alternative-text", figures.TextWithoutAlternative},
	{"figure-bounding-box", figures.BoundingBox},
	{"figure-element-placement", figures.Placement},
	{"formula-alternative-text", figures.FormulaAlternativeText},
	{"formula-element-placement", figures.FormulaPlacement},
	{"annotation-alternative-description", annotations.AlternativeDescription},
	{"link-annotation-contents", annotations.LinkContents},
	{"annotation-text-declares-language", annotations.TextDeclaresLanguage},
	{"no-trapnet-annotations", annotations.NoTrapNet},
	{"page-tab-order-follows-structure", annotations.TabOrder},
	{"annotation-tagged-annot", annotations.TaggedAnnot},
	{"link-annotation-tagged-link", annotations.TaggedLink},
	{"printermark-annotation-not-tagged", annotations.PrinterMarkNotTagged},
	{"printermark-appearance-is-artifact", annotations.PrinterMarkAppearance},
	{"media-clip-has-content-type", annotations.MediaClipContentType},
	{"media-clip-has-alt-text", annotations.MediaClipAltText},
	{"widget-annotation-tagged-form", annotations.TaggedForm},
	{"form-field-alternative-description", annotations.FormFieldDescription},
	{"form-field-text-declares-language", forms.FieldTextDeclaresLanguage},
	{"form-not-dynamic-xfa", forms.DynamicXFA},
	{"fonts-embedded", fonts.Embedded},
	{"embedded-font-contains-used-glyphs", fonts.UsedGlyphs},
	{"font-subset-charset-matches", fonts.SubsetCharSet},
	{"font-subset-cidset-matches", fonts.SubsetCIDSet},
	{"font-glyph-widths-match", fonts.GlyphWidths},
	{"no-notdef-glyph-referenced", fonts.NoNotdefGlyph},
	{"non-symbolic-truetype-has-non-symbolic-cmap", fonts.NonSymbolicCMap},
	{"non-symbolic-truetype-glyphs-in-cmap", fonts.NonSymbolicGlyphLookup},
	{"non-symbolic-truetype-font-declares-encoding", fonts.DeclaredEncoding},
	{"non-symbolic-truetype-names-standard", fonts.StandardGlyphNames},
	{"non-symbolic-truetype-differences-unicode-cmap", fonts.DifferencesUnicodeCMap},
	{"symbolic-truetype-font-declares-no-encoding", fonts.NoEncoding},
	{"symbolic-truetype-has-cmap", fonts.SymbolicCMap},
	{"symbolic-truetype-has-symbol-cmap", fonts.SymbolicSymbolCMap},
	{"cmap-predefined-or-embedded", fonts.EmbeddedCMap},
	{"cmap-writing-mode-consistent", fonts.SameWritingMode},
	{"cmap-references-only-predefined-cmaps", fonts.PredefinedReferences},
	{"composite-font-registry-matches", fonts.SameRegistry},
	{"composite-font-ordering-matches", fonts.SameOrdering},
	{"composite-font-supplement-not-lower", fonts.SupplementNotLower},
	{"cidtogidmap-entry-present", fonts.GlyphMap},
	{"text-maps-to-unicode", fonts.Unicode},
	{"tounicode-no-invalid-values", fonts.UnicodeValues},
	{"caption-element-placement", tables.Caption},
	{"table-element-placement", tables.Table},
	{"tbody-element-placement", tables.TableBody},
	{"tfoot-element-placement", tables.TableFoot},
	{"thead-element-placement", tables.TableHead},
	{"tr-element-placement", tables.Row},
	{"td-element-placement", tables.DataCell},
	{"th-element-placement", tables.HeaderCell},
	{"table-header-association", tables.HeaderAssociation},
	{"table-header-and-data-cells", tables.HeaderAndDataCells},
	{"table-rows-regular", tables.RegularRows},
	{"headings-present", headings.Present},
	{"outline-present-headings", headings.Bookmarks},
	{"first-numbered-heading-h1", headings.FirstIsH1},
	{"numbered-headings-do-not-skip-level", headings.LevelsNotSkipped},
	{"one-generic-heading-per-parent", headings.OneGenericPerParent},
	{"one-heading-style-per-document", headings.OneStyle},
	{"section-titles-tagged-headings", headings.TitlesTagged},
	{"heading-levels-match-numbers", headings.LevelsMatchNumbers},
	{"headings-are-titles", headings.AreTitles},
	{"toc-entry-links-heading", headings.EntriesLeadToHeadings},
	{"l-element-placement", lists.List},
	{"li-element-placement", lists.Item},
	{"lbody-element-placement", lists.Body},
	{"lbl-element-placement", lists.Label},
	{"list-item-one-body", lists.OneBody},
	{"note-id", notes.ID},
	{"note-ids-unique", notes.UniqueIDs},
	{"note-label", notes.Label},
	{"note-referring-link", notes.ReferringLink},
	{"note-sits-beside-paragraph", notes.OutsideParagraph},
	{"ruby-element-placement", text.Ruby},
	{"rb-element-placement", text.BaseText},
	{"rt-element-placement", text.AnnotationText},
	{"rp-element-placement", text.RubyPunctuation},
	{"warichu-element-placement", text.Warichu},
	{"wt-element-placement", text.WarichuText},
	{"wp-element-placement", text.WarichuPunctuation},
	{"text-runs-declare-their-language", text.TextRunsLanguage},
	{"actualtext-declares-language", text.ActualTextLanguage},
	{"alternative-text-declares-language", text.AlternativeTextLanguage},
	{"expansion-text-declares-language", text.ExpansionTextLanguage},
	{"toc-element-placement", toc.Contents},
	{"toci-element-placement", toc.Entry},
	{"toc-entry-contains-one-link", toc.OneLink},
	{"p-element-placement", layout.Paragraph},
	{"document-structure-root", layout.Document},
	{"part-element-placement", layout.Part},
	{"private-element-placement", layout.Private},
	{"art-element-placement", layout.Art},
	{"blockquote-element-placement", layout.BlockQuote},
	{"div-element-placement", layout.Div},
	{"sect-element-placement", layout.Sect},
	{"bibentry-element-placement", layout.BibEntry},
	{"code-element-placement", layout.Code},
	{"quote-element-placement", layout.Quote},
	{"span-element-placement", layout.Span},
	{"h-element-placement", layout.H},
	{"h1-element-placement", layout.H1},
	{"h2-element-placement", layout.H2},
	{"h3-element-placement", layout.H3},
	{"h4-element-placement", layout.H4},
	{"h5-element-placement", layout.H5},
	{"h6-element-placement", layout.H6},
	{"index-element-placement", layout.Index},
	{"annot-element-placement", layout.Annot},
	{"form-element-placement", layout.Form},
	{"link-element-placement", layout.Link},
	{"note-element-placement", layout.Note},
	{"reference-element-placement", layout.Reference},
	{"encryption-permissions-present", document.EncryptionPermissions},
	{"encryption-allows-accessibility", document.EncryptionAccessibility},
	{"document-marked-tagged", document.MarkedTagged},
	{"no-suspect-content-flagged", document.NoSuspects},
	{"optional-content-configuration-name", document.OptionalContentConfigurationName},
	{"optional-content-declares-no-usage-state", document.OptionalContentDeclaresNoUsageState},
	{"embedded-file-carries-names", document.EmbeddedFileCarriesNames},
	{"display-document-title-preference", document.DisplayTitle},
	{"pdf-ua-version-identifier-present", document.PDFUAIdentifier},
	{"metadata-stream-present", document.MetadataStreamPresent},
	{"document-title-metadata", document.MetadataTitle},
	{"document-title-not-path", document.TitleNotPath},
	{"document-language-names-known-language", document.LanguageKnown},
	{"document-language-well-formed", document.LanguageWellFormed},
	{"outline-text-declares-language", document.OutlineLanguage},
	{"metadata-text-declares-language", document.MetadataLanguage},
	{"no-reference-xobjects", document.NoReferenceXObjects},
	{"no-reused-mcid-form-xobjects", document.FormContentUsedOnce},
	{"pdf-syntax", document.Syntax},
	{"standard-roles-not-remapped", structure.StandardRolesNotRemapped},
	{"role-map-no-loop", structure.RoleMapNoLoop},
	{"custom-roles-reach-standard-type", structure.CustomRolesReachStandardType},
	{"body-text-not-artifact", quality.BodyTextNotArtifact},
	{"tagged-content-stays-on-page", quality.TaggedContentStaysOnPage},
	{"tagged-text-not-only-whitespace", quality.TaggedTextNotOnlyWhitespace},
	{"link-like-text-tagged-link", quality.LinkLikeTextTaggedLink},
	{"blocks-read-top-down", quality.BlocksReadTopDown},
	{"lines-read-top-down", quality.LinesReadTopDown},
	{"table-cells-read-in-order", quality.TableCellsReadInOrder},
	{"replacement-text-matches-page", quality.ReplacementTextMatchesPage},
	{"declared-language-fits-text", quality.DeclaredLanguageFitsText},
	{"content-tagged-or-artifact", structure.ContentTaggedOrArtifact},
	{"tagged-content-not-artifact", structure.TaggedContentNotArtifact},
	{"artifact-content-not-tagged", structure.ArtifactContentNotTagged},
	{"marked-content-sits-legal-position", structure.MarkedContentInLegalPosition},
	{"parent-tree-matches-pages", structure.ParentTreeMatchesPages},
	{"structure-elements-know-their-parent", structure.StructureElementsKnowTheirParent},
	{"structure-elements-well-formed", structure.StructureElementsWellFormed},
	{"structure-elements-listed-once", structure.StructureElementsListedOnce},
	{"text-contrast", contrast.TextContrast},
}

// How many findings are kept. The others are only counted, in Result.Dropped: a
// small file can have a finding for each of 500,000 elements in many rules, and
// their places take more time and memory than the rules themselves.
const (
	// MaxFindings is the most for one rule and outcome. The text of help and
	// docs/usage.md name it.
	MaxFindings = 10_000
	// enoughFindings is the number for a whole document after which every
	// further rule keeps only fewFindings for each outcome.
	enoughFindings = 50_000
	// enoughBytes does the same for the size as JSON, and the rule that would pass
	// it keeps only fewFindings too: the path of one element can take 6,000 bytes,
	// and the output of a worker is limited. It is no promise that the output fits,
	// because the length of Location.MCIDs has no limit.
	enoughBytes = 64 << 20
	fewFindings = 100
)

// Run checks doc with every rule and returns one result per catalogue entry, in
// catalogue order. A rule that breaks costs only its own answer. The error is a
// cancellation, a deadline or a mistake in the rule lists; there are no partial
// results then.
func Run(ctx context.Context, doc *facts.Document) ([]rule.Result, error) {
	catalogue, err := rule.Builtin()
	if err != nil {
		return nil, err
	}
	doc.ExpectContentGeometry()
	return run(ctx, catalogue.Definitions(), runOrder(rules), doc)
}

// runOrder places text-contrast after all other rules because page rasterization
// may take up to half of the remaining time budget and must not starve faster
// rules.
func runOrder(rules []Rule) []Rule {
	list := make([]Rule, 0, len(rules))
	var late []Rule
	for _, r := range rules {
		if r.ID == contrast.RuleID {
			late = append(late, r)
			continue
		}
		list = append(list, r)
	}
	return append(list, late...)
}

func run(ctx context.Context, defs []rule.Definition, list []Rule, doc *facts.Document) ([]rule.Result, error) {
	index := make(map[string]int, len(defs))
	for i, def := range defs {
		index[def.ID] = i
	}
	results := make([]rule.Result, len(defs))
	limit, kept, keptBytes := MaxFindings, 0, 0
	for _, r := range list {
		i, known := index[r.ID]
		if !known {
			return nil, fmt.Errorf("engine: rule %q is not in the catalogue", r.ID)
		}
		if results[i].RuleID != "" {
			return nil, fmt.Errorf("engine: rule %q is listed twice", r.ID)
		}
		result, err := runRule(ctx, r, doc, limit)
		if err != nil {
			return nil, fmt.Errorf("engine: stopped at rule %s: %w", r.ID, err)
		}
		if limit > fewFindings {
			keptBytes += jsonBytes(result)
			if keptBytes > enoughBytes {
				limit = fewFindings
				shorten(&result, limit)
			}
		}
		results[i] = result
		if kept += len(result.Findings); kept >= enoughFindings {
			limit = fewFindings
		}
	}
	for i, def := range defs {
		if results[i].RuleID != "" {
			continue
		}
		result, err := broken(ctx, def.ID, rule.Result{}, "rule-not-run", "No check exists for this rule, so it was not decided.", nil, MaxFindings)
		if err != nil {
			return nil, fmt.Errorf("engine: stopped at rule %s: %w", def.ID, err)
		}
		results[i] = result
	}
	return results, nil
}

// jsonBytes is the size of a result in the output of a worker.
func jsonBytes(r rule.Result) int {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(r) // JSON can hold every valid result.
	return out.Len()
}

// runRule returns a valid result for every way a rule can end, with at most limit
// findings of each outcome. The error is always a cancellation or a deadline. That
// includes the reader's own time limit, which a rule passes on while ctx is still
// alive.
//
// The limit does not change the outcome or the counts, also when the rule broke:
// everything that a rule wrote is looked at before the first finding is dropped. Only
// a place that cannot be found, and a finding with the ID of another, go unnoticed
// among the dropped ones, because both take the work that the limit saves.
func runRule(ctx context.Context, r Rule, doc *facts.Document, limit int) (rule.Result, error) {
	if err := ctx.Err(); err != nil {
		return rule.Result{}, err
	}
	var result rule.Result
	err := guard(func() (err error) {
		result, err = r.Run(ctx, doc)
		return err
	})
	if stop := stopOf(ctx, err); stop != nil {
		return rule.Result{}, stop
	}
	for i := range result.Findings {
		if f := &result.Findings[i]; f.RuleID == "" {
			f.RuleID = r.ID
		}
	}
	if err != nil {
		return broken(ctx, r.ID, result, "rule-stopped", "The rule stopped because of an internal error, so its answer is incomplete.", err, limit)
	}
	if result.RuleID != r.ID {
		err = fmt.Errorf("result belongs to rule %q", result.RuleID)
	} else {
		err = guard(result.ValidateReported)
	}
	if err == nil {
		shorten(&result, limit)
		err = guard(func() error { return result.Complete(ctx) })
	}
	if stop := stopOf(ctx, err); stop != nil {
		return rule.Result{}, stop
	}
	if err != nil {
		return broken(ctx, r.ID, result, "rule-result-invalid", "The rule gave an answer that contradicts itself, so it cannot be relied on.", err, limit)
	}
	return result, nil
}

// shorten keeps the first findings of each outcome, up to limit, and counts the
// others. It makes a new list, so that the memory of a long one becomes free.
func shorten(r *rule.Result, limit int) {
	if len(r.Findings) <= limit {
		return
	}
	seen := map[rule.Outcome]int{}
	var kept []rule.Finding
	for _, f := range r.Findings {
		if seen[f.Outcome]++; seen[f.Outcome] <= limit {
			kept = append(kept, f)
		} else {
			r.Drop(f.Outcome, 1)
		}
	}
	r.Findings = kept
}

// stopOf returns the cancellation or deadline that err passes on or that ctx
// has reached, also when the rule or Complete did not notice it. Looking into
// err runs code of the rule, so a panic there only means that err is no stop.
func stopOf(ctx context.Context, err error) error {
	for _, stop := range []error{context.Canceled, context.DeadlineExceeded} {
		is := false
		_ = guard(func() error { is = errors.Is(err, stop); return nil })
		if is {
			return stop
		}
	}
	return ctx.Err()
}

// guard turns a panic into an error that says where it happened.
func guard(f func() error) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = errors.New("panic" + panicPlace() + ": " + textOf(value))
		}
	}()
	return f()
}

// panicPlace names the function and line that panicked, without the directory.
// It must be called while the panic is being recovered: the stack then still has
// the frames below the panic.
func panicPlace() string {
	callers := make([]uintptr, 64)
	frames := runtime.CallersFrames(callers[:runtime.Callers(1, callers)])
	panicked := false
	for {
		frame, more := frames.Next()
		inRuntime := strings.HasPrefix(frame.Function, "runtime.")
		if panicked && !inRuntime {
			return fmt.Sprintf(" in %s, %s:%d", path.Base(frame.Function), filepath.Base(frame.File), frame.Line)
		}
		panicked = panicked || frame.Function == "runtime.gopanic"
		if !more {
			return ""
		}
	}
}

// engineTarget is the document in a finding of the engine itself. Its identity
// type keeps the ID apart from every finding of a rule, also one about the
// document with the same code.
type engineTarget struct{}

func (engineTarget) Locate(context.Context) (rule.Location, rule.Identity, error) {
	return rule.Location{On: rule.OnDocument}, rule.Identity{Type: "engine", N: 1}, nil
}

// bySeverity orders the outcomes of findings, the most serious first.
var bySeverity = []rule.Outcome{rule.OutcomeFail, rule.OutcomeWarn, rule.OutcomeError, rule.OutcomeUndecided, rule.OutcomeReview}

// broken replaces the result of a rule that broke. It adds one error finding
// that says so and keeps whatever the rule reported that can still be used: every
// positive count and, up to limit for each outcome, every valid finding. A finding
// that names another rule says nothing about this one. Of findings with the same ID
// only one can stay, the most serious. The error is always a cancellation or a
// deadline.
func broken(ctx context.Context, id string, reported rule.Result, code, message string, cause error, limit int) (rule.Result, error) {
	reported.Findings = slices.DeleteFunc(slices.Clone(reported.Findings), func(f rule.Finding) bool { return f.RuleID != id })
	problem := rule.Finding{RuleID: id, Outcome: rule.OutcomeError, Code: code, Message: message, Target: engineTarget{}}
	if cause != nil {
		problem.Facts = map[string]any{"error": textOf(cause)}
	}
	out := rule.Result{RuleID: id, Outcome: rule.OutcomeError, Counts: rule.Counts{
		Passed: max(0, reported.Counts.Passed),
		Warned: usableCount(reported.Counts.Warned, reported, rule.OutcomeWarn),
		Failed: usableCount(reported.Counts.Failed, reported, rule.OutcomeFail),
	}}
	// An invalid finding has proved its item above and is of no further use.
	reported.Findings = slices.DeleteFunc(reported.Findings, func(f rule.Finding) bool {
		return guard(func() error { return f.ValidateReported(id) }) != nil
	})
	maps.DeleteFunc(reported.Dropped, func(o rule.Outcome, n int) bool { return n < 1 || !slices.Contains(bySeverity, o) })
	shorten(&reported, limit)
	out.Dropped = reported.Dropped
	place := map[string]int{}
	for _, f := range append([]rule.Finding{problem}, reported.Findings...) {
		probe := rule.Result{RuleID: id, Outcome: rule.OutcomeFail, Counts: rule.Counts{Warned: 1, Failed: 1}, Findings: []rule.Finding{f}}
		if len(out.Findings) > 0 {
			// Beside an error finding every usable finding is valid.
			probe.Findings = append(probe.Findings, problem)
		}
		err := guard(func() error { return probe.Complete(ctx) })
		if stop := stopOf(ctx, err); stop != nil {
			return rule.Result{}, stop
		}
		if err != nil {
			continue
		}
		f = probe.Findings[0]
		if i, taken := place[f.ID]; !taken {
			place[f.ID] = len(out.Findings)
			out.Findings = append(out.Findings, f)
		} else if slices.Index(bySeverity, f.Outcome) < slices.Index(bySeverity, out.Findings[i].Outcome) {
			out.Findings[i] = f
		}
	}
	switch {
	case out.Counts.Failed > 0:
		out.Outcome = rule.OutcomeFail
	case out.Counts.Warned > 0:
		out.Outcome = rule.OutcomeWarn
	}
	return out, nil
}

// usableCount keeps a positive count, because several findings can be about one
// item. Without one, the outcome or a finding of r still proves one item.
func usableCount(count int, r rule.Result, outcome rule.Outcome) int {
	if count > 0 {
		return count
	}
	if r.Outcome == outcome || r.Dropped[outcome] > 0 || slices.ContainsFunc(r.Findings, func(f rule.Finding) bool { return f.Outcome == outcome }) {
		return 1
	}
	return 0
}

// maxErrorText is the most characters of an internal error a finding carries.
const maxErrorText = 200

// textOf writes an error or the value of a panic. Both can come from a rule, and
// writing them can panic again.
func textOf(value any) (text string) {
	defer func() {
		if recover() != nil {
			text = "error without readable text"
		}
	}()
	runes := []rune(strings.ToValidUTF8(fmt.Sprint(value), "?"))
	return string(runes[:min(len(runes), maxErrorText)])
}
