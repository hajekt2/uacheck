package report

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/rule"
)

// sarifStart is what comes before the first result. SARIF 2.1.0 (OASIS, errata
// 01) lets the members of an object come in any order, so the results go first
// and what is only known at the end follows them.
const sarifStart = `{"version":"2.1.0",` + // First, as 3.13.2 recommends.
	`"$schema":"https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json",` +
	`"runs":[{"results":[`

type object = map[string]any

// SARIF writes one SARIF 2.1.0 log with one run. It writes the results of a file
// as soon as it gets the file and keeps no report.
type SARIF struct {
	w         io.Writer
	version   string
	catalogue *rule.Catalogue

	started, results bool
	rules            []object // In the order in which results first name them.
	named            map[string]namedRule
	artifacts        []json.RawMessage
	files            []object // Notifications about files.
	directories      []directoryNotice
	hidden           map[rule.Outcome]int
	dropped          int // Of the hidden findings, those that no -limit can show.
	notChecked       []rule.Condition
	asked            int // Files with general questions for a person.
}

// namedRule is a rule that a result has named.
type namedRule struct {
	index    int // In tool.driver.rules.
	category rule.Category
}

type directoryNotice struct {
	path         string
	notification object
}

// NewSARIF returns a writer for one run. Nothing is written before the first
// call of Add or Close.
func NewSARIF(w io.Writer, toolVersion string, catalogue *rule.Catalogue) *SARIF {
	return &SARIF{w: w, version: toolVersion, catalogue: catalogue,
		rules: []object{}, named: map[string]namedRule{},
		artifacts: []json.RawMessage{}, hidden: map[rule.Outcome]int{}}
}

// sarifKind is what an outcome of a finding is in SARIF. Only kind fail may have
// a level other than none (3.27.10). Advice is never at level error. The prefix
// keeps the message clear for a viewer that ignores kind.
func sarifKind(outcome rule.Outcome, category rule.Category) (kind, level, prefix string, ok bool) {
	conformance := category == rule.Conformance
	switch {
	case outcome == rule.OutcomeFail && conformance:
		return "fail", "error", "", true
	case outcome == rule.OutcomeFail:
		return "fail", "warning", "Advice: ", true
	case outcome == rule.OutcomeWarn && conformance:
		return "fail", "warning", "Warning: ", true
	case outcome == rule.OutcomeWarn:
		return "fail", "note", "Advice: ", true
	case outcome == rule.OutcomeUndecided:
		return "open", "none", "Could not be decided: ", true
	case outcome == rule.OutcomeError:
		return "open", "none", "Could not be decided, the check stopped with an error: ", true
	case outcome == rule.OutcomeReview:
		return "review", "none", "Question for a person: ", true
	}
	return "", "", "", false
}

// Add writes the results of one file.
func (s *SARIF) Add(f File) error {
	uri := sarifURI(f.Input.Path)
	// Without a URI the index alone leads to the artifact (3.4.2), and nothing
	// leads to a file.
	at := object{"index": len(s.artifacts)}
	if uri != "" {
		at["uri"] = uri
	}
	var out bytes.Buffer
	for _, finding := range f.Findings {
		named, err := s.rule(finding.RuleID)
		if err != nil {
			return err
		}
		kind, level, prefix, ok := sarifKind(finding.Outcome, named.category)
		if !ok {
			return fmt.Errorf("report: no SARIF kind for outcome %q", finding.Outcome)
		}
		l := finding.Location
		message := prefix + finding.Message
		// An unknown place has nothing to add but its reason, in properties.
		if l.On != rule.OnUnknown || l.Page > 0 {
			message += " Place: " + Describe(l) + "."
		}
		if f.Verdict == VerdictError {
			message = "Could not be decided, the file was not checked: " + finding.Message
			s.files = append(s.files, object{
				"descriptor": object{"id": "file-not-checked"}, "level": "error",
				"message":        sarifText("Not checked: " + f.Input.Path + ": " + finding.Message),
				"locations":      []object{physical(at)},
				"associatedRule": object{"id": finding.RuleID, "index": named.index},
				"properties":     object{"cause": finding.Code},
			})
		}
		if uri == "" {
			message += " File: " + f.Input.Path
		}
		location := physical(at)
		if l.StructPath != "" {
			location["logicalLocations"] = []object{{
				"name": l.StructPath[strings.LastIndex(l.StructPath, "/")+1:], "fullyQualifiedName": l.StructPath, "kind": "element",
			}}
		}
		properties := object{"code": finding.Code, "location": l}
		if l.Page > 0 {
			properties["page"] = l.Page
		}
		if finding.IDMayMove {
			properties["idMayMove"] = true
		}
		if err := s.result(&out, object{
			"ruleId": finding.RuleID, "ruleIndex": named.index, "kind": kind, "level": level,
			"message": sarifText(message), "locations": []object{location},
			"partialFingerprints": object{"uacheckFindingId/v1": finding.ID},
			"properties":          properties,
		}); err != nil {
			return err
		}
	}
	if err := s.artifact(uri, f); err != nil {
		return err
	}
	for _, byOutcome := range f.FindingsTruncated {
		for outcome, n := range byOutcome {
			s.hidden[outcome] = satAdd(s.hidden[outcome], n)
		}
	}
	s.dropped = satAdd(s.dropped, f.dropped)
	if len(f.Ask) > 0 {
		s.asked++
	}
	if len(f.NotChecked) > len(s.notChecked) {
		s.notChecked = f.NotChecked
	}
	return s.write(out.Bytes())
}

// result appends one result to out, with the comma that separates it from the
// one before.
func (s *SARIF) result(out *bytes.Buffer, result object) error {
	if s.results {
		out.WriteByte(',')
	}
	s.results = true
	if err := WriteJSON(out, result); err != nil {
		return err
	}
	out.Truncate(out.Len() - 1) // The log is one line.
	return nil
}

func (s *SARIF) artifact(uri string, f File) error {
	properties := object{"verdict": f.Verdict, "summary": f.Summary}
	if f.Input.Pages > 0 {
		properties["pages"] = f.Input.Pages
	}
	if f.Input.PDFVersion != "" {
		properties["pdfVersion"] = f.Input.PDFVersion
	}
	if f.Input.ClaimsPDFUAPart != nil {
		properties["claimsPdfuaPart"] = *f.Input.ClaimsPDFUAPart
	}
	if len(f.FindingsTruncated) > 0 {
		properties["findingsTruncated"] = f.FindingsTruncated
	}
	if len(f.Rules) > 0 {
		properties["rules"] = f.Rules
	}
	// Not results: on a list of alerts nobody could ever close them.
	if len(f.Ask) > 0 {
		properties["ask"] = f.Ask
	}
	location := object{"uri": uri}
	if uri == "" {
		location = object{"index": len(s.artifacts), "description": sarifText(f.Input.Path)}
	}
	artifact := object{"location": location, "roles": []string{"analysisTarget"}, "properties": properties}
	if f.Input.SHA256 != "" {
		artifact["hashes"] = object{"sha-256": f.Input.SHA256}
	}
	data, err := json.Marshal(artifact)
	s.artifacts = append(s.artifacts, data)
	return err
}

// rule returns what a result needs to know of a rule, and adds the rule to
// tool.driver.rules when it is named for the first time.
func (s *SARIF) rule(id string) (namedRule, error) {
	if named, ok := s.named[id]; ok {
		return named, nil
	}
	def, ok := s.catalogue.Lookup(id)
	switch {
	case ok:
	case id == fileReadable.ID:
		def = fileReadable
	case id == checkFinished.ID:
		def = checkFinished
	default:
		return namedRule{}, fmt.Errorf("report: unknown rule %q", id)
	}
	about := guidance(def)
	properties := object{"tags": []rule.Category{def.Category}}
	if about.Clause != "" {
		properties["clause"] = about.Clause
	}
	if len(about.Conditions) > 0 {
		properties["conditions"] = about.Conditions
	}
	s.named[id] = namedRule{len(s.rules), def.Category}
	s.rules = append(s.rules, object{
		"id": id, "shortDescription": sarifText(def.Title), "fullDescription": sarifText(def.Description),
		"help": sarifText(def.Remediation), "properties": properties,
	})
	return s.named[id], nil
}

// UnreadableDirectory records a directory whose files are missing in the run.
func (s *SARIF) UnreadableDirectory(path, problem string) {
	s.directory(path, "directory-not-read", "error", "Directory could not be read, its files were not checked: "+path+": "+problem)
}

// LinkNotFollowed records a link to a directory. It is no error: the run does
// not count it, and an error notification would say that the run failed.
func (s *SARIF) LinkNotFollowed(path string) {
	s.directory(path, "link-not-followed", "warning", "Link to a directory, not followed: "+path)
}

func (s *SARIF) directory(path, id, level, message string) {
	n := object{"descriptor": object{"id": id}, "level": level, "message": sarifText(message)}
	if uri := sarifURI(path); uri != "" {
		n["locations"] = []object{physical(object{"uri": uri})}
	}
	s.directories = append(s.directories, directoryNotice{path, n})
}

// Close writes the rest of the log. successful says whether uacheck did its
// work, not whether the files are good. interrupted means that files can be
// missing.
func (s *SARIF) Close(exitCode int, successful, interrupted bool) error {
	notifications := slices.Clone(s.files)
	// The walk meets directories in the order of the file system.
	slices.SortFunc(s.directories, func(a, b directoryNotice) int { return cmp.Compare(a.path, b.path) })
	for _, d := range s.directories {
		notifications = append(notifications, d.notification)
	}
	notice := func(id, level, message string, properties object) {
		n := object{"descriptor": object{"id": id}, "level": level, "message": sarifText(message)}
		if properties != nil {
			n["properties"] = properties
		}
		notifications = append(notifications, n)
	}
	if interrupted {
		notice("run-interrupted", "error", "The run was interrupted and is not complete.", nil)
	}
	total, parts := 0, []string{}
	for _, outcome := range []rule.Outcome{rule.OutcomeFail, rule.OutcomeWarn, rule.OutcomeUndecided, rule.OutcomeError, rule.OutcomeReview} {
		if n := s.hidden[outcome]; n > 0 {
			total = satAdd(total, n)
			parts = append(parts, fmt.Sprintf("%d %s", n, outcome))
		}
	}
	if total > 0 {
		because, rest := " because of -limit", " Without -limit all are listed."
		if s.dropped > 0 {
			because, rest = "", onlyCounted(s.dropped)
			if total > s.dropped {
				rest += " Without -limit the others are listed."
			}
		}
		notice("findings-not-listed", "warning", fmt.Sprintf("Shortened log: %s not listed%s (%s).%s",
			plural(total, "finding"), because, strings.Join(parts, ", "), rest), nil)
	}
	if n := len(s.notChecked); n > 0 {
		notice("conditions-not-checked", "warning", notChecked(n), object{"notChecked": s.notChecked})
	}
	if s.asked > 0 {
		have := "have"
		if s.asked == 1 {
			have = "has"
		}
		notice("questions-for-a-person", "note", fmt.Sprintf("%s %s general questions for a person about the whole document. These are not results; see artifacts[].properties.ask.",
			plural(s.asked, "file"), have), nil)
	}
	if notifications == nil {
		notifications = []object{}
	}
	var out bytes.Buffer
	if err := WriteJSON(&out, object{
		"artifacts": s.artifacts,
		"tool":      object{"driver": object{"name": "uacheck", "version": s.version, "rules": s.rules}},
		"invocations": []object{{
			"executionSuccessful": successful, "exitCode": exitCode, "toolExecutionNotifications": notifications,
		}},
		"properties": object{"profile": "ua1"},
	}); err != nil {
		return err
	}
	// The object goes on where the results end.
	rest := bytes.TrimPrefix(out.Bytes(), []byte("{"))
	rest = bytes.TrimSuffix(rest, []byte("\n"))
	return s.write([]byte("],"), rest, []byte("]}\n"))
}

func (s *SARIF) write(parts ...[]byte) error {
	if !s.started {
		parts = append([][]byte{[]byte(sarifStart)}, parts...)
		s.started = true
	}
	_, err := s.w.Write(bytes.Join(parts, nil))
	return err
}

func physical(artifactLocation object) object {
	return object{"physicalLocation": object{"artifactLocation": artifactLocation}}
}

// linkEnd is what closes the text of a link, with the backslashes before it.
var linkEnd = regexp.MustCompile(`\\*\]\(`)

// sarifText is a plain text message. Braces are doubled (3.11.5), and a bracket
// that would make a link of document text or a file name is escaped (3.11.6).
func sarifText(s string) object {
	s = strings.NewReplacer("{", "{{", "}", "}}").Replace(Printable(s))
	s = linkEnd.ReplaceAllStringFunc(s, func(end string) string {
		// The backslashes are escaped first, or one of them would take the
		// escape of the bracket.
		backslashes := end[:len(end)-len("](")]
		return backslashes + backslashes + `\](`
	})
	return object{"text": s}
}

// sarifURI writes a path as a URI reference (3.4.3, 3.10). Every byte that a
// path segment may not hold is percent-encoded, so a name that is not UTF-8 keeps
// its bytes. A relative path stays relative to the working directory. It is empty
// for a path that has no URI which surely names the same file.
func sarifURI(path string) string {
	path, ok := resolveDotDot(path)
	if !ok {
		return ""
	}
	var segments []string
	for segment := range strings.SplitSeq(filepath.ToSlash(path), "/") {
		if segment != "" && segment != "." {
			// A colon in the first segment would read as a scheme.
			segments = append(segments, strings.ReplaceAll(url.PathEscape(segment), ":", "%3A"))
		}
	}
	joined := strings.Join(segments, "/")
	switch {
	case filepath.IsAbs(path):
		return "file:///" + joined
	case joined == "":
		return "./"
	}
	return joined
}

// resolveDotDot resolves a path up to its last ".." on disk, because only the
// file system can say where ".." leads after a link, and a reader of a URI takes
// it as text (3.10.2). What follows keeps its names. A relative path stays
// relative when that leads below the working directory, and becomes absolute
// otherwise. It reports false for a path that cannot be resolved.
func resolveDotDot(path string) (string, bool) {
	parts := strings.Split(filepath.ToSlash(path), "/")
	last := -1
	for i, part := range parts {
		if part == ".." {
			last = i
		}
	}
	if last < 0 {
		return path, true
	}
	prefix, wd := strings.Join(parts[:last+1], "/"), ""
	if !filepath.IsAbs(path) {
		var err error
		if wd, err = os.Getwd(); err == nil {
			wd, err = filepath.EvalSymlinks(wd) // It can be named through a link.
		}
		if err != nil {
			return "", false
		}
		prefix = wd + "/" + prefix // filepath.Join would drop ".." as text.
	}
	real, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		return "", false
	}
	// No ".." is left in what follows, so it can be joined as text.
	resolved := filepath.Join(real, filepath.Join(parts[last+1:]...))
	if wd != "" { // Set only for a relative path.
		if below, err := filepath.Rel(wd, resolved); err == nil && filepath.IsLocal(below) {
			return below, true
		}
	}
	return resolved, true
}
