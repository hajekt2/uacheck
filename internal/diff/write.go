package diff

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"strings"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// Head is what the output says about the whole comparison.
type Head struct {
	SchemaVersion string      `json:"schema_version"`
	Tool          report.Tool `json:"tool"`
	Baseline      Set         `json:"baseline"`
	Candidate     Set         `json:"candidate"`
	// FailOn is conformance or quality.
	FailOn string `json:"fail_on"`
}

// Set is one of the two arguments.
type Set struct {
	Path string `json:"path"`
	Kind Kind   `json:"kind"`
	// Root is the directory that the paths of the files are below, when it is not Path.
	Root string `json:"root,omitempty"`
}

// Kind is what an argument is.
type Kind string

const (
	KindPDF       Kind = "pdf"
	KindDirectory Kind = "directory"
	KindReport    Kind = "report"
	KindReports   Kind = "reports"
)

// Summary adds up all files.
type Summary struct {
	Files FileCounts `json:"files"`
	// Regressions and Uncertainties are the numbers of files that have any. A file can
	// have both, and an added or removed one too.
	Regressions   int         `json:"files_with_regressions"`
	Uncertainties int         `json:"files_with_uncertainties"`
	HeadingsLost  int         `json:"headings_lost"`
	Conformance   GroupCounts `json:"conformance"`
	Quality       GroupCounts `json:"quality"`
	Review        GroupCounts `json:"review"`
	Undecided     GroupCounts `json:"undecided"`
}

// FileCounts is the number of files by status.
type FileCounts struct {
	Total       int `json:"total"`
	Regressed   int `json:"regressed"`
	Uncertain   int `json:"uncertain"`
	Fixed       int `json:"fixed"`
	Changed     int `json:"changed"`
	Unchanged   int `json:"unchanged"`
	Added       int `json:"added"`
	Removed     int `json:"removed"`
	NotCompared int `json:"not_compared"`
}

// GroupCounts is the number of findings.
type GroupCounts struct {
	New       int `json:"new"`
	Resolved  int `json:"resolved"`
	Uncertain int `json:"uncertain"`
	Unchanged int `json:"unchanged"`
}

func (g Group) counts() GroupCounts {
	n := GroupCounts{len(g.New), len(g.Resolved), len(g.Uncertain), len(g.Unchanged)}
	for _, more := range g.MoreNew {
		n.New += more.Count
	}
	return n
}

func (n *GroupCounts) add(more GroupCounts) {
	n.New += more.New
	n.Resolved += more.Resolved
	n.Uncertain += more.Uncertain
	n.Unchanged += more.Unchanged
}

func (s *Summary) add(f File) {
	s.Files.Total++
	*map[Status]*int{
		Regressed: &s.Files.Regressed, Uncertain: &s.Files.Uncertain, Fixed: &s.Files.Fixed, Changed: &s.Files.Changed,
		Unchanged: &s.Files.Unchanged, Added: &s.Files.Added, Removed: &s.Files.Removed, NotCompared: &s.Files.NotCompared,
	}[f.Status]++
	if len(f.Regressions) > 0 {
		s.Regressions++
	}
	if len(f.Uncertainties) > 0 {
		s.Uncertainties++
	}
	if f.Structure != nil {
		s.HeadingsLost += f.Structure.HeadingsLost
	}
	if f.Findings != nil {
		s.Conformance.add(f.Findings.Conformance.counts())
		s.Quality.add(f.Findings.Quality.counts())
		s.Review.add(f.Findings.Review.counts())
		s.Undecided.add(f.Findings.Undecided.counts())
	}
}

// Output writes a comparison file by file, so that it does not have to be kept. As JSON it
// is one line with one object: the fields of Head, files, summary and complete.
type Output struct {
	w       io.Writer
	json    bool
	head    Head
	summary Summary
}

// NewOutput starts an output. Nothing is written before the first file.
func NewOutput(w io.Writer, asJSON bool, head Head) *Output {
	head.SchemaVersion = SchemaVersion
	return &Output{w: w, json: asJSON, head: head}
}

// Add writes one file.
func (o *Output) Add(f File) error {
	first := o.summary.Files.Total == 0
	o.summary.add(f)
	if !o.json {
		return o.writeText(f, first)
	}
	var b bytes.Buffer
	if first {
		o.start(&b)
	} else {
		b.WriteByte(',')
	}
	if err := report.WriteJSON(&b, f); err != nil {
		return err
	}
	b.Truncate(b.Len() - 1) // The line break.
	_, err := o.w.Write(b.Bytes())
	return err
}

func (o *Output) start(b *bytes.Buffer) {
	_ = report.WriteJSON(b, o.head) // It has only text.
	b.Truncate(b.Len() - len("}\n"))
	b.WriteString(`,"files":[`)
}

// Close writes the end. Complete is false when files can be missing.
func (o *Output) Close(complete bool) error {
	var b bytes.Buffer
	if o.json {
		if o.summary.Files.Total == 0 {
			o.start(&b)
		}
		b.WriteString(`],"summary":`)
		_ = report.WriteJSON(&b, o.summary)
		b.Truncate(b.Len() - 1)
		fmt.Fprintf(&b, ",\"complete\":%t}\n", complete)
	} else if o.many() {
		o.writeTotals(&b, complete)
	}
	_, err := o.w.Write(b.Bytes())
	return err
}

// many reports whether the arguments are sets of files.
func (o *Output) many() bool {
	return o.head.Baseline.Kind == KindDirectory || o.head.Baseline.Kind == KindReports
}

// maxLines is the most lines of one section of the text. JSON has all.
const maxLines = 20

var statusText = map[Status]string{
	Regressed: "REGRESSED", Uncertain: "UNCERTAIN", Fixed: "FIXED", Changed: "CHANGED, no regression", Unchanged: "UNCHANGED",
	Added: "ADDED, not in the baseline", Removed: "REMOVED, not in the candidate", NotCompared: "NOT COMPARED",
}

func (o *Output) writeText(f File, first bool) error {
	var b strings.Builder
	t := text{&b}
	// In a set, a file with nothing to act on takes one line.
	brief := o.many() && len(f.Regressions)+len(f.Uncertainties) == 0 || f.Findings == nil
	if !brief && !first {
		t.line("")
	}
	t.line("%s: %s", f.Path, f.headline())
	if !brief {
		o.writeDetails(t, f)
	}
	_, err := io.WriteString(o.w, b.String())
	return err
}

// uncertaintyText has the codes that no number in the headline explains.
var uncertaintyText = map[string]string{
	RuleUndecided:        "a rule could not decide something new",
	RuleNotRun:           "a rule did not run",
	ConditionNotChecked:  "a condition is no longer checked",
	StructureNotAssessed: "less is known about the structure than before",
	HeadingsNotCompared:  "a report does not list the headings, so a lost one may not show",
	FindingsLeftOut:      "a report leaves out findings, so a new one may not show",
}

func (f File) headline() string {
	line := statusText[f.Status]
	if f.Problem != "" {
		return line + " - " + f.Problem
	}
	var parts []string
	part := func(n int, noun string) {
		if n > 0 {
			parts = append(parts, plural(n, noun))
		}
	}
	if s := f.Structure; s != nil {
		part(s.HeadingsLost, "lost heading")
		part(s.HeadingsUncertain, "heading that could not be followed")
	}
	if f.Findings != nil {
		c, q := f.Findings.Conformance.counts(), f.Findings.Quality.counts()
		failures := 0
		for _, i := range f.Findings.Conformance.New {
			if i.Outcome == rule.OutcomeFail {
				failures++
			}
		}
		for _, i := range f.Findings.Conformance.MoreNew {
			if i.Outcome == rule.OutcomeFail {
				failures += i.Count
			}
		}
		part(failures, "new conformance failure")
		part(q.New+c.New-failures, "new piece of advice")
		part(f.Findings.Undecided.counts().New, "new undecided finding")
		part(c.Uncertain+q.Uncertain, "finding that could not be followed")
		part(c.Resolved+q.Resolved, "resolved finding")
	}
	for _, code := range f.Uncertainties {
		if reason := uncertaintyText[code]; reason != "" {
			parts = append(parts, reason)
		}
	}
	if len(parts) == 0 {
		return line
	}
	return line + " - " + strings.Join(parts, ", ")
}

func (o *Output) writeDetails(t text, f File) {
	if f.Baseline != nil && f.Candidate != nil {
		t.line("Baseline %s, verdict %s. Candidate %s, verdict %s.", f.Baseline.Path, f.Baseline.Verdict, f.Candidate.Path, f.Candidate.Verdict)
	}
	for _, w := range f.Warnings {
		t.line("Note: %s", w.Message)
	}
	if f.Structure != nil {
		t.structure(f.Structure)
	}
	groups := []struct {
		name, total string
		group       Group
	}{{"conformance", "conformance", f.Findings.Conformance}, {"undecided", "undecided", f.Findings.Undecided},
		{"quality", "quality", f.Findings.Quality}, {"question", "questions for a person", f.Findings.Review}}
	section := func(title string, items func(Group) []Item, more bool) {
		var lines []string
		for _, g := range groups {
			for _, i := range items(g.group) {
				lines = append(lines, i.line(g.name))
			}
			if more {
				for _, n := range g.group.MoreNew {
					lines = append(lines, fmt.Sprintf("%s %s: %d more than before that no finding shows, rule %s", g.name, n.Outcome, n.Count, n.RuleID))
				}
			}
		}
		t.list(title, lines)
	}
	section("NEW", func(g Group) []Item { return g.New }, true)
	section("GONE, BUT NOT KNOWN TO BE RESOLVED", func(g Group) []Item { return itemsFrom(g.Uncertain, fromBaseline) }, false)
	section("NOT KNOWN TO BE NEW", func(g Group) []Item { return itemsFrom(g.Uncertain, fromCandidate) }, false)
	section("RESOLVED", func(g Group) []Item { return g.Resolved }, false)
	t.coverage(f)
	var same []string
	for _, g := range groups {
		same = append(same, fmt.Sprintf("%d %s", len(g.group.Unchanged), g.total))
	}
	t.line("")
	t.line("Unchanged findings: %s.", strings.Join(same, ", "))
}

func itemsFrom(list []Item, side string) (out []Item) {
	for _, i := range list {
		if i.From == side {
			out = append(out, i)
		}
	}
	return out
}

var reasonText = map[string]string{
	whyUndecided:       "the rule is undecided now",
	whyError:           "the rule stopped with an error",
	whyPartlyUndecided: "the rule could not decide everything",
	whyRulesNotListed:  "the candidate does not list the outcome of every rule",
	whyRuleMissing:     "the candidate has no result of the rule",
	whyTruncated:       "a report leaves out findings of the rule",
	whyIDMayMove:       "its ID may belong to another finding of the rule now",
	whyBaselineCut:     "the baseline leaves out findings of the rule",
}

var noteText = map[string]string{
	noteIDMayMove:         "the same ID may name another element after an edit",
	noteSameCauseNew:      "the rule has a new finding with the same cause, so an edit may only have changed the ID",
	noteSameCauseGone:     "another finding with the same cause is gone, so an edit may only have changed the ID",
	noteNotApplicable:     "the rule finds nothing to check any more",
	noteRuleNotInBaseline: "the baseline has no result of the rule, so it may not be new",
	noteBaselineOpen:      "the rule was not fully decided in the baseline, so it may not be new",
	noteBaselineCut:       "the baseline leaves out findings of the rule",
}

func (i Item) line(group string) string {
	kind := group
	if !isOpen(i.Outcome) && i.Outcome != rule.OutcomeReview {
		kind += " " + string(i.Outcome)
	}
	if i.Was != "" {
		kind += ", was " + string(i.Was)
	}
	line := fmt.Sprintf("%s: %s: %s [%s] [%s]", kind, report.Describe(i.Location), i.Message, i.RuleID, i.ID)
	var why []string
	if i.Reason != "" {
		why = append(why, cmp.Or(reasonText[i.Reason], i.Reason))
	}
	for _, n := range i.Notes {
		if n == noteIDMayMove && i.Reason == whyIDMayMove {
			continue
		}
		why = append(why, cmp.Or(noteText[n], n))
	}
	if len(why) > 0 {
		line += " (" + strings.Join(why, "; ") + ")"
	}
	return line
}

// text writes lines that are safe for a terminal, whatever a report has in them.
type text struct{ b *strings.Builder }

func (t text) line(format string, args ...any) {
	t.b.WriteString(report.Printable(fmt.Sprintf(format, args...)))
	t.b.WriteByte('\n')
}

func (t text) list(title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	t.line("")
	t.line("%s", title)
	for _, line := range lines[:min(len(lines), maxLines)] {
		t.line("  - %s", line)
	}
	if more := len(lines) - maxLines; more > 0 {
		t.line("  - and %d more, see -format json", more)
	}
}

func headingText(h report.Heading) string {
	line := h.Level
	if h.Page > 0 {
		line += fmt.Sprintf(", page %d", h.Page)
	}
	if h.Text != "" {
		line += `, text "` + h.Text + `"`
	}
	return line
}

func (t text) structure(s *StructureChange) {
	headings := func(title string, list []report.Heading, n int) {
		var lines []string
		for _, h := range list {
			lines = append(lines, headingText(h))
		}
		if hidden := n - len(list); hidden > 0 {
			noun, why := "heading", "A report does not say which."
			if len(list) > 0 {
				noun = "other heading"
			}
			if s.Compared == ComparedHeadings {
				why = "Which of the old ones is not known, because the text of a heading is not known."
			}
			lines = append(lines, plural(hidden, noun)+". "+why)
		}
		t.list(title, lines)
	}
	headings("LOST HEADINGS", s.LostHeadings, s.HeadingsLost)
	if s.HeadingsLost > 0 {
		t.line("  Readers who go from heading to heading no longer find them, even if the page looks the same.")
		t.line("  Fix: Tag them as headings again in the source. If the change is intended, make a new baseline.")
	}
	uncertain := s.UncertainHeadings
	var replaced, unknown, changed []string
	for _, h := range s.ChangedHeadings {
		line := headingText(h.Before) + " -> " + headingText(h.After)
		switch h.Change {
		case HeadingReplaced:
			replaced = append(replaced, line)
		case HeadingUnknown:
			unknown = append(unknown, line)
		default:
			changed = append(changed, line)
		}
	}
	headings("GONE, BUT NOT ALL OF THE CANDIDATE COULD BE READ", uncertain, s.HeadingsUncertain-len(replaced)-len(unknown))
	t.list("HEADINGS THAT ARE LOST AND REPLACED, OR HAVE NEW WORDS", replaced)
	t.list("HEADINGS THAT MAY BE OTHER ONES, BECAUSE THEIR TEXT IS NOT KNOWN", unknown)
	headings("NEW HEADINGS", s.AddedHeadings, 0)
	for _, h := range s.MovedHeadings {
		changed = append(changed, "moved: "+headingText(h.Before)+" -> "+headingText(h.After))
	}
	t.list("OTHER CHANGES OF HEADINGS", changed)
	var counts []string
	if s.Tree != nil {
		counts = append(counts, fmt.Sprintf("structure tree: %s, was %s", s.Tree.After, s.Tree.Before))
	}
	for _, c := range s.Counts {
		line := fmt.Sprintf("%s: %d, was %d", c.Name, c.After, c.Before)
		if c.Uncertain {
			line += " (there may be more that could not be read)"
		}
		counts = append(counts, line)
	}
	t.list("STRUCTURE", counts)
}

func (s *RuleState) String() string {
	if s == nil {
		return "no result"
	}
	out := string(s.Outcome)
	if s.Counts != (rule.Counts{}) {
		out += fmt.Sprintf(" (%d passed, %d warned, %d failed)", s.Counts.Passed, s.Counts.Warned, s.Counts.Failed)
	}
	if s.Open > 0 {
		out += fmt.Sprintf(" with %d undecided", s.Open)
	}
	return out
}

func (t text) coverage(f File) {
	var lines []string
	for _, r := range f.Rules {
		lines = append(lines, fmt.Sprintf("%s: %s, was %s", r.RuleID, r.After, r.Before))
	}
	if n := f.NotChecked; n != nil {
		if len(n.Added) > 0 {
			lines = append(lines, "conditions not checked any more: "+strings.Join(n.Added, ", "))
		}
		if len(n.Removed) > 0 {
			lines = append(lines, "conditions checked now: "+strings.Join(n.Removed, ", "))
		}
	}
	t.list("RULES WITH ANOTHER RESULT", lines)
}

func (o *Output) writeTotals(w io.Writer, complete bool) {
	var b strings.Builder
	t, n := text{&b}, o.summary.Files
	if n.Total > 0 {
		t.line("")
	}
	missing := ""
	if !complete {
		missing = " The run is not complete, so files are missing."
	}
	t.line("%s: %d regressed, %d uncertain, %d fixed, %d changed without a regression, %d unchanged, %d added, %d removed, %d not compared.%s",
		plural(n.Total, "file"), n.Regressed, n.Uncertain, n.Fixed, n.Changed, n.Unchanged, n.Added, n.Removed, n.NotCompared, missing)
	_, _ = io.WriteString(w, b.String()) // The caller gives a buffer.
}

// plural puts the s after the first noun: "2 findings that could not be followed".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	for _, before := range []string{" that ", " of "} {
		if head, tail, ok := strings.Cut(noun, before); ok {
			return fmt.Sprintf("%d %ss%s%s", n, head, before, tail)
		}
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
