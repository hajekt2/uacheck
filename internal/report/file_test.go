package report

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

// place is a target at a fixed location. Its path identifies it.
type place rule.Location

func (p place) Locate(context.Context) (rule.Location, rule.Identity, error) {
	return rule.Location(p), rule.Identity{Type: string(p.On), Content: p.StructPath, N: 1}, nil
}

// drawing is a place whose element has no readable content.
type drawing struct{ place }

func (d drawing) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	location, identity, err := d.place.Locate(ctx)
	identity.MayMove = true
	return location, identity, err
}

func finding(outcome rule.Outcome, code, message string, target rule.Target) rule.Finding {
	return rule.Finding{Outcome: outcome, Code: code, Message: message, Target: target}
}

func result(t *testing.T, id string, outcome rule.Outcome, counts rule.Counts, findings ...rule.Finding) rule.Result {
	t.Helper()
	for i := range findings {
		findings[i].RuleID = id
	}
	r := rule.Result{RuleID: id, Outcome: outcome, Counts: counts, Findings: findings}
	if err := r.Complete(context.Background()); err != nil {
		t.Fatal(err)
	}
	return r
}

func builtin(t *testing.T) *rule.Catalogue {
	t.Helper()
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	return catalogue
}

// all adds a not_applicable result for every other rule of the catalogue.
func all(t *testing.T, results ...rule.Result) []rule.Result {
	t.Helper()
	for _, def := range builtin(t).Definitions() {
		if !slices.ContainsFunc(results, func(r rule.Result) bool { return r.RuleID == def.ID }) {
			results = append(results, rule.Result{RuleID: def.ID, Outcome: rule.OutcomeNotApplicable})
		}
	}
	return results
}

func facts(path string) FileFacts {
	part := 1
	return FileFacts{Path: path, SHA256: strings.Repeat("0123456789abcdef", 4), Pages: 2, PDFVersion: "1.7", ClaimsPDFUAPart: &part}
}

func build(t *testing.T, path string, opts Options, results ...rule.Result) File {
	t.Helper()
	opts.ToolVersion = "0.0.0-test"
	f, err := Build(facts(path), builtin(t), all(t, results...), opts)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func encode(t *testing.T, v any) string {
	t.Helper()
	var b bytes.Buffer
	if err := WriteJSON(&b, v); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func text(t *testing.T, f File) string {
	t.Helper()
	var b strings.Builder
	if err := f.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func failing(t *testing.T) []rule.Result {
	figure := func(n int, under string) rule.Finding {
		f := finding(rule.OutcomeFail, "missing", "Figure has no alternative text.", place{
			On: rule.OnElement, Page: 1, StructPath: fmt.Sprintf("/Document[1]/Figure[%d]", n), Under: under,
			Object: "15 0 R", MCIDs: []int{3}, BBox: &[4]float64{56, 589.85, 256, 679.85},
		})
		f.Facts = map[string]any{"Alt": nil, "ActualText": nil}
		return f
	}
	return []rule.Result{
		result(t, "text-contrast", rule.OutcomeWarn, rule.Counts{Passed: 40, Warned: 1}, finding(rule.OutcomeWarn, "low-contrast", "Contrast is 3.1:1.",
			place{On: rule.OnElement, Page: 2, StructPath: "/Document[1]/P[4]", Text: "Prices exclude VAT"})),
		result(t, "figure-alternative-text", rule.OutcomeFail, rule.Counts{Passed: 1, Failed: 2}, figure(1, "Sales"), figure(2, "Costs")),
		result(t, "numbered-headings-do-not-skip-level", rule.OutcomeFail, rule.Counts{Passed: 2, Failed: 1}, finding(rule.OutcomeFail, "level-skipped", "H4 follows H2.",
			place{On: rule.OnElement, Page: 2, StructPath: "/Document[1]/H4[1]", Text: "Details"})),
		result(t, "text-maps-to-unicode", rule.OutcomeUndecided, rule.Counts{Passed: 3}, finding(rule.OutcomeUndecided, "font-unreadable", "A font could not be read.",
			rule.UnknownTarget("content-limit"))),
		result(t, "headings-present", rule.OutcomePass, rule.Counts{Passed: 1}, finding(rule.OutcomeReview, "looks-like-heading", "Is this paragraph a heading?",
			place{On: rule.OnElement, Page: 1, StructPath: "/Document[1]/P[2]", Text: "Outlook"})),
		result(t, "content-tagged-or-artifact", rule.OutcomePass, rule.Counts{Passed: 44}),
	}
}

func clean(t *testing.T) []rule.Result {
	return []rule.Result{
		result(t, "content-tagged-or-artifact", rule.OutcomePass, rule.Counts{Passed: 44}),
		result(t, "document-title-metadata", rule.OutcomePass, rule.Counts{Passed: 1}),
		result(t, "figure-alternative-text", rule.OutcomePass, rule.Counts{Passed: 3}),
	}
}

func TestBuildOrdersFindings(t *testing.T) {
	f := build(t, "broken.pdf", Options{Limit: DefaultLimit}, failing(t)...)
	var got []string
	for _, finding := range f.Findings {
		got = append(got, fmt.Sprintf("%s %s %d", finding.RuleID, finding.Outcome, finding.Location.Page))
	}
	want := []string{
		"figure-alternative-text fail 1",
		"figure-alternative-text fail 1",
		"numbered-headings-do-not-skip-level fail 2",
		"text-maps-to-unicode undecided 0",
		"text-contrast warn 2",
		"headings-present review 1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if f.Findings[0].Location.StructPath != "/Document[1]/Figure[1]" {
		t.Errorf("findings of a rule changed order on one page: %+v", f.Findings[0])
	}
	if f.Verdict != rule.VerdictFail || f.UsableAsBaseline || f.FindingsTruncated["figure-alternative-text"] != nil {
		t.Errorf("verdict %s, baseline %v, truncated %v", f.Verdict, f.UsableAsBaseline, f.FindingsTruncated)
	}
	for _, evidence := range []string{`"object"`, `"mcids"`, `"mcids_truncated"`, `"bbox"`, `"facts"`, `"severity"`, `"description"`, `"rules":[`} {
		if strings.Contains(encode(t, f), evidence) {
			t.Errorf("report contains %s", evidence)
		}
	}
	c := f.Summary.Conformance
	if c.Rules.Fail != 2 || c.Rules.Undecided != 1 || c.Items.Failed != 3 || f.Summary.Quality.Items.Warned != 1 {
		t.Errorf("summary %+v", f.Summary)
	}
}

func TestBuildIgnoresArrivalOrder(t *testing.T) {
	results := all(t, failing(t)...)
	opts := Options{Limit: 1, Rules: true}
	first, err := Build(facts("broken.pdf"), builtin(t), results, opts)
	if err != nil {
		t.Fatal(err)
	}
	for seed := range int64(5) {
		rand.New(rand.NewSource(seed)).Shuffle(len(results), func(i, j int) { results[i], results[j] = results[j], results[i] })
		again, err := Build(facts("broken.pdf"), builtin(t), results, opts)
		if err != nil {
			t.Fatal(err)
		}
		if encode(t, first) != encode(t, again) || text(t, first) != text(t, again) {
			t.Fatal("the order of the results changed the report")
		}
	}
}

// many returns a failing result with n findings on different pages.
func many(t *testing.T, id string, n int, more ...rule.Finding) rule.Result {
	var list []rule.Finding
	for i := range n {
		list = append(list, finding(rule.OutcomeFail, "wrong-parent", "The element is not where it belongs.", place{
			On: rule.OnElement, Page: i + 1, StructPath: fmt.Sprintf("/Document[1]/Sect[%d]/Table[2]/TR[1]/TH[3]", i+1),
			Text: "Outstanding balance at the end of the period", Under: "Notes to the accounts",
		}))
	}
	return result(t, id, rule.OutcomeFail, rule.Counts{Failed: n}, append(list, more...)...)
}

func TestLimit(t *testing.T) {
	open := finding(rule.OutcomeUndecided, "content-limit", "Page 9 was not read.", rule.UnknownTarget("content-limit"))
	other := finding(rule.OutcomeUndecided, "stream-unreadable", "Page 8 was not read.", rule.UnknownTarget("stream-unreadable"))
	results := []rule.Result{many(t, "th-element-placement", 7, open, other)}
	tests := []struct {
		limit, shown, hidden int
	}{
		{0, 9, 0}, {1, 2, 7}, {5, 6, 3}, {8, 8, 1}, {9, 9, 0},
	}
	for _, test := range tests {
		f := build(t, "many.pdf", Options{Limit: test.limit, Rules: true}, results...)
		hidden := 0
		for _, n := range f.FindingsTruncated["th-element-placement"] {
			hidden += n
		}
		if len(f.Findings) != test.shown || hidden != test.hidden {
			t.Errorf("limit %d: %d shown, %v hidden", test.limit, len(f.Findings), f.FindingsTruncated)
		}
		if !slices.ContainsFunc(f.Findings, func(f rule.Finding) bool { return f.Outcome == rule.OutcomeUndecided }) {
			t.Errorf("limit %d hides that the rule could not decide everything", test.limit)
		}
		if f.UsableAsBaseline != (test.hidden == 0) {
			t.Errorf("limit %d: usable as a baseline: %v", test.limit, f.UsableAsBaseline)
		}
		if f.Summary.Conformance.Items.Failed != 7 || f.Summary.Conformance.Rules.PartlyUndecided != 1 {
			t.Errorf("limit %d changed the summary: %+v", test.limit, f.Summary.Conformance)
		}
	}
	if build(t, "many.pdf", Options{}, results...).UsableAsBaseline {
		t.Error("a report without the list of rules is offered as a baseline")
	}
}

// A quality rule shows its failure before pages it could not decide.
func TestLimitKeepsTheFailureOfAQualityRule(t *testing.T) {
	list := []rule.Finding{finding(rule.OutcomeFail, "items-failed", "1 item failed.", rule.UnknownTarget("location-not-available"))}
	for page := range 3 {
		list = append(list, finding(rule.OutcomeUndecided, "page-content-invalid", "The text was not checked.", rule.PageTarget(page+1)))
	}
	r := result(t, "text-contrast", rule.OutcomeFail, rule.Counts{Failed: 1}, list...)
	for limit := 1; limit <= 4; limit++ {
		f := build(t, "a.pdf", Options{Limit: limit}, r)
		if len(f.Findings) != limit || f.Findings[limit-1].Outcome != rule.OutcomeFail || f.FindingsTruncated["text-contrast"][rule.OutcomeUndecided] != 4-limit {
			t.Errorf("limit %d: %+v, hidden %v", limit, f.Findings, f.FindingsTruncated)
		}
	}
}

// The size is logged for information; there is no bound to meet.
func TestManyRules(t *testing.T) {
	var results []rule.Result
	for _, def := range builtin(t).Definitions() {
		if def.Category == rule.Conformance && len(results) < 20 {
			results = append(results, many(t, def.ID, 10))
		}
	}
	f := build(t, "large.pdf", Options{Limit: DefaultLimit}, results...)
	t.Logf("%d bytes for %d of 200 findings in 20 rules", len(encode(t, f)), len(f.Findings))
	if len(f.Findings) != 100 || len(f.Guidance) != 20 || f.Summary.Conformance.Items.Failed != 200 {
		t.Errorf("%d findings in %d rules shown, %d items counted", len(f.Findings), len(f.Guidance), f.Summary.Conformance.Items.Failed)
	}
}

func TestCountsWithoutFindings(t *testing.T) {
	stopped := func() rule.Finding {
		return finding(rule.OutcomeError, "rule-stopped", "The rule stopped.", rule.UnknownTarget("rule-stopped"))
	}
	f := build(t, "counted.pdf", Options{Limit: 1},
		result(t, "fonts-embedded", rule.OutcomeFail, rule.Counts{Failed: 3}, stopped()),
		result(t, "table-rows-regular", rule.OutcomeWarn, rule.Counts{Warned: 4}, stopped()))
	var got []string
	for _, finding := range f.Findings {
		got = append(got, finding.RuleID+" "+finding.Code)
	}
	want := []string{"fonts-embedded failed-items-not-listed", "table-rows-regular rule-stopped", "fonts-embedded rule-stopped"}
	if !slices.Equal(got, want) || f.FindingsTruncated["table-rows-regular"][rule.OutcomeWarn] != 1 {
		t.Errorf("got %q, truncated %v", got, f.FindingsTruncated)
	}
	if output := text(t, f); !strings.Contains(output, "FAILED\n  Fonts are embedded (ISO 14289-1:2014 7.21.4.1): 3 items") {
		t.Errorf("text does not show the failure:\n%s", output)
	}
}

func TestNoText(t *testing.T) {
	font := result(t, "fonts-embedded", rule.OutcomeFail, rule.Counts{Failed: 1}, finding(rule.OutcomeFail, "not-embedded", "The font is not embedded.",
		place{On: rule.OnFont, Page: 1, Font: "Tinos-Bold", Under: "Sales"}))
	f := build(t, "broken.pdf", Options{NoText: true}, append(failing(t), font)...)
	for name, output := range map[string]string{"json": encode(t, f), "text": text(t, f)} {
		for _, quoted := range []string{"Sales", "Costs", "Prices", "Outlook", `"text"`, `"under"`} {
			if strings.Contains(output, quoted) {
				t.Errorf("%s output contains %s", name, quoted)
			}
		}
		if !strings.Contains(output, "/Document[1]/Figure[2]") {
			t.Errorf("%s output lost the path", name)
		}
		if !strings.Contains(output, "Tinos-Bold") {
			t.Errorf("%s output lost the name of the font", name)
		}
	}
}

func TestAsk(t *testing.T) {
	ids := func(f File) (list []string) {
		for _, q := range f.Ask {
			list = append(list, fmt.Sprintf("%s %d", q.RuleID, q.Items))
		}
		return list
	}
	want := []string{"content-tagged-or-artifact 44", "figure-alternative-text 3", "document-title-metadata 1"}
	if got := ids(build(t, "clean.pdf", Options{}, clean(t)...)); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if got := ids(build(t, "empty.pdf", Options{})); got != nil {
		t.Errorf("questions about content the document does not have: %q", got)
	}
	for _, q := range generalQuestions {
		if _, ok := builtin(t).Lookup(q.RuleID); !ok {
			t.Errorf("question hangs on unknown rule %s", q.RuleID)
		}
	}

	// Passing link-annotation-contents and annotation-alternative-description
	// produce distinct review questions; failing link-annotation-contents omits it.
	linkPass := build(t, "links.pdf", Options{},
		result(t, "link-annotation-contents", rule.OutcomePass, rule.Counts{Passed: 2}),
		result(t, "annotation-alternative-description", rule.OutcomePass, rule.Counts{Passed: 1}),
	)
	if got := ids(linkPass); !slices.Equal(got, []string{"annotation-alternative-description 1", "link-annotation-contents 2"}) {
		t.Errorf("passing links+annots ask = %q", got)
	}
	for _, q := range linkPass.Ask {
		if q.RuleID == "annotation-alternative-description" && strings.Contains(q.Question, "link") {
			t.Errorf("annotation-alternative-description question should not mention link: %q", q.Question)
		}
		if q.RuleID == "link-annotation-contents" && !strings.Contains(q.Question, "link") {
			t.Errorf("link-annotation-contents question should mention link: %q", q.Question)
		}
	}
	linkFail := build(t, "bad-links.pdf", Options{},
		result(t, "link-annotation-contents", rule.OutcomeFail, rule.Counts{Failed: 1},
			finding(rule.OutcomeFail, "description-missing", "Link has no Contents.", place{On: rule.OnPage, Page: 1})),
	)
	if got := ids(linkFail); got != nil {
		t.Errorf("failing link-annotation-contents should not ask a question: %q", got)
	}
}

func TestNotChecked(t *testing.T) {
	f := build(t, "clean.pdf", Options{}, clean(t)...)
	if len(f.NotChecked) != len(builtin(t).NotChecked()) || f.Verdict != rule.VerdictNoFailuresFound {
		t.Errorf("%d conditions, verdict %s", len(f.NotChecked), f.Verdict)
	}
}

func TestNoResult(t *testing.T) {
	f, err := NoResult(FileFacts{Path: "cut.pdf"}, CauseNotPDF, "The file has no PDF header.", Options{ToolVersion: "0.0.0-test"})
	if err != nil {
		t.Fatal(err)
	}
	if f.Verdict != VerdictError || len(f.Findings) != 1 || f.Findings[0].Outcome != rule.OutcomeError || f.UsableAsBaseline {
		t.Errorf("got %+v", f)
	}
	if c := f.Summary.Conformance.Rules; c != (RuleCounts{Error: 1}) {
		t.Errorf("summary counts %+v", c)
	}
	if output := encode(t, f); strings.Contains(output, "not_checked") {
		t.Errorf("an unread file lists what was not checked: %s", output)
	}
	for message, want := range map[string]string{"": "No reason is known.", " \n": "No reason is known.", "no \xff bytes": "no \ufffd bytes"} {
		if f, err := NoResult(FileFacts{Path: "cut.pdf"}, CauseDamaged, message, Options{}); err != nil || f.Findings[0].Message != want {
			t.Errorf("message %q: %v, %+v", message, err, f.Findings)
		}
	}
	if _, err := NoResult(FileFacts{Path: "cut.pdf"}, "other", "No header.", Options{}); err == nil {
		t.Error("accepted an unknown cause")
	}
}

func TestBuildRejects(t *testing.T) {
	complete := all(t)
	long := result(t, "th-element-placement", rule.OutcomeFail, rule.Counts{Failed: 1},
		finding(rule.OutcomeFail, "wrong-parent", "Wrong.", place{On: rule.OnPage, Page: 1, Text: strings.Repeat("é", rule.MaxLocationText)}))
	long.Findings[0].Location.Text += "é"
	replaced := slices.DeleteFunc(slices.Clone(complete), func(r rule.Result) bool { return r.RuleID == long.RuleID })
	tests := map[string]struct {
		results []rule.Result
		opts    Options
	}{
		"missing result":  {complete[1:], Options{}},
		"two results":     {append(slices.Clone(complete), complete[0]), Options{}},
		"unknown rule":    {append(slices.Clone(complete), rule.Result{RuleID: "absent", Outcome: rule.OutcomeNotApplicable}), Options{}},
		"too long a text": {append(replaced, long), Options{}},
		"negative limit":  {complete, Options{Limit: -1}},
	}
	for name, test := range tests {
		if _, err := Build(facts("a.pdf"), builtin(t), test.results, test.opts); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestShow(t *testing.T) {
	file := build(t, "broken.pdf", Options{Limit: 1}, failing(t)...)
	id := file.Findings[0].ID
	found, err := file.Show(id, "")
	if err != nil {
		t.Fatal(err)
	}
	f := found.Finding
	if !found.Found || f.Location.Object != "15 0 R" || len(f.Location.MCIDs) != 1 || f.Location.BBox == nil || len(f.Facts) != 2 || found.ID != id || found.Message != "" {
		t.Errorf("evidence is missing: %+v", found)
	}
	if !slices.Equal(found.Guidance.Conditions, []string{"13-004"}) || found.Guidance.Description == "" {
		t.Errorf("guidance %+v", found.Guidance)
	}
	tests := []struct{ ruleID, want string }{
		{"", noSuchFinding + nameTheRule + `"}`},
		{"text-maps-to-unicode", noSuchFinding + ruleIsOpen +
			`","rule":{"rule_id":"text-maps-to-unicode","outcome":"undecided","counts":{"passed":3,"warned":0,"failed":0},"open":1}}`},
		{"figure-alternative-text", noSuchFinding + `","rule":{"rule_id":"figure-alternative-text","outcome":"fail","counts":{"passed":1,"warned":0,"failed":2}}}`},
		{"note-id", noSuchFinding + ruleIsIdle + `","rule":{"rule_id":"note-id","outcome":"not_applicable","counts":{"passed":0,"warned":0,"failed":0}}}`},
	}
	for _, test := range tests {
		absent, err := file.Show("000000000000", test.ruleID)
		if err != nil {
			t.Fatal(err)
		}
		want := `"verdict":"fail","id":"000000000000","found":false,"message":"` + test.want
		if got := strings.TrimSpace(encode(t, absent)); !strings.HasSuffix(got, want) {
			t.Errorf("%s: got %s\nwant %s", test.ruleID, got, want)
		}
	}
	// A finding of another rule is not gone, also for the start of its ID.
	for _, start := range []string{id, id[:11]} {
		other, err := file.Show(start, "note-id")
		if want := "finding " + id + " is in this file, but belongs to rule figure-alternative-text"; err == nil || err.Error() != want {
			t.Errorf("%s of another rule: %+v, %v", start, other, err)
		}
	}
	if same, err := file.Show(id, "figure-alternative-text"); err != nil || !same.Found {
		t.Errorf("of the same rule: %+v, %v", same, err)
	}
	hidden, err := build(t, "broken.pdf", Options{NoText: true}, failing(t)...).Show(id, "")
	if err != nil {
		t.Fatal(err)
	}
	if l := hidden.Finding.Location; l.Text != "" || l.Under != "" || hidden.Finding.Facts != nil || l.Object == "" {
		t.Errorf("without text: %+v", hidden.Finding)
	}
	if again, err := file.Show(id, ""); err != nil || again.Finding.Location.Under == "" || again.Finding.Facts == nil {
		t.Errorf("a second answer about the same finding: %+v, %v", again.Finding, err)
	}
}

// The start of an ID is enough unless several findings have it.
func TestShowStartOfID(t *testing.T) {
	first := several(rule.OutcomeWarn, 3)
	r := result(t, "text-contrast", rule.OutcomeWarn, rule.Counts{Warned: 3}, first...)
	for i, id := range []string{"abc000000001", "abc000000002", "def000000003"} {
		r.Findings[i].ID = id
	}
	file := build(t, "a.pdf", Options{Limit: 1}, r)
	shown, err := file.Show("d", "")
	if err != nil || !shown.Found || shown.ID != "def000000003" || shown.Finding.ID != shown.ID || shown.Message != idIsShort {
		t.Errorf("one fits: %+v, %v", shown, err)
	}
	_, err = file.Show("abc", "")
	var ambiguous *WrongRequest
	if !errors.As(err, &ambiguous) || len(ambiguous.Findings) != 2 {
		t.Fatalf("two fit: %v", err)
	}
	for i, line := range ambiguous.Findings {
		if want := fmt.Sprintf("text-contrast: page %d, /P[%d]: Sample. [abc00000000%d]", i+1, i+1, i+1); line != want {
			t.Errorf("got %s, want %s", line, want)
		}
	}
	if _, err = file.Show("abc", "note-id"); !errors.As(err, &ambiguous) || len(ambiguous.Findings) != 2 ||
		err.Error() != "2 findings have an ID that starts with abc, but none belongs to rule note-id" {
		t.Errorf("two of another rule: %v", err)
	}
	if shown, err := file.Show("abc000000002", ""); err != nil || shown.Finding.Location.Page != 2 || shown.Message != "" {
		t.Errorf("the whole ID: %+v, %v", shown, err)
	}
}

// Two findings must not get mixed up, whatever the caller hands over.
func TestFindingIDsAreUnique(t *testing.T) {
	stopped := result(t, "note-id", rule.OutcomeFail, rule.Counts{Failed: 3},
		finding(rule.OutcomeError, "rule-stopped", "The rule stopped.", rule.UnknownTarget("location-not-available")))
	withCode := func(code string) rule.Result {
		r := stopped
		r.Findings = slices.Clone(r.Findings)
		r.Findings[0].Code = code
		return r
	}
	other := result(t, "text-contrast", rule.OutcomeWarn, rule.Counts{Warned: 1}, several(rule.OutcomeWarn, 1)...)
	other.Findings[0].ID = stopped.Findings[0].ID
	tests := map[string]struct {
		results []rule.Result
		valid   bool
	}{
		"own code":                {[]rule.Result{stopped}, true},
		"reserved code":           {[]rule.Result{withCode("failed-items-not-listed")}, false},
		"other reserved code":     {[]rule.Result{withCode("warned-items-not-listed")}, false},
		"same id in another rule": {[]rule.Result{stopped, other}, false},
	}
	for name, test := range tests {
		results := all(t, test.results...)
		_, buildErr := Build(facts("a.pdf"), builtin(t), results, Options{})
		if (buildErr == nil) != test.valid {
			t.Errorf("%s: valid=%v, got error %v", name, test.valid, buildErr)
		}
	}
}

// Page order wins over the category and the order of the rules.
func TestOrderInsideSection(t *testing.T) {
	at := func(id string, page int) rule.Result {
		return result(t, id, rule.OutcomeUndecided, rule.Counts{}, finding(rule.OutcomeUndecided, "content-limit", "Not read.",
			place{On: rule.OnElement, Page: page, StructPath: "/P[1]"}))
	}
	f := build(t, "a.pdf", Options{}, at("text-contrast", 1), at("fonts-embedded", 2), at("figure-alternative-text", 2), at("note-id", 3),
		result(t, "metadata-stream-present", rule.OutcomeUndecided, rule.Counts{}, finding(rule.OutcomeUndecided, "content-limit", "Not read.", rule.DocumentTarget())))
	var got []string
	for _, finding := range f.Findings {
		got = append(got, finding.RuleID)
	}
	want := []string{"text-contrast", "figure-alternative-text", "fonts-embedded", "note-id", "metadata-stream-present"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

// A person checks a file again that gave no result and asks for the old finding.
func TestShowAfterNoResult(t *testing.T) {
	tests := []struct {
		cause                   Cause
		ruleID, remedy, message string
	}{
		{CauseNotReadable, "file-readable", "complete PDF", "No such finding. The file can be read now."},
		{CauseNotPDF, "file-readable", "complete PDF", "No such finding. The file can be read now."},
		{CauseDamaged, "file-readable", "complete PDF", "No such finding. The file can be read now."},
		{CausePassword, "file-readable", "password", "No such finding. The file can be read now."},
		{CauseTooLarge, "file-readable", "Split a file", "No such finding. The file can be read now."},
		{CauseDeadline, "check-finished", "more time", "No such finding. The check finished now."},
		{CauseStopped, "check-finished", "problem of uacheck", "No such finding. The check finished now."},
		{CauseInternal, "check-finished", "problem of uacheck", "No such finding. The check finished now."},
	}
	if len(tests) != len(standIns) {
		t.Errorf("%d causes tested of %d", len(tests), len(standIns))
	}
	for _, test := range tests {
		report, err := NoResult(FileFacts{Path: "a.pdf"}, test.cause, "Sample.", Options{})
		if err != nil {
			t.Fatal(err)
		}
		old := report.Findings[0]
		if old.RuleID != test.ruleID || old.Code != string(test.cause) || !strings.Contains(report.Guidance[old.RuleID].Remediation, test.remedy) {
			t.Errorf("%s: finding %+v, guidance %+v", test.cause, old, report.Guidance)
		}
		// It is still there while the file gives no result. Nothing is known about others.
		if still, err := report.Show(old.ID, ""); err != nil || !still.Found || still.Verdict != VerdictError || still.Finding.Code != string(test.cause) {
			t.Errorf("%s: %+v, %v", test.cause, still, err)
		}
		if other, err := report.Show(old.ID, "note-id"); err == nil || err.Error() != "finding "+old.ID+" is in this file, but belongs to rule "+old.RuleID {
			t.Errorf("%s: %+v, %v", test.cause, other, err)
		}
		for _, id := range []string{"000000000000", old.ID[:3]} {
			if gone, err := report.Show(id, "note-id"); err != nil || gone.Found || gone.Rule.RuleID != old.RuleID ||
				gone.Message != "No rule gave a result, so nothing is known about this finding. Sample." {
				t.Errorf("%s: %+v, %v", test.cause, gone, err)
			}
		}
		shown, err := build(t, "a.pdf", Options{}, clean(t)...).Show(old.ID, old.RuleID)
		if err != nil {
			t.Fatal(err)
		}
		want := `"id":"` + old.ID + `","found":false,"message":"` + test.message + `",` +
			`"rule":{"rule_id":"` + test.ruleID + `","outcome":"pass","counts":{"passed":1,"warned":0,"failed":0}}}`
		if got := strings.TrimSpace(encode(t, shown)); !strings.HasSuffix(got, want) {
			t.Errorf("got %s\nwant %s", got, want)
		}
		if _, ok := builtin(t).Lookup(old.RuleID); ok {
			t.Errorf("a rule of the catalogue has the reserved id %s", old.RuleID)
		}
	}
}

// All problems with an unknown place and the same cause share one ID.
func TestUnknownPlaceMayMove(t *testing.T) {
	f := build(t, "a.pdf", Options{}, result(t, "fonts-embedded", rule.OutcomeFail, rule.Counts{Failed: 2},
		finding(rule.OutcomeFail, "not-embedded", "2 fonts are not embedded.", rule.UnknownTarget("location-not-available"))))
	if !f.Findings[0].IDMayMove {
		t.Error("the ID of a finding without a place counts as stable")
	}
	if got := text(t, f); strings.Contains(got, "may name another") {
		t.Errorf("text says twice that the place is not known:\n%s", got)
	}
	if shown, err := f.Show(f.Findings[0].ID, ""); err != nil || shown.Message != placeUnknown+" "+countsHelp {
		t.Errorf("%+v, %v", shown, err)
	}
	// Only failures and warnings are counted.
	open := build(t, "a.pdf", Options{}, result(t, "fonts-embedded", rule.OutcomeFail, rule.Counts{Failed: 2}, slices.Concat(
		several(rule.OutcomeFail, 2), []rule.Finding{finding(rule.OutcomeUndecided, "content-limit", "A font was not read.", rule.UnknownTarget("content-limit"))})...))
	for _, finding := range open.Findings {
		if finding.Outcome != rule.OutcomeUndecided {
			continue
		}
		if shown, err := open.Show(finding.ID, ""); err != nil || shown.Message != placeUnknown {
			t.Errorf("undecided: %+v, %v", shown, err)
		}
	}
}

// Findings and open conditions name a clause in the same form.
func TestClauseForm(t *testing.T) {
	f := build(t, "broken.pdf", Options{}, failing(t)...)
	clauses := []string{f.Guidance["figure-alternative-text"].Clause}
	for _, c := range f.NotChecked {
		clauses = append(clauses, c.Clause)
	}
	for _, clause := range clauses {
		if !regexp.MustCompile(`^ISO 14289-1:2014 [5-7](\.[0-9]+)*$`).MatchString(clause) {
			t.Errorf("clause %q", clause)
		}
	}
}

func TestTruncatedByOutcome(t *testing.T) {
	r := result(t, "text-contrast", rule.OutcomeWarn, rule.Counts{Warned: 9}, slices.Concat(several(rule.OutcomeWarn, 9), several(rule.OutcomeReview, 2))...)
	want := `"findings_truncated":{"text-contrast":{"review":2,"warn":4}}`
	if got := encode(t, build(t, "a.pdf", Options{Limit: DefaultLimit}, r)); !strings.Contains(got, want) {
		t.Errorf("no %s in %s", want, got)
	}
	if got := encode(t, build(t, "a.pdf", Options{}, r)); strings.Contains(got, "findings_truncated") {
		t.Errorf("a full report counts hidden findings: %s", got)
	}
}

func TestIDMayMove(t *testing.T) {
	const textNote, showNote = "may name another element after an edit", "After an edit this ID may name another element"
	at := place{On: rule.OnElement, Page: 1, StructPath: "/Document[1]/Figure[1]", ElementID: rule.ElementIDText("")}
	for _, mayMove := range []bool{true, false} {
		var target rule.Target = at
		if mayMove {
			target = drawing{at}
		}
		r := result(t, "figure-alternative-text", rule.OutcomeFail, rule.Counts{Failed: 1}, finding(rule.OutcomeFail, "missing", "Missing.", target))
		f := build(t, "drawing.pdf", Options{}, r)
		shown, err := f.Show(f.Findings[0].ID, "")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(encode(t, f), `"id_may_move":true`) != mayMove || strings.Contains(text(t, f), textNote) != mayMove ||
			strings.Contains(shown.Message, showNote) != mayMove || shown.Finding.IDMayMove != mayMove {
			t.Errorf("may move %v: %s\n%s\n%+v", mayMove, encode(t, f), text(t, f), shown)
		}
		if !strings.Contains(text(t, f), "ID <>") {
			t.Errorf("the empty element ID is missing:\n%s", text(t, f))
		}
		for ref, v := range map[string]any{"#": f, "#/$defs/shown": shown} {
			if err := CheckSchema(t, ref, v); err != nil {
				t.Error(err)
			}
		}
	}
}

// The schema accepts what the escaping helpers write and no raw name.
func TestSchemaEscapedNames(t *testing.T) {
	schema := readSchema(t)
	accepts := func(field, text string) bool {
		return schema.check("#/$defs/location", map[string]any{"on": "element", field: text}) == nil
	}
	for _, name := range []string{"", "Figure", "Å b", "a/b[1]#", "\n\x1b\x7f\u009b", "\xff\xfe"} {
		if path := "/Document[1]" + rule.StructPathStep(name, 2); !accepts("struct_path", path) {
			t.Errorf("rejects path %q", path)
		}
		if !accepts("font", rule.EscapeName(name)) || !accepts("element_id", rule.ElementIDText(name)) {
			t.Errorf("rejects %q as a font or an ID", name)
		}
	}
	for _, name := range []string{"", "a#", "a#zz", "a#0a", "##", "a/b", "a[b", "a\n", "a\x7f", "a\u009b"} {
		if accepts("struct_path", "/"+name+"[1]") || accepts("font", name) {
			t.Errorf("accepts raw name %q", name)
		}
	}
}

// Readers accept unknown fields and new values of some fields, so the schema must
// not forbid them. Our own reports are still checked for what it does not list, by
// the test helper.
func TestSchemaCanGrow(t *testing.T) {
	mayGrow := map[string]int{"code": 0, "why": 0, "rule_id": 0, "on": 0, "profile": 0}
	var walk func(at string, node any)
	walk = func(at string, node any) {
		switch v := node.(type) {
		case map[string]any:
			if v["additionalProperties"] == false {
				t.Errorf("%s forbids fields that it does not list", at)
			}
			for name, sub := range v {
				walk(at+"/"+name, sub)
				field, _ := sub.(map[string]any)
				if _, ok := mayGrow[name]; !ok || field == nil {
					continue
				}
				mayGrow[name]++
				if field["enum"] != nil || field["const"] != nil {
					t.Errorf("%s/%s forbids new values", at, name)
				}
				if pattern, _ := field["pattern"].(string); pattern != "" && !regexp.MustCompile(pattern).MatchString("new-value-2") {
					t.Errorf("%s/%s has a pattern that forbids new values", at, name)
				}
			}
		case []any:
			for _, sub := range v {
				walk(at, sub)
			}
		}
	}
	schema := readSchema(t)
	walk("#", schema.root)
	for name, n := range mayGrow {
		if n == 0 {
			t.Errorf("schema has no field %s", name)
		}
	}
	for _, on := range []rule.Place{rule.OnElement, rule.OnAnnotation, rule.OnFont, rule.OnPage, rule.OnDocument, rule.OnUnknown} {
		if err := schema.check("#/$defs/location", map[string]any{"on": string(on)}); err != nil {
			t.Error(err)
		}
	}
	if schema.check("#/$defs/location", map[string]any{"on": "region"}) == nil || schema.check("#/properties/profile", "ua2") == nil {
		t.Error("the test helper does not notice an unlisted value")
	}
	if schema.check("#/$defs/location", map[string]any{"on": "page", "new": 1.0}) == nil {
		t.Error("the test helper does not notice an unlisted field")
	}
}

func TestReportsMatchSchema(t *testing.T) {
	schema := readSchema(t)
	unreadable, err := NoResult(FileFacts{Path: "cut.pdf"}, CauseNotPDF, "The file has no PDF header.", Options{})
	if err != nil {
		t.Fatal(err)
	}
	file := build(t, "a.pdf", Options{}, failing(t)...)
	found, err := file.Show(file.Findings[0].ID, "")
	if err != nil {
		t.Fatal(err)
	}
	absent, err := file.Show("000000000000", "text-maps-to-unicode")
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := unreadable.Show("000000000000", "")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, ref string
		value     any
	}{
		{"failing", "#", build(t, "a.pdf", Options{Limit: 1, Rules: true}, failing(t)...)},
		{"clean", "#", build(t, "a.pdf", Options{}, clean(t)...)},
		{"nothing to say", "#", build(t, "a.pdf", Options{})},
		{"unreadable", "#", unreadable},
		{"one finding", "#/$defs/shown", found},
		{"no such finding", "#/$defs/shown", absent},
		{"no finding without a result", "#/$defs/shown", unknown},
		{"catalogue", "#/$defs/catalogue", ListRules(builtin(t))},
	}
	for _, test := range tests {
		if err := CheckSchema(t, test.ref, test.value); err != nil {
			t.Errorf("%s: %v", test.name, err)
		}
	}
	for _, bad := range []string{`{}`, `{"on":"table"}`, `{"on":"page","page":0}`, `{"on":"page","extra":1}`, `{"on":"element","struct_path":"/Document"}`} {
		var value any
		if err := json.Unmarshal([]byte(bad), &value); err != nil {
			t.Fatal(err)
		}
		if schema.check("#/$defs/location", value) == nil {
			t.Errorf("schema accepts location %s", bad)
		}
	}
}

// What the engine only counted is in every number of the report. No limit shows it,
// so no format says that one would.
func TestDroppedFindings(t *testing.T) {
	const id = "note-id"
	r := result(t, id, rule.OutcomeFail, rule.Counts{Failed: 900}, slices.Concat(several(rule.OutcomeFail, 3), several(rule.OutcomeUndecided, 2))...)
	r.Drop(rule.OutcomeFail, 897)
	r.Drop(rule.OutcomeUndecided, 50)
	const allKept = "  All findings that uacheck keeps: uacheck check -limit 0 a.pdf\n"
	for _, tt := range []struct {
		limit     int
		truncated map[rule.Outcome]int
		text      []string
		notice    string
	}{
		{0, map[rule.Outcome]int{"fail": 897, "undecided": 50},
			[]string{": 900 items [note-id]", "    - and 897 more\n", ": 52 findings [note-id]", "    - and 50 more\n",
				"Shortened report: 947 findings not shown. It cannot serve as a baseline. uacheck keeps only the first findings of a rule; 947 of these are only counted.\n"},
			"Shortened log: 947 findings not listed (897 fail, 50 undecided). uacheck keeps only the first findings of a rule; 947 of these are only counted."},
		{1, map[rule.Outcome]int{"fail": 899, "undecided": 51},
			[]string{"    - and 899 more\n", ": 52 findings [note-id]", "    - and 51 more\n", "950 findings not shown.", "; 947 of these are only counted.\n", allKept},
			"Shortened log: 950 findings not listed (899 fail, 51 undecided). uacheck keeps only the first findings of a rule; 947 of these are only counted. Without -limit the others are listed."},
	} {
		f := build(t, "a.pdf", Options{Limit: tt.limit, Rules: true}, r)
		if err := CheckSchema(t, "#", f); err != nil {
			t.Error(err)
		}
		if f.UsableAsBaseline || !maps.Equal(f.FindingsTruncated[id], tt.truncated) {
			t.Errorf("limit %d: baseline %v, truncated %v", tt.limit, f.UsableAsBaseline, f.FindingsTruncated)
		}
		i := slices.IndexFunc(f.Rules, func(r RuleResult) bool { return r.RuleID == id })
		if f.Verdict != rule.VerdictFail || f.Summary.Conformance.Items.Failed != 900 || f.Rules[i].Open != 52 {
			t.Errorf("limit %d: verdict %s, %+v, %+v", tt.limit, f.Verdict, f.Summary.Conformance, f.Rules[i])
		}
		output := text(t, f)
		for _, want := range tt.text {
			if !strings.Contains(output, want) {
				t.Errorf("limit %d: no %q in\n%s", tt.limit, want, output)
			}
		}
		if offers := strings.Contains(output, "-limit 0"); offers != (tt.limit > 0) {
			t.Errorf("limit %d: offers -limit 0: %v", tt.limit, offers)
		}
		_, run := writeSARIF(t, 1, f)
		if got := run.notifications()[0]; got != "warning | findings-not-listed | "+tt.notice {
			t.Errorf("limit %d: SARIF says %q", tt.limit, got)
		}
		// A dropped finding can have the same start, also when no listed one has it.
		for _, start := range []string{f.Findings[0].ID[:11], "00000000000"} {
			for _, ruleID := range []string{"", id} {
				var wrong *WrongRequest
				if _, err := f.Show(start, ruleID); !errors.As(err, &wrong) || !strings.Contains(wrong.Problem, "give the whole ID") || len(wrong.Findings) != strings.Count(start, f.Findings[0].ID[:11]) {
					t.Errorf("%s of %q: %v", start, ruleID, err)
				}
			}
			if absent, err := f.Show("00000000000", "text-contrast"); err != nil || absent.Found {
				t.Errorf("a rule without dropped findings: %+v, %v", absent, err)
			}
		}
		if shown, err := f.Show(f.Findings[0].ID, ""); err != nil || !shown.Found {
			t.Errorf("the whole ID: %+v, %v", shown, err)
		}
		for ruleID, cut := range map[string]bool{"": true, id: true, "text-contrast": false} {
			absent, err := f.Show("000000000000", ruleID)
			if err != nil {
				t.Fatal(err)
			}
			if absent.Found || strings.HasSuffix(absent.Message, ruleIsCut) != cut {
				t.Errorf("%q: %s", ruleID, absent.Message)
			}
		}
	}
}

// A broken rule can lack the findings of an outcome that it dropped. The report still
// names the rule in that section.
func TestOnlyDroppedFindings(t *testing.T) {
	r := result(t, "note-id", rule.OutcomeFail, rule.Counts{Failed: 9}, finding(rule.OutcomeError, "rule-stopped", "The rule stopped.", rule.DocumentTarget()))
	r.Drop(rule.OutcomeFail, 9)
	want := []string{"  Note has an ID (ISO 14289-1:2014 7.9): 9 items [note-id]", "    - 9 not shown", "    Fix: Give each Note element a unique ID entry."}
	if got := ruleBlocks(t, text(t, build(t, "a.pdf", Options{}, r)))[failedTitle]["note-id"]; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestShowTruncatedMCIDs(t *testing.T) {
	ids := make([]int, rule.MaxMCIDs)
	for i := range ids {
		ids[i] = i
	}
	for _, truncated := range []bool{false, true} {
		results := []rule.Result{result(t, "figure-alternative-text", rule.OutcomeFail, rule.Counts{Failed: 1},
			finding(rule.OutcomeFail, "missing", "Figure has no alternative text.", place{On: rule.OnElement, Page: 1, MCIDs: ids, MCIDsTruncated: truncated}))}
		file := build(t, "broken.pdf", Options{Rules: true}, results...)
		if got := encode(t, file); strings.Contains(got, `"mcids`) || !file.UsableAsBaseline {
			t.Errorf("truncated %v: report %s", truncated, got)
		}
		shown, err := file.Show(file.Findings[0].ID, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(encode(t, shown), `"mcids_truncated":true`); got != truncated {
			t.Errorf("truncated %v: JSON says %v", truncated, got)
		}
		if err := CheckSchema(t, "#/$defs/shown", shown); err != nil {
			t.Error(err)
		}
		var b strings.Builder
		if err := shown.WriteText(&b); err != nil {
			t.Fatal(err)
		}
		line := " 98 99\n"
		if truncated {
			line = " 98 99 (only the first 100 are listed)\n"
		}
		if !strings.Contains(b.String(), "marked content 0 1 ") || !strings.Contains(b.String(), line) {
			t.Errorf("truncated %v: text %s", truncated, b.String())
		}
	}
}

// Every answer about a finding names the file and its verdict.
func TestSchemaRequiresFileOfShownFinding(t *testing.T) {
	schema := readSchema(t)
	for _, tt := range []struct {
		name, answer string
		valid        bool
	}{
		{"complete", `{"schema_version":"uacheck-finding-1","input":{"path":"a.pdf"},"verdict":"fail","id":"0","found":false}`, true},
		{"no input", `{"schema_version":"uacheck-finding-1","verdict":"fail","id":"0","found":false}`, false},
		{"no path", `{"schema_version":"uacheck-finding-1","input":{},"verdict":"fail","id":"0","found":false}`, false},
		{"no verdict", `{"schema_version":"uacheck-finding-1","input":{"path":"a.pdf"},"id":"0","found":false}`, false},
	} {
		var value any
		if err := json.Unmarshal([]byte(tt.answer), &value); err != nil {
			t.Fatal(err)
		}
		if err := schema.check("#/$defs/shown", value); (err == nil) != tt.valid {
			t.Errorf("%s: valid=%v, got error %v", tt.name, tt.valid, err)
		}
	}
}

func TestSchemaBoundsMCIDList(t *testing.T) {
	schema := readSchema(t)
	for n, valid := range map[int]bool{rule.MaxMCIDs: true, rule.MaxMCIDs + 1: false} {
		mcids := make([]any, n)
		for i := range mcids {
			mcids[i] = float64(i)
		}
		err := schema.check("#/$defs/location", map[string]any{"on": "element", "mcids": mcids})
		if (err == nil) != valid {
			t.Errorf("%d identifiers: valid=%v, got error %v", n, valid, err)
		}
	}
}

// A rule with two clauses cites both in every format.
func TestSecondClause(t *testing.T) {
	const id, both = "text-maps-to-unicode", "ISO 14289-1:2014 7.21.7 and 7.2"
	f := build(t, "a.pdf", Options{}, result(t, id, rule.OutcomeFail, rule.Counts{Failed: 1},
		finding(rule.OutcomeFail, "code-without-unicode", "Clause 7.2: A code has no character.", place{On: rule.OnFont, Page: 1, Font: "Sample"})))
	if got := f.Guidance[id]; got.Clause != both || !slices.Equal(got.Conditions, []string{"10-001", "17-003", "31-027"}) {
		t.Errorf("%+v", got)
	}
	shown, err := f.Show(f.Findings[0].ID, "")
	if err != nil {
		t.Fatal(err)
	}
	var sarif, show bytes.Buffer
	log := NewSARIF(&sarif, "0.0.0-test", builtin(t))
	if err := errors.Join(log.Add(f), log.Close(1, true, false)); err != nil {
		t.Fatal(err)
	}
	if err := shown.WriteText(&show); err != nil {
		t.Fatal(err)
	}
	for format, got := range map[string]string{"json": encode(t, f), "text": text(t, f), "show": show.String(), "sarif": sarif.String()} {
		if !strings.Contains(got, both) {
			t.Errorf("%s does not cite both clauses: %s", format, got)
		}
	}
}

func TestReportSaturatesAtMaxInt(t *testing.T) {
	r1 := result(t, "note-id", rule.OutcomeFail, rule.Counts{Passed: math.MaxInt - 2, Failed: math.MaxInt - 2},
		finding(rule.OutcomeFail, "missing-id", "Missing ID 1.", place{On: rule.OnElement, Page: 1, StructPath: "/Note[1]"}),
		finding(rule.OutcomeFail, "missing-id", "Missing ID 2.", place{On: rule.OnElement, Page: 2, StructPath: "/Note[2]"}),
		finding(rule.OutcomeUndecided, "incomplete", "Incomplete 1.", place{On: rule.OnElement, Page: 3, StructPath: "/Note[3]"}),
		finding(rule.OutcomeUndecided, "incomplete", "Incomplete 2.", place{On: rule.OnElement, Page: 4, StructPath: "/Note[4]"}),
	)
	r1.Drop(rule.OutcomeFail, math.MaxInt-1)
	r1.Drop(rule.OutcomeUndecided, math.MaxInt-1)

	r2 := result(t, "document-marked-tagged", rule.OutcomeFail, rule.Counts{Passed: 10, Failed: 10},
		finding(rule.OutcomeFail, "not-tagged", "Not tagged.", rule.DocumentTarget()),
	)
	r2.Drop(rule.OutcomeFail, 10)

	f := build(t, "saturated.pdf", Options{Limit: 1, Rules: true}, r1, r2)
	if f.Summary.Conformance.Items.Failed != math.MaxInt {
		t.Fatalf("Summary.Conformance.Items.Failed = %d, want math.MaxInt", f.Summary.Conformance.Items.Failed)
	}
	if f.Summary.Conformance.Items.Passed != math.MaxInt {
		t.Fatalf("Summary.Conformance.Items.Passed = %d, want math.MaxInt", f.Summary.Conformance.Items.Passed)
	}
	idx := slices.IndexFunc(f.Rules, func(rr RuleResult) bool { return rr.RuleID == "note-id" })
	if f.Rules[idx].Open != math.MaxInt {
		t.Fatalf("note-id Open = %d, want math.MaxInt", f.Rules[idx].Open)
	}
	if f.FindingsTruncated["note-id"][rule.OutcomeFail] != math.MaxInt {
		t.Fatalf("FindingsTruncated[note-id][fail] = %d, want math.MaxInt", f.FindingsTruncated["note-id"][rule.OutcomeFail])
	}
	if f.FindingsTruncated["note-id"][rule.OutcomeUndecided] != math.MaxInt {
		t.Fatalf("FindingsTruncated[note-id][undecided] = %d, want math.MaxInt", f.FindingsTruncated["note-id"][rule.OutcomeUndecided])
	}
	if f.hiddenFindings() != math.MaxInt || f.dropped != math.MaxInt {
		t.Fatalf("hidden=%d dropped=%d, want math.MaxInt", f.hiddenFindings(), f.dropped)
	}
	out := text(t, f)
	if strings.Contains(out, "-922337203685477") {
		t.Fatalf("negative overflow in text output:\n%s", out)
	}
	var sarif bytes.Buffer
	log := NewSARIF(&sarif, "0.0.0-test", builtin(t))
	if err := errors.Join(log.Add(f), log.Add(f), log.Close(2, true, false)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sarif.String(), "-922337203685477") {
		t.Fatalf("negative overflow in SARIF output:\n%s", sarif.String())
	}
}
