package diff

import (
	"fmt"
	"maps"
	"slices"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// Options choose what counts and what is shown. They do not change what is compared.
type Options struct {
	Catalogue *rule.Catalogue
	// Quality makes new advice a regression, and what a quality rule could not decide an
	// uncertainty.
	Quality bool
	// NoText leaves out the text of the documents. It is still compared.
	NoText bool
}

// view is a report with its findings and rules by ID.
type view struct {
	*report.File
	findings map[key]rule.Finding
	rules    map[string]report.RuleResult // nil when the report does not list them
	open     map[string]int               // findings that are undecided or an error, by rule
	total    map[ruleOutcome]int          // findings, also those that are not listed
}

type key struct{ rule, id string }

func viewOf(f *report.File) view {
	v := view{File: f, findings: map[key]rule.Finding{}, open: map[string]int{}, total: map[ruleOutcome]int{}}
	for _, finding := range f.Findings {
		v.total[ruleOutcome{finding.RuleID, finding.Outcome}]++
		v.findings[key{finding.RuleID, finding.ID}] = finding
		if isOpen(finding.Outcome) {
			v.open[finding.RuleID]++
		}
	}
	for id, hidden := range f.FindingsTruncated {
		v.open[id] += hidden[rule.OutcomeUndecided] + hidden[rule.OutcomeError]
		for outcome, n := range hidden {
			v.total[ruleOutcome{id, outcome}] += n
		}
	}
	if len(f.Rules) > 0 {
		v.rules = map[string]report.RuleResult{}
	}
	for _, r := range f.Rules {
		v.rules[r.RuleID] = r
		v.open[r.RuleID] = max(v.open[r.RuleID], r.Open)
		if isOpen(r.Outcome) {
			v.open[r.RuleID] = max(v.open[r.RuleID], 1)
		}
	}
	return v
}

func isOpen(o rule.Outcome) bool { return o == rule.OutcomeUndecided || o == rule.OutcomeError }

func (v view) state(id string) *RuleState {
	r, ok := v.rules[id]
	if !ok {
		return nil
	}
	return &RuleState{Outcome: r.Outcome, Counts: r.Counts, Open: r.Open}
}

// comparison is the work on one pair of reports.
type comparison struct {
	Options
	base, cand view
	out        *File
	// The findings that only one of the reports has, by rule, cause and outcome.
	onlyBase, onlyCand map[cause]int
	// newListed and goneListed count those by rule and outcome.
	newListed, goneListed map[ruleOutcome]int
	// headingsUnknown is set when a lost heading may not show, because a report does not
	// list the headings.
	headingsUnknown bool
}

// sameDocument reports whether both reports are what one build says about one file. What
// they do not tell is then the same in both.
func (c *comparison) sameDocument() bool {
	return c.base.Input.SHA256 != "" && c.base.Input.SHA256 == c.cand.Input.SHA256 && c.base.Tool.Version == c.cand.Tool.Version
}

type cause struct {
	rule, code string
	outcome    rule.Outcome
}

type ruleOutcome struct {
	rule    string
	outcome rule.Outcome
}

func causeOf(f rule.Finding) cause { return cause{f.RuleID, f.Code, f.Outcome} }

// Compare says what changed from the baseline to the candidate. One of them can be nil: a
// file that is in one of two sets only. The reports are not changed.
func Compare(path string, baseline, candidate *report.File, opts Options) File {
	out := File{Path: path, Regressions: []string{}, Uncertainties: []string{}}
	if baseline != nil {
		out.Baseline = sideOf(baseline)
	}
	if candidate != nil {
		out.Candidate = sideOf(candidate)
	}
	// A side without a result comes first: it stays one when the other set lacks the file.
	if out.Problem = problemWith(baseline, candidate); out.Problem != "" {
		out.Status = NotCompared
		return out
	}
	if candidate == nil {
		out.Status = Removed
		out.Uncertainties = append(out.Uncertainties, FileRemoved)
		return out
	}
	c := comparison{Options: opts, cand: viewOf(candidate), out: &out,
		onlyBase: map[cause]int{}, onlyCand: map[cause]int{}, newListed: map[ruleOutcome]int{}, goneListed: map[ruleOutcome]int{}}
	added := baseline == nil
	if added {
		// With nothing to compare it with, all that it has is new.
		baseline = &report.File{}
	}
	c.base = viewOf(baseline)
	c.compareFindings()
	if !added {
		c.compareRules()
		c.compareConditions()
		c.warn()
		c.compareStructure()
	}
	c.conclude()
	if out.Status = c.status(); added {
		out.Status = Added
	}
	if opts.NoText {
		out.dropText()
	}
	return out
}

// Skipped is a file that could not be looked for in one of the sets.
func Skipped(path, problem string) File {
	return File{Path: path, Status: NotCompared, Problem: problem, Regressions: []string{}, Uncertainties: []string{}}
}

func sideOf(f *report.File) *Side {
	return &Side{Path: f.Input.Path, SHA256: f.Input.SHA256, ToolVersion: f.Tool.Version, Verdict: f.Verdict, UsableAsBaseline: f.UsableAsBaseline}
}

func problemWith(baseline, candidate *report.File) string {
	for _, side := range []struct {
		name string
		file *report.File
	}{{fromBaseline, baseline}, {fromCandidate, candidate}} {
		if side.file == nil || side.file.Verdict != report.VerdictError {
			continue
		}
		problem := "The " + side.name + " has no result."
		for _, f := range side.file.Findings {
			problem += " " + f.Message
		}
		return problem
	}
	if baseline != nil && candidate != nil && baseline.Profile != candidate.Profile {
		return fmt.Sprintf("The reports are about different requirements: %s and %s.", baseline.Profile, candidate.Profile)
	}
	return ""
}

func (c *comparison) category(id string) rule.Category {
	for _, v := range []view{c.cand, c.base} {
		if g, ok := v.Guidance[id]; ok {
			return g.Category
		}
	}
	if c.Catalogue != nil {
		if def, ok := c.Catalogue.Lookup(id); ok {
			return def.Category
		}
	}
	// A rule of another version. Its undecided or missing result must not go unnoticed.
	return rule.Conformance
}

func (c *comparison) group(f rule.Finding) *Group {
	all := c.out.Findings
	switch {
	case isOpen(f.Outcome):
		return &all.Undecided
	case f.Outcome == rule.OutcomeReview:
		return &all.Review
	case c.category(f.RuleID) == rule.Conformance:
		return &all.Conformance
	}
	return &all.Quality
}

// seriousness orders outcomes that say something about the document.
func seriousness(o rule.Outcome) int {
	return slices.Index([]rule.Outcome{rule.OutcomeReview, rule.OutcomeWarn, rule.OutcomeFail}, o)
}

// same reports whether two findings with the same ID are about the same thing. They are
// not when one of the reports could only not decide it.
func same(before, now rule.Finding) bool {
	return before.Outcome == now.Outcome || !isOpen(before.Outcome) && !isOpen(now.Outcome)
}

func (c *comparison) compareFindings() {
	c.out.Findings = &Findings{}
	for id, f := range c.cand.findings {
		if before, ok := c.base.findings[id]; !ok || !same(before, f) {
			c.onlyCand[causeOf(f)]++
		}
	}
	for id, f := range c.base.findings {
		if now, ok := c.cand.findings[id]; !ok || !same(f, now) {
			c.onlyBase[causeOf(f)]++
		}
	}
	for _, f := range c.cand.Findings {
		c.present(f)
	}
	for _, f := range c.base.Findings {
		// What was undecided and is decided now is in the list with its new outcome.
		if now, ok := c.cand.findings[key{f.RuleID, f.ID}]; !ok || !same(f, now) && !isOpen(f.Outcome) {
			c.gone(f, ok)
		}
	}
	c.countIncreases()
	for _, g := range c.out.Findings.all() {
		for _, list := range []*[]Item{&g.New, &g.Resolved, &g.Uncertain, &g.Unchanged} {
			if *list == nil {
				*list = []Item{}
			}
		}
	}
}

// present sorts in a finding of the candidate.
func (c *comparison) present(f rule.Finding) {
	item, g, at := Item{Finding: f}, c.group(f), ruleOutcome{f.RuleID, f.Outcome}
	before, had := c.base.findings[key{f.RuleID, f.ID}]
	if !had {
		if c.base.FindingsTruncated[f.RuleID][f.Outcome] > 0 {
			item.From, item.Reason = fromCandidate, whyBaselineCut
			g.Uncertain = append(g.Uncertain, item)
			return
		}
		c.noteNew(&item)
		c.newListed[at]++
		g.New = append(g.New, item)
		return
	}
	if f.IDMayMove || before.IDMayMove {
		item.note(noteIDMayMove)
	}
	if before.Outcome != f.Outcome {
		item.Was = before.Outcome
		c.newListed[at]++
		c.goneListed[ruleOutcome{f.RuleID, before.Outcome}]++
	}
	if same(before, f) && seriousness(f.Outcome) <= seriousness(before.Outcome) {
		g.Unchanged = append(g.Unchanged, item)
	} else {
		g.New = append(g.New, item)
	}
}

// gone sorts in a finding of the baseline that the candidate does not have, or only as
// something that it could not decide.
func (c *comparison) gone(f rule.Finding, undecided bool) {
	if !undecided {
		c.goneListed[ruleOutcome{f.RuleID, f.Outcome}]++
	}
	item, g, replaced := Item{Finding: f}, c.group(f), c.onlyCand[causeOf(f)] > 0
	if f.IDMayMove {
		item.note(noteIDMayMove)
	}
	item.Reason = c.whyNotAssessed(f.RuleID)
	if item.Reason == "" && f.IDMayMove && replaced {
		item.Reason = whyIDMayMove
	}
	if item.Reason != "" {
		item.From = fromBaseline
		g.Uncertain = append(g.Uncertain, item)
		return
	}
	if replaced {
		item.note(noteSameCauseNew)
	}
	if c.cand.rules[f.RuleID].Outcome == rule.OutcomeNotApplicable {
		item.note(noteNotApplicable)
	}
	g.Resolved = append(g.Resolved, item)
}

func (f *Findings) all() []*Group {
	return []*Group{&f.Conformance, &f.Quality, &f.Review, &f.Undecided}
}

func (i *Item) note(code string) { i.Notes = append(i.Notes, code) }

// noteNew says why the baseline may lack a finding other than that it is new. Such a
// finding still counts as new, so that a failure never goes unnoticed.
func (c *comparison) noteNew(item *Item) {
	f := item.Finding
	if f.IDMayMove {
		item.note(noteIDMayMove)
	}
	if c.onlyBase[causeOf(f)] > 0 {
		item.note(noteSameCauseGone)
	}
	switch _, listed := c.base.rules[f.RuleID]; {
	case c.base.rules != nil && !listed:
		item.note(noteRuleNotInBaseline)
	case c.base.open[f.RuleID] > 0 && !isOpen(f.Outcome):
		item.note(noteBaselineOpen)
	}
	if len(c.base.FindingsTruncated[f.RuleID]) > 0 {
		item.note(noteBaselineCut)
	}
}

// whyNotAssessed is why the candidate does not prove that a finding of the rule is
// resolved, or empty when it does.
func (c *comparison) whyNotAssessed(id string) string {
	r, listed := c.cand.rules[id]
	switch {
	case r.Outcome == rule.OutcomeUndecided:
		return whyUndecided
	case r.Outcome == rule.OutcomeError:
		return whyError
	case c.cand.open[id] > 0:
		return whyPartlyUndecided
	case c.cand.rules == nil:
		return whyRulesNotListed
	case !listed:
		return whyRuleMissing
	case len(c.cand.FindingsTruncated[id]) > 0 || len(c.base.FindingsTruncated[id]) > 0:
		return whyTruncated
	}
	return ""
}

// countIncreases finds new problems that no finding shows: past the limit of a report, or
// behind a finding without a place, which stands for all with the same cause.
func (c *comparison) countIncreases() {
	outcomes := []rule.Outcome{rule.OutcomeFail, rule.OutcomeWarn}
	noPlace := map[ruleOutcome]bool{}
	for id, f := range c.cand.findings {
		before, had := c.base.findings[id]
		if had && before.Outcome == f.Outcome && f.Location.On == rule.OnUnknown {
			noPlace[ruleOutcome{f.RuleID, f.Outcome}] = true
		}
	}
	ids := map[string]bool{}
	for at := range noPlace {
		ids[at.rule] = true
	}
	for _, v := range []view{c.base, c.cand} {
		for id := range v.FindingsTruncated {
			ids[id] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		before, now := c.base.state(id), c.cand.state(id)
		for _, outcome := range outcomes {
			at, more := ruleOutcome{id, outcome}, 0
			if c.base.FindingsTruncated[id][outcome] > 0 || c.cand.FindingsTruncated[id][outcome] > 0 {
				more = c.cand.total[at] - c.base.total[at] - c.newListed[at]
			}
			if noPlace[at] && before != nil && now != nil {
				items := now.Counts.Failed - before.Counts.Failed
				if outcome == rule.OutcomeWarn {
					items = now.Counts.Warned - before.Counts.Warned
				}
				more = max(more, items-c.newListed[at]+c.goneListed[at])
			}
			if more > 0 {
				g := c.group(rule.Finding{RuleID: id, Outcome: outcome})
				g.MoreNew = append(g.MoreNew, Increase{RuleID: id, Outcome: outcome, Count: more})
			}
		}
	}
}

func (c *comparison) compareRules() {
	if c.base.rules == nil || c.cand.rules == nil {
		return
	}
	add := func(id string) {
		before, now := c.base.state(id), c.cand.state(id)
		if change := ruleChange(before, now); change != "" {
			c.out.Rules = append(c.out.Rules, RuleChange{RuleID: id, Category: c.category(id), Change: change, Before: before, After: now})
		}
	}
	for _, r := range c.cand.Rules {
		add(r.RuleID)
	}
	for _, r := range c.base.Rules {
		if _, ok := c.cand.rules[r.RuleID]; !ok {
			add(r.RuleID)
		}
	}
}

func ruleChange(before, now *RuleState) string {
	idle := func(s *RuleState) bool { return s.Outcome == rule.OutcomeNotApplicable }
	switch {
	case now == nil:
		return RuleMissing
	case before == nil:
		return RuleAdded
	case now.Open > before.Open || isOpen(now.Outcome) && !isOpen(before.Outcome):
		return RuleBecameOpen
	case now.Open < before.Open || !isOpen(now.Outcome) && isOpen(before.Outcome):
		return RuleBecameDecided
	case idle(now) && !idle(before):
		return RuleBecameIdle
	case idle(before) && !idle(now):
		return RuleBecameActive
	case now.Outcome != before.Outcome:
		return RuleOutcomeChanged
	case now.Counts.Failed != before.Counts.Failed || now.Counts.Warned != before.Counts.Warned:
		return RuleCountsChanged
	}
	return "" // More or fewer items that passed say nothing.
}

func (c *comparison) compareConditions() {
	missing := func(from, in []rule.Condition) (list []string) {
		for _, condition := range from {
			if !slices.ContainsFunc(in, func(other rule.Condition) bool { return other.ID == condition.ID }) {
				list = append(list, condition.ID)
			}
		}
		return list
	}
	change := ConditionChange{Added: missing(c.cand.NotChecked, c.base.NotChecked), Removed: missing(c.base.NotChecked, c.cand.NotChecked)}
	if len(change.Added)+len(change.Removed) > 0 {
		c.out.NotChecked = &change
	}
}

func (c *comparison) warn() {
	add := func(code, message string) {
		c.out.Warnings = append(c.out.Warnings, Warning{Code: code, Message: message})
	}
	for _, side := range []struct {
		name string
		view
	}{{fromBaseline, c.base}, {fromCandidate, c.cand}} {
		missing := ""
		switch cut := len(side.FindingsTruncated); {
		case side.rules == nil && cut > 0:
			missing = "does not list the outcome of every rule, and leaves out findings"
		case side.rules == nil:
			missing = "does not list the outcome of every rule"
		case cut > 0:
			missing = "leaves out findings"
		case !side.UsableAsBaseline:
			missing = "says that it is not usable as a baseline"
		default:
			continue
		}
		add(side.name+"-incomplete", "The report about the "+side.name+" "+missing+", so not everything can be compared. A complete one needs -rules -limit 0.")
	}
	if c.base.Tool.Version != c.cand.Tool.Version {
		add("other-version", fmt.Sprintf("The reports come from different versions of uacheck, %s and %s, so a change can come from the check and not from the document.", c.base.Tool.Version, c.cand.Tool.Version))
	}
}

// conclude decides what counts as a regression or an uncertainty.
func (c *comparison) conclude() {
	out := c.out
	regress := func(is bool, code string) {
		if is && !slices.Contains(out.Regressions, code) {
			out.Regressions = append(out.Regressions, code)
		}
	}
	unsure := func(is bool, code string) {
		if is && !slices.Contains(out.Uncertainties, code) {
			out.Uncertainties = append(out.Uncertainties, code)
		}
	}
	has := func(list []Item, outcome rule.Outcome) bool {
		return slices.ContainsFunc(list, func(i Item) bool { return i.Outcome == outcome })
	}
	more := func(list []Increase, outcome rule.Outcome) bool {
		return slices.ContainsFunc(list, func(i Increase) bool { return i.Outcome == outcome })
	}
	conformance, quality := out.Findings.Conformance, out.Findings.Quality
	regress(has(conformance.New, rule.OutcomeFail) || more(conformance.MoreNew, rule.OutcomeFail), NewFailure)
	// A report of another program could give the verdict without a finding.
	regress(c.cand.Verdict == rule.VerdictFail && c.base.Verdict != rule.VerdictFail, NewFailure)
	unsure(has(conformance.Uncertain, rule.OutcomeFail), FindingNotAssessed)
	if c.Quality {
		regress(has(conformance.New, rule.OutcomeWarn) || more(conformance.MoreNew, rule.OutcomeWarn) || len(quality.New)+len(quality.MoreNew) > 0, NewAdvice)
		unsure(len(conformance.Uncertain)+len(quality.Uncertain) > 0, FindingNotAssessed)
	}
	counts := func(id string) bool { return c.Quality || c.category(id) == rule.Conformance }
	for id, open := range c.cand.open {
		unsure(open > c.base.open[id] && counts(id), RuleUndecided)
	}
	// The number can be the same, because the rule decided something else instead. One that
	// may be new counts too.
	for _, i := range slices.Concat(out.Findings.Undecided.New, itemsFrom(out.Findings.Undecided.Uncertain, fromCandidate)) {
		unsure(counts(i.RuleID), RuleUndecided)
	}
	unsure(c.newMayBeLeftOut(counts), FindingsLeftOut)
	unsure(c.cand.Verdict == rule.VerdictIncomplete && c.base.Verdict != rule.VerdictIncomplete && c.base.Verdict != rule.VerdictFail, RuleUndecided)
	for _, r := range out.Rules {
		unsure(r.After == nil && (c.Quality || r.Category == rule.Conformance), RuleNotRun)
	}
	unsure(out.NotChecked != nil && len(out.NotChecked.Added) > 0, ConditionNotChecked)
	if s := out.Structure; s != nil {
		regress(s.HeadingsLost > 0, LostHeading)
		unsure(s.HeadingsUncertain > 0, HeadingNotAssessed)
	}
	unsure(c.structureLost(), StructureNotAssessed)
	unsure(c.headingsUnknown, HeadingsNotCompared)
}

// newMayBeLeftOut reports whether a finding that the candidate leaves out may be new: the
// baseline has one that the candidate does not list, so the numbers alone do not tell.
func (c *comparison) newMayBeLeftOut(counts func(id string) bool) bool {
	if c.sameDocument() {
		return false
	}
	for id, hidden := range c.cand.FindingsTruncated {
		for outcome := range hidden {
			matters := outcome == rule.OutcomeFail || isOpen(outcome) || outcome == rule.OutcomeWarn && c.Quality
			if matters && counts(id) && c.base.FindingsTruncated[id][outcome]+c.goneListed[ruleOutcome{id, outcome}] > 0 {
				return true
			}
		}
	}
	return false
}

func (c *comparison) status() Status {
	out := c.out
	fixed := len(out.Findings.Conformance.Resolved)+len(out.Findings.Quality.Resolved) > 0
	changed := len(out.Rules) > 0 || out.NotChecked != nil || out.Structure != nil || out.Baseline != nil && out.Baseline.Verdict != out.Candidate.Verdict
	for _, g := range out.Findings.all() {
		changed = changed || len(g.New)+len(g.MoreNew)+len(g.Resolved)+len(g.Uncertain) > 0 ||
			slices.ContainsFunc(g.Unchanged, func(i Item) bool { return i.Was != "" })
	}
	switch {
	case len(out.Regressions) > 0:
		return Regressed
	case len(out.Uncertainties) > 0:
		return Uncertain
	case fixed:
		return Fixed
	case changed:
		return Changed
	}
	return Unchanged
}

// dropText leaves out everything that quotes a document.
func (f *File) dropText() {
	for _, g := range f.Findings.all() {
		for _, list := range [][]Item{g.New, g.Resolved, g.Uncertain, g.Unchanged} {
			for i := range list {
				list[i].Location.Text, list[i].Location.Under, list[i].Facts = "", "", nil
			}
		}
	}
	if s := f.Structure; s != nil {
		for _, list := range [][]report.Heading{s.LostHeadings, s.UncertainHeadings, s.AddedHeadings} {
			for i := range list {
				list[i].Text = ""
			}
		}
		for _, list := range [][]HeadingChange{s.MovedHeadings, s.ChangedHeadings} {
			for i := range list {
				list[i].Before.Text, list[i].After.Text = "", ""
			}
		}
	}
}
