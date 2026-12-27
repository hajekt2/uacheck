package report

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/rule"
)

// SchemaVersion names the format that spec/uacheck-report-1.schema.json describes.
const SchemaVersion = "uacheck-report-1"

// VerdictError means that no rule gave a result, because the file could not be
// read or the check did not finish.
const VerdictError rule.Verdict = "error"

// DefaultLimit is the usual number of findings shown per rule.
const DefaultLimit = 5

// Options choose what a report shows. They never change the verdict or summary.
type Options struct {
	ToolVersion string
	// Limit is the most findings to show per rule. Zero shows all that the results
	// have.
	Limit int
	// Rules adds the outcome of every rule.
	Rules bool
	// NoText leaves out Location.Text and Location.Under, which quote the document.
	// For a single finding it also leaves out Facts, which can do so.
	NoText bool
	// Flags are for the commands about the file that the text names, such as
	// "-timeout 5m0s". CheckFlags are only for check. They need no quotes in a shell.
	Flags, CheckFlags string
}

// File is the report about one PDF file.
type File struct {
	SchemaVersion string       `json:"schema_version"`
	Tool          Tool         `json:"tool"`
	Input         FileFacts    `json:"input"`
	Profile       string       `json:"profile"`
	Verdict       rule.Verdict `json:"verdict"`
	// UsableAsBaseline is true when every finding and every rule is listed. Only two
	// such reports can be compared completely. FindingsTruncated names the rules with
	// a shortened list.
	UsableAsBaseline bool                `json:"usable_as_baseline"`
	Summary          Totals              `json:"summary"`
	Guidance         map[string]Guidance `json:"guidance"`
	Ask              []Question          `json:"ask"`
	// NotChecked is absent when no rule gave a result.
	NotChecked []rule.Condition `json:"not_checked,omitzero"`
	Findings   []rule.Finding   `json:"findings"`
	// FindingsTruncated is the number of findings left out, by rule and outcome:
	// those past the limit and those that the results only count.
	FindingsTruncated map[string]map[rule.Outcome]int `json:"findings_truncated,omitempty"`
	Rules             []RuleResult                    `json:"rules,omitempty"`
	// Structure is absent when no rule gave a result, and in older reports.
	Structure *Structure `json:"structure,omitempty"`

	// For the text output: items by rule, and the findings in groups.
	counts map[string]rule.Counts
	groups []group
	// dropped is the number of findings that the results only count, so that no
	// limit can show them.
	dropped int
	// rules has every finding with all its evidence, for Show.
	rules []checked
	opts  Options
}

type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// FileFacts identify the checked file. A fact that is not known is absent.
type FileFacts struct {
	Path       string `json:"path"`
	SHA256     string `json:"sha256,omitempty"`
	Pages      int    `json:"pages,omitempty"`
	PDFVersion string `json:"pdf_version,omitempty"`
	// ClaimsPDFUAPart is the part of ISO 14289 that the file says it follows. It
	// is absent when the file makes no claim or the claim could not be read.
	ClaimsPDFUAPart *int `json:"claims_pdfua_part,omitempty"`
}

// Totals keeps advice apart from the rules that decide the verdict.
type Totals struct {
	Conformance Total `json:"conformance"`
	Quality     Total `json:"quality"`
}

type Total struct {
	Rules RuleCounts  `json:"rules"`
	Items rule.Counts `json:"items"`
}

// RuleCounts is the number of rules by outcome.
type RuleCounts struct {
	Pass          int `json:"pass"`
	Fail          int `json:"fail"`
	Warn          int `json:"warn"`
	NotApplicable int `json:"not_applicable"`
	Undecided     int `json:"undecided"`
	Error         int `json:"error"`
	// PartlyUndecided counts the fail and warn rules that also have something
	// they could not decide.
	PartlyUndecided int `json:"partly_undecided"`
}

// open is the number of rules with something left to decide.
func (c RuleCounts) open() int { return c.Undecided + c.Error + c.PartlyUndecided }

// Guidance is what all findings of one rule have in common.
type Guidance struct {
	Title       string        `json:"title"`
	Description string        `json:"description,omitempty"` // Only with a single finding or rule.
	Category    rule.Category `json:"category"`
	Clause      string        `json:"clause,omitempty"`
	Conditions  []string      `json:"conditions,omitempty"`
	Remediation string        `json:"remediation"`
}

// RuleResult is the outcome of one rule without its findings.
type RuleResult struct {
	RuleID  string       `json:"rule_id"`
	Outcome rule.Outcome `json:"outcome"`
	Counts  rule.Counts  `json:"counts"`
	// Open is the number of undecided and error findings.
	Open int `json:"open,omitempty"`
}

// checked is a rule together with its result.
type checked struct {
	def    rule.Definition
	result rule.Result
}

// Build makes the report for a file whose rules have run. Each rule of the
// catalogue needs exactly one valid result; anything else is a mistake in the
// caller and an error, because a report would hide it.
func Build(input FileFacts, catalogue *rule.Catalogue, results []rule.Result, opts Options) (File, error) {
	if opts.Limit < 0 {
		return File{}, errors.New("report: negative limit")
	}
	rules, err := match(catalogue, results)
	if err != nil {
		return File{}, err
	}
	f := newFile(input, opts)
	f.rules = rules
	f.Verdict = rule.Conclude(catalogue.Definitions(), results)
	f.NotChecked = catalogue.NotChecked()
	f.Ask = questions(rules)
	for _, c := range rules {
		f.count(c)
	}
	f.show(rules, opts.Limit)
	if opts.Rules {
		for _, c := range rules {
			f.Rules = append(f.Rules, ruleResult(c.result))
		}
	}
	f.UsableAsBaseline = opts.Rules && len(f.FindingsTruncated) == 0
	return f, nil
}

// Cause is why no rule gave a result. It is the code of the only finding.
type Cause string

const (
	CauseNotReadable Cause = "not-readable" // Missing file or no permission.
	CauseNotPDF      Cause = "not-a-pdf"
	CauseDamaged     Cause = "damaged"
	CausePassword    Cause = "password-needed"
	CauseTooLarge    Cause = "too-large"

	CauseDeadline Cause = "deadline-exceeded"
	CauseStopped  Cause = "worker-stopped"
	CauseInternal Cause = "internal-error"
)

// The stand-ins take the place of a rule when no rule gave a result. They are
// not in the catalogue.
var (
	fileReadable = rule.Definition{
		ID: "file-readable", Title: "File can be read", Category: rule.Conformance,
		Description: "Takes the place of every rule when the file cannot be read. Nothing was checked then.",
		Remediation: "Make sure that the path is right, that you may read the file, and that it is a complete PDF that opens without a password. Split a file that is too large. Then check it again.",
	}
	checkFinished = rule.Definition{
		ID: "check-finished", Title: "Check finishes", Category: rule.Conformance,
		Description: "Takes the place of every rule when the check did not finish. Nothing is known about the file then.",
		Remediation: "Check the file again, with more time (-timeout) if the time limit was reached. If the process that checks the file was stopped, memory may have run out: give it more, or check fewer files at the same time (-jobs). If that does not help, report it as a problem of uacheck; the file itself may be fine.",
	}
	standIns = map[Cause]rule.Definition{
		CauseNotReadable: fileReadable, CauseNotPDF: fileReadable, CauseDamaged: fileReadable, CausePassword: fileReadable, CauseTooLarge: fileReadable,
		CauseDeadline: checkFinished, CauseStopped: checkFinished, CauseInternal: checkFinished,
	}
)

// NoResult makes the report for a file that no rule could check. Message says
// what went wrong. It can come from the system or a parser, so any text will do.
func NoResult(input FileFacts, cause Cause, message string, opts Options) (File, error) {
	def, ok := standIns[cause]
	if !ok {
		return File{}, fmt.Errorf("report: unknown cause %q", cause)
	}
	message = strings.ToValidUTF8(message, "\ufffd")
	if strings.TrimSpace(message) == "" {
		message = "No reason is known."
	}
	result := rule.Result{RuleID: def.ID, Outcome: rule.OutcomeError, Findings: []rule.Finding{{
		RuleID: def.ID, Outcome: rule.OutcomeError, Code: string(cause), Message: message, Target: rule.DocumentTarget(),
	}}}
	if err := result.Complete(context.Background()); err != nil {
		return File{}, fmt.Errorf("report: %w", err)
	}
	f := newFile(input, opts)
	f.Verdict = VerdictError
	f.rules = []checked{{def, result}}
	f.count(f.rules[0])
	f.show(f.rules, 0)
	return f, nil
}

func newFile(input FileFacts, opts Options) File {
	return File{
		SchemaVersion: SchemaVersion,
		Tool:          Tool{Name: "uacheck", Version: opts.ToolVersion},
		Input:         input,
		Profile:       "ua1",
		Ask:           []Question{},
		counts:        map[string]rule.Counts{},
		opts:          opts,
	}
}

// match puts the results in catalogue order, so that the order in which rules
// finished does not matter.
func match(catalogue *rule.Catalogue, results []rule.Result) ([]checked, error) {
	byID := make(map[string]rule.Result, len(results))
	for _, r := range results {
		if _, ok := catalogue.Lookup(r.RuleID); !ok {
			return nil, fmt.Errorf("report: result for unknown rule %q", r.RuleID)
		}
		if _, twice := byID[r.RuleID]; twice {
			return nil, fmt.Errorf("report: two results for rule %s", r.RuleID)
		}
		if err := r.Validate(); err != nil {
			return nil, fmt.Errorf("report: %w", err)
		}
		byID[r.RuleID] = r
	}
	var rules []checked
	owner := map[string]string{} // Rule by finding ID.
	for _, def := range catalogue.Definitions() {
		r, ok := byID[def.ID]
		if !ok {
			return nil, fmt.Errorf("report: no result for rule %s", def.ID)
		}
		r.Findings = slices.Concat(r.Findings, r.UnlistedItems())
		for _, f := range r.Findings {
			if other, twice := owner[f.ID]; twice {
				return nil, fmt.Errorf("report: rules %s and %s have findings with the same id %s", other, def.ID, f.ID)
			}
			owner[f.ID] = def.ID
		}
		rules = append(rules, checked{def, r})
	}
	return rules, nil
}

func satAdd(a, b int) int {
	if b > 0 && a > math.MaxInt-b {
		return math.MaxInt
	}
	if b < 0 && a < math.MinInt-b {
		return math.MinInt
	}
	return a + b
}

func (f *File) count(c checked) {
	f.counts[c.def.ID] = c.result.Counts
	total := &f.Summary.Conformance
	if c.def.Category != rule.Conformance {
		total = &f.Summary.Quality
	}
	total.Items.Passed = satAdd(total.Items.Passed, c.result.Counts.Passed)
	total.Items.Warned = satAdd(total.Items.Warned, c.result.Counts.Warned)
	total.Items.Failed = satAdd(total.Items.Failed, c.result.Counts.Failed)
	switch c.result.Outcome {
	case rule.OutcomePass:
		total.Rules.Pass++
	case rule.OutcomeNotApplicable:
		total.Rules.NotApplicable++
	case rule.OutcomeUndecided:
		total.Rules.Undecided++
	case rule.OutcomeError:
		total.Rules.Error++
	case rule.OutcomeFail:
		total.Rules.Fail++
	case rule.OutcomeWarn:
		total.Rules.Warn++
	}
	if (c.result.Outcome == rule.OutcomeFail || c.result.Outcome == rule.OutcomeWarn) && OpenFindings(c.result) > 0 {
		total.Rules.PartlyUndecided++
	}
}

// OpenFindings is the number of undecided and error findings, also of those that were dropped.
func OpenFindings(r rule.Result) int {
	n := satAdd(r.Dropped[rule.OutcomeUndecided], r.Dropped[rule.OutcomeError])
	for _, f := range r.Findings {
		if f.Outcome == rule.OutcomeUndecided || f.Outcome == rule.OutcomeError {
			n = satAdd(n, 1)
		}
	}
	return n
}

func ruleResult(r rule.Result) RuleResult {
	return RuleResult{RuleID: r.RuleID, Outcome: r.Outcome, Counts: r.Counts, Open: OpenFindings(r)}
}

func guidance(def rule.Definition) Guidance {
	g := Guidance{Title: def.Title, Category: def.Category, Conditions: def.Conditions, Remediation: def.Remediation}
	if def.Clause != "" {
		g.Clause = def.Standard + " " + def.Clause
		if def.AlsoClause != "" {
			g.Clause += " and " + def.AlsoClause
		}
	}
	return g
}

// section is a part of the list of findings, in the order in which they appear.
type section int

const (
	sectionFailed section = iota
	sectionOpen
	sectionAdvice
	sectionQuestions
)

// group is what one rule has to say in one section, in the order of the first
// finding. It exists even if the limit leaves out all its findings, because the
// section must still name the rule.
type group struct {
	section section
	ruleID  string
	shown   []rule.Finding
	hidden  int
}

func sectionOf(category rule.Category, outcome rule.Outcome) section {
	switch {
	case outcome == rule.OutcomeReview:
		return sectionQuestions
	case outcome == rule.OutcomeUndecided || outcome == rule.OutcomeError:
		return sectionOpen
	case outcome == rule.OutcomeFail && category == rule.Conformance:
		return sectionFailed
	default:
		return sectionAdvice
	}
}

// row is one finding on its way into the list.
type row struct {
	def     rule.Definition
	section section
	finding rule.Finding
}

// sortedRows orders the findings by section and page. Inside a page they keep
// catalogue order and then the order of the rule, which walks the document from
// start to end. Findings without a page come last.
func sortedRows(rules []checked, noText bool) []row {
	var rows []row
	for _, c := range rules {
		for _, finding := range c.result.Findings {
			// The rest is evidence for the view of a single finding.
			finding.Facts, finding.Target = nil, nil
			l := &finding.Location
			l.Object, l.MCIDs, l.MCIDsTruncated, l.BBox = "", nil, false, nil
			if noText {
				l.Text, l.Under = "", ""
			}
			rows = append(rows, row{c.def, sectionOf(c.def.Category, finding.Outcome), finding})
		}
	}
	page := func(r row) int {
		if r.finding.Location.Page == 0 {
			return math.MaxInt
		}
		return r.finding.Location.Page
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		return cmp.Or(cmp.Compare(a.section, b.section), cmp.Compare(page(a), page(b)))
	})
	return rows
}

// show fills the list with at most limit findings per rule. A conformance rule
// shows its first undecided or error finding even past the limit, because its
// failures may otherwise fill the list. A quality rule keeps room for a failure,
// which comes in a later section.
func (f *File) show(rules []checked, limit int) {
	f.Findings, f.Guidance, f.FindingsTruncated = []rule.Finding{}, map[string]Guidance{}, map[string]map[rule.Outcome]int{}
	type key struct {
		section section
		ruleID  string
	}
	index := map[key]int{}
	groupAt := func(s section, id string) int {
		at, ok := index[key{s, id}]
		if !ok {
			at = len(f.groups)
			index[key{s, id}] = at
			f.groups = append(f.groups, group{section: s, ruleID: id})
		}
		return at
	}
	hide := func(at int, outcome rule.Outcome, n int) {
		id := f.groups[at].ruleID
		if f.FindingsTruncated[id] == nil {
			f.FindingsTruncated[id] = map[rule.Outcome]int{}
		}
		f.FindingsTruncated[id][outcome] = satAdd(f.FindingsTruncated[id][outcome], n)
		f.groups[at].hidden = satAdd(f.groups[at].hidden, n)
	}
	rows := sortedRows(rules, f.opts.NoText)
	shown, openShown, reserved := map[string]int{}, map[string]bool{}, map[string]int{}
	for _, r := range rows {
		if r.section == sectionAdvice && r.finding.Outcome == rule.OutcomeFail {
			reserved[r.def.ID] = 1
		}
	}
	for _, r := range rows {
		id := r.def.ID
		at := groupAt(r.section, id)
		open := r.section == sectionOpen && r.def.Category == rule.Conformance
		taken := shown[id]
		if r.section == sectionOpen {
			taken += reserved[id]
		}
		if limit > 0 && taken >= limit && (!open || openShown[id]) {
			hide(at, r.finding.Outcome, 1)
			continue
		}
		shown[id]++
		openShown[id] = openShown[id] || open
		f.Findings = append(f.Findings, r.finding)
		f.groups[at].shown = append(f.groups[at].shown, r.finding)
		f.Guidance[id] = guidance(r.def)
	}
	for _, c := range rules {
		for outcome, n := range c.result.Dropped {
			hide(groupAt(sectionOf(c.def.Category, outcome), c.def.ID), outcome, n)
			f.dropped = satAdd(f.dropped, n)
		}
	}
}

// WriteJSON writes a report or a single finding as one line of JSON.
func WriteJSON(w io.Writer, v any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(v)
}
