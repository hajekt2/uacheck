package report

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/rule"
)

// WriteText writes the report for a person to read.
func (f File) WriteText(w io.Writer) error {
	var p page
	p.line("%s", f.headline())
	if facts := f.Input.describe(); facts != "" {
		p.line("%s", facts)
	}
	for s, title := range sectionTitles {
		f.writeSection(&p, section(s), title)
	}
	if f.Verdict == VerdictError {
		return p.writeTo(w)
	}
	if len(f.Rules) > 0 {
		p.line("")
		p.line("ALL RULES")
		for _, r := range f.Rules {
			p.line("  %-14s %s%s", r.Outcome, r.RuleID, r.items())
		}
	}
	p.line("")
	if n := len(f.NotChecked); n > 0 {
		p.line("%s", notChecked(n))
	}
	if n := f.hiddenFindings(); n > 0 {
		p.line("Shortened report: %s not shown. It cannot serve as a baseline.%s", plural(n, "finding"), onlyCounted(f.dropped))
	}
	p.line("Summary: conformance rules: %s; quality rules: %s.", f.Summary.Conformance.Rules, f.Summary.Quality.Rules)
	f.writeNext(&p)
	return p.writeTo(w)
}

// onlyCounted goes after the number of findings left out. n of them no -limit shows.
func onlyCounted(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" uacheck keeps only the first findings of a rule; %d of these are only counted.", n)
}

// writeNext gives the commands that lead on from the first finding.
func (f File) writeNext(p *page) {
	if len(f.Findings) == 0 {
		return
	}
	p.line("")
	p.line("NEXT")
	p.line("  One finding with its evidence%s %s", f.command("show"), f.Findings[0].ID)
	p.line("  What its rule means: uacheck explain %s", f.Findings[0].RuleID)
	if len(f.Findings) > 1 {
		p.line("  Any other finding: the same two commands, with the ID in brackets after it and the rule in brackets above it.")
	}
	if f.hiddenFindings() > f.dropped { // -limit left out some.
		all := "All findings"
		if f.dropped > 0 {
			all = "All findings that uacheck keeps"
		}
		p.line("  %s%s", all, f.command("check", "-limit 0"))
	}
}

// command ends a line with a command about the file that can be pasted into a
// shell. It starts with the colon, or with a note about the shell before it.
func (f File) command(name string, flags ...string) string {
	if f.opts.NoText {
		flags = append(flags, "-no-text")
	}
	flags = append(flags, f.opts.Flags)
	if name == "check" {
		flags = append(flags, f.opts.CheckFlags)
	}
	path, anyShell := shellPath(f.Input.Path)
	label := ": "
	if !anyShell {
		label = " (paste into bash or zsh): "
	}
	flags = slices.DeleteFunc(flags, func(flag string) bool { return flag == "" })
	return label + strings.Join(slices.Concat([]string{"uacheck", name}, flags, []string{path}), " ")
}

// shellPath writes a path so that it can be pasted into a shell. Characters that
// cannot be shown, and bytes that are not UTF-8, are written as in $'\012'. Only
// shells such as bash and zsh know that, so anyShell is false then.
func shellPath(path string) (quoted string, anyShell bool) {
	if strings.HasPrefix(path, "-") {
		path = "./" + path // Not a flag.
	}
	special := func(r rune) bool {
		letter := r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r))
		return !letter && !strings.ContainsRune("/._-+,:@%", r)
	}
	if path != "" && !strings.ContainsFunc(path, special) {
		return path, true
	}
	var b strings.Builder
	b.WriteByte('\'')
	anyShell = true
	for len(path) > 0 {
		r, size := utf8.DecodeRuneInString(path)
		switch {
		case r == '\'':
			b.WriteString(`'\''`)
		case unicode.IsPrint(r) && (r != utf8.RuneError || size > 1):
			b.WriteRune(r)
		default:
			anyShell = false
			b.WriteString("'$'")
			for _, c := range []byte(path[:size]) {
				fmt.Fprintf(&b, `\%03o`, c)
			}
			b.WriteString("''")
		}
		path = path[size:]
	}
	b.WriteByte('\'')
	return b.String(), anyShell
}

func (f File) hiddenFindings() int {
	sum := 0
	for _, g := range f.groups {
		sum = satAdd(sum, g.hidden)
	}
	return sum
}

// headline is the path and the verdict in plain words.
func (f File) headline() string {
	c := f.Summary.Conformance.Rules
	var text string
	switch f.Verdict {
	case rule.VerdictFail:
		text = fmt.Sprintf("FAIL - %s failed", plural(c.Fail, "conformance rule"))
		if n := c.open(); n > 0 {
			text += fmt.Sprintf(", %d could not decide everything", n)
		}
	case rule.VerdictIncomplete:
		text = fmt.Sprintf("INCOMPLETE - no failure found, but %s could not decide everything", plural(c.open(), "conformance rule"))
	case rule.VerdictNoFailuresFound:
		text = "NO FAILURES FOUND"
		if n := f.questionCount(); n > 0 {
			text += fmt.Sprintf(" - a person still has to answer %s", plural(n, "question"))
		}
	default:
		text = "NOT CHECKED"
		for _, finding := range f.Findings {
			text += " - " + finding.Message
		}
	}
	advice := 0 // A failed conformance rule can give advice too.
	for _, g := range f.groups {
		if g.section == sectionAdvice {
			advice++
		}
	}
	if advice > 0 {
		text += fmt.Sprintf("; advice from %s", plural(advice, "rule"))
	}
	return f.Input.Path + ": " + text
}

func (f File) questionCount() int {
	n := len(f.Ask)
	for _, g := range f.groups {
		if g.section == sectionQuestions {
			n = satAdd(n, satAdd(len(g.shown), g.hidden))
		}
	}
	return n
}

func (i FileFacts) describe() string {
	var facts []string
	if i.PDFVersion != "" {
		facts = append(facts, "PDF "+i.PDFVersion)
	}
	if i.Pages > 0 {
		facts = append(facts, plural(i.Pages, "page"))
	}
	if i.ClaimsPDFUAPart != nil {
		facts = append(facts, fmt.Sprintf("says it follows PDF/UA-%d", *i.ClaimsPDFUAPart))
	}
	return strings.Join(facts, ", ")
}

// writeSection names every rule with findings in the section, also those whose
// findings are all left out.
func (f File) writeSection(p *page, s section, title string) {
	general := s == sectionQuestions && len(f.Ask) > 0
	if !general && !slices.ContainsFunc(f.groups, func(g group) bool { return g.section == s }) {
		return
	}
	p.line("")
	p.line("%s", title)
	for _, g := range f.groups {
		if g.section == s {
			p.group(f.Guidance[g.ruleID], f.counts[g.ruleID], g, f.Verdict == VerdictError)
		}
	}
	if general {
		for _, q := range f.Ask {
			p.line("  - %s (%s)", q.Question, plural(q.Items, "item"))
		}
	}
}

// head is the title of the rule with its clause.
func (g Guidance) head() string {
	if g.Clause == "" {
		return g.Title
	}
	return g.Title + " (" + g.Clause + ")"
}

func findingLine(f rule.Finding) string {
	id := f.ID
	if f.IDMayMove && f.Location.On != rule.OnUnknown { // There the line says it already.
		id += ", may name another element after an edit"
	}
	return fmt.Sprintf("%s: %s [%s]", Describe(f.Location), f.Message, id)
}

// group writes what one rule says in one section. Without a result of any rule,
// the finding is a problem to fix although it is in the section of open ones.
func (p *page) group(about Guidance, counts rule.Counts, g group, noResult bool) {
	p.line("  %s: %s [%s]", about.head(), g.amount(about.Category, counts), g.ruleID)
	for _, finding := range g.shown {
		p.line("    - %s", findingLine(finding))
	}
	switch {
	case g.hidden > 0 && len(g.shown) > 0:
		p.line("    - and %d more", g.hidden)
	case g.hidden > 0:
		p.line("    - %d not shown", g.hidden)
	}
	if g.section == sectionFailed || g.section == sectionAdvice || noResult {
		p.line("    Fix: %s", about.Remediation)
	}
}

// amount is the number of items the rule counted for the section. What it could
// not decide or asks has no such count, so there it is the number of findings.
func (g group) amount(category rule.Category, c rule.Counts) string {
	switch {
	case g.section == sectionFailed:
		return plural(c.Failed, "item")
	case g.section == sectionAdvice && category == rule.Conformance:
		return plural(c.Warned, "item")
	case g.section == sectionAdvice:
		return plural(satAdd(c.Warned, c.Failed), "item")
	case g.section == sectionQuestions:
		return plural(satAdd(len(g.shown), g.hidden), "question")
	}
	return plural(satAdd(len(g.shown), g.hidden), "finding")
}

// Describe writes a location for a person to read. It can hold text from the document.
func Describe(l rule.Location) string {
	var parts []string
	switch l.On {
	case rule.OnDocument:
		parts = append(parts, "whole document")
	case rule.OnUnknown:
		parts = append(parts, "place not known ("+l.Why+")")
	case rule.OnAnnotation:
		parts = append(parts, "annotation")
	case rule.OnFont:
		parts = append(parts, strings.TrimSpace("font "+l.Font))
	}
	if l.Page > 0 {
		parts = append(parts, fmt.Sprintf("page %d", l.Page))
	}
	if l.StructPath != "" {
		parts = append(parts, l.StructPath)
	}
	if l.ElementID != "" {
		parts = append(parts, "ID "+l.ElementID)
	}
	if l.Text != "" {
		parts = append(parts, `text "`+l.Text+`"`)
	}
	if l.Under != "" {
		parts = append(parts, `under "`+l.Under+`"`)
	}
	if len(parts) == 0 {
		return string(l.On)
	}
	return strings.Join(parts, ", ")
}

// sectionTitles are in the order of the sections.
var sectionTitles = []string{
	sectionFailed: "FAILED", sectionOpen: "COULD NOT DECIDE", sectionAdvice: "ADVICE (does not change the result)", sectionQuestions: "QUESTIONS FOR A PERSON",
}

// items goes after the outcome or the name of the rule.
func (r RuleResult) items() string {
	if r.Counts == (rule.Counts{}) {
		return ""
	}
	return fmt.Sprintf(" (%d passed, %d warned, %d failed)", r.Counts.Passed, r.Counts.Warned, r.Counts.Failed)
}

func (c RuleCounts) String() string {
	var parts []string
	for _, part := range []struct {
		n    int
		text string
	}{
		{c.Fail, "failed"},
		{c.Warn, "with warnings only"},
		{c.PartlyUndecided, "of these also partly undecided"},
		{c.Undecided, "undecided"},
		{c.Error, "stopped by an error"},
		{c.Pass, "found nothing wrong"},
		{c.NotApplicable, "did not apply"},
	} {
		if part.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", part.n, part.text))
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

func notChecked(n int) string {
	return fmt.Sprintf("Not checked: %d of the %d conditions that software can decide have no rule yet.", n, rule.MachineConditionCount())
}

// Directory adds up the reports of many files.
type Directory struct {
	// Interrupted means that files can be missing.
	Interrupted bool

	files, fail, incomplete, noFailures, unchecked int
	notChecked, unreadableDirectories              int
	example                                        *File // The first by path that needs attention.
}

// WriteFile writes one line about a file and counts it. With attention the file can
// be the example in the totals although it has no failure.
func (d *Directory) WriteFile(w io.Writer, f File, attention bool) error {
	d.files++
	switch f.Verdict {
	case rule.VerdictFail:
		d.fail++
	case rule.VerdictIncomplete:
		d.incomplete++
	case rule.VerdictNoFailuresFound:
		d.noFailures++
	default:
		d.unchecked++
	}
	d.notChecked = max(d.notChecked, len(f.NotChecked))
	if (attention || f.Verdict != rule.VerdictNoFailuresFound) && (d.example == nil || f.Input.Path < d.example.Input.Path) {
		d.example = &File{Input: f.Input, opts: f.opts} // Without its findings, to save memory.
	}
	line := f.headline()
	if f.dropped > 0 {
		line += "; only counted, even with -limit 0: " + plural(f.dropped, "finding")
	}
	var p page
	p.line("%s", line)
	return p.writeTo(w)
}

// AddUnreadableDirectory counts a directory whose files are missing in the total.
func (d *Directory) AddUnreadableDirectory() { d.unreadableDirectories++ }

// WriteTotals writes the lines after the last file.
func (d *Directory) WriteTotals(w io.Writer) error {
	var p page
	if d.files > 0 {
		p.line("")
	}
	if d.notChecked > 0 {
		p.line("%s", notChecked(d.notChecked))
	}
	if d.example != nil {
		p.line("More about one file%s", d.example.command("check"))
	}
	missing := ""
	switch n := d.unreadableDirectories; {
	case n == 1:
		missing = " 1 directory could not be read, its files are not counted."
	case n > 1:
		missing = fmt.Sprintf(" %d directories could not be read, their files are not counted.", n)
	}
	if d.Interrupted {
		missing += " The run was interrupted and is not complete."
	}
	p.line("%s: %d failed, %d incomplete, %d with no failures found, %d not checked.%s",
		plural(d.files, "file"), d.fail, d.incomplete, d.noFailures, d.unchecked, missing)
	return p.writeTo(w)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// page collects lines. Every line is made safe as a whole, so no text from a
// document or file name can break out of it or send commands to the terminal.
type page struct{ text strings.Builder }

func (p *page) line(format string, args ...any) {
	p.text.WriteString(Printable(fmt.Sprintf(format, args...)))
	p.text.WriteByte('\n')
}

func (p *page) writeTo(w io.Writer) error {
	_, err := io.WriteString(w, p.text.String())
	return err
}

// Printable makes text from a document, a file name or a report safe for a terminal. It
// writes control and invisible characters as escapes such as \n, \x1b and \u202e, and
// invalid UTF-8 as U+FFFD.
func Printable(s string) string {
	var b strings.Builder
	for _, r := range s { // An invalid byte arrives as U+FFFD.
		switch {
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case unicode.Is(unicode.Zs, r): // Such as a no-break space.
			b.WriteByte(' ')
		default:
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		}
	}
	return b.String()
}
