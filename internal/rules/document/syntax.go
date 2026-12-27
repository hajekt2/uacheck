package document

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

const syntaxID = "pdf-syntax"

// Syntax is a quality rule. It warns about PDF syntax (ISO 32000-1, clauses 7 and
// 8) that a reader has to guess about or skip: in the cross-reference data and
// trailers, the page tree, the objects of the structure tree, bookmarks and
// destinations, and the content of pages and of the form XObjects they paint.
//
// What a reader limit or an object that cannot be read keeps from being checked is
// undecided. How structure elements and marked content refer to each other is left
// to the rules about those links. No finding carries text of the file.
//
// The counts are of checked units: the file structure, the structure objects, and
// each page or painted form.
func Syntax(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	if err := ctx.Err(); err != nil {
		return rule.Result{}, err
	}
	s := &syntaxReport{units: map[string]rule.Outcome{}, found: map[syntaxKey]int{}}
	if doc == nil || doc.PDF == nil {
		s.add(rule.OutcomeUndecided, "document-unavailable", 0, "file")
		return s.result(), nil
	}
	for _, check := range []func(context.Context, *facts.Document) error{s.file, s.pageTree, s.structure, s.content} {
		if err := check(ctx, doc); err != nil {
			return rule.Result{}, err
		}
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
	}
	return s.result(), nil
}

var syntaxMessages = map[string]string{
	"document-unavailable":    "uacheck had no document to read, so it did not check the syntax of the file.",
	"xref-repaired":           "The cross-reference table is not where the file says it is, so it was only found by searching for it.",
	"xref-chain-incomplete":   "The chain of cross-reference sections cannot be followed from the end of the file. The offset after startxref, the %%EOF marker at the end or a Prev or XRefStm entry is wrong.",
	"xref-entry-mismatch":     "An entry of the cross-reference data does not point to the object that it names.",
	"xref-subsection-invalid": "A subsection of the cross-reference table does not have the entries that its first line announces, or that line is malformed.",
	"xref-entry-outside-size": "The cross-reference data has an entry for an object number that the Size of its trailer excludes, so a reader can treat the object as missing.",
	"xref-unverified":         "uacheck could not compare all of the cross-reference data with the objects of the file, so it did not check all of it.",
	"object-syntax-replaced":  "The file has a malformed value that could only be read by replacing it.",
	"trailer-duplicate-key":   "A trailer or cross-reference stream dictionary repeats an entry that reading the cross-reference data depends on, so readers can follow different data.",
	"trailer-unreadable":      "uacheck could not read a trailer of the file, so it did not check it.",

	"page-tree-incomplete": "The page tree is wrong: an entry is missing, repeated or of the wrong type, or a count does not match the pages. Readers can show different pages.",
	"page-tree-unreadable": "uacheck could not read a part of the page tree, so it did not check all of it.",

	"structure-syntax-error": "An object of the structure tree, the bookmarks or the destinations is malformed.",
	"object-syntax-error":    "An object of the file is malformed.",
	"structure-limit":        "The structure tree, bookmarks and destinations are larger or deeper than uacheck reads, so it did not check all of them.",
	"structure-unreadable":   "uacheck could not read a part of the structure tree, the bookmarks or the destinations, so it did not check all of them.",

	"object-syntax-invalid":       "An object that the content uses is not valid PDF syntax.",
	"object-type-invalid":         "An object that the content uses has the wrong type.",
	"duplicate-key":               "A dictionary that the content uses has an entry twice, so readers can take different values.",
	"reference-cycle":             "An object that the content uses refers to itself.",
	"content-operator-unknown":    "The content has an operator that PDF does not define, outside a compatibility section.",
	"content-operands-invalid":    "An operator in the content has the wrong number or type of operands, or operands have no operator.",
	"content-token-malformed":     "The content has a malformed number, string, name, array or dictionary.",
	"content-truncated":           "The content ends in the middle of a value.",
	"graphics-state-unbalanced":   "The q and Q operators of the content do not balance.",
	"text-object-unbalanced":      "The BT and ET operators of the content do not form text objects.",
	"text-outside-text-object":    "The content shows text outside a text object.",
	"marked-content-unbalanced":   "The marked-content operators do not balance, or cross a text object.",
	"marked-content-invalid":      "A marked-content sequence has properties or an MCID that cannot be used.",
	"compatibility-unbalanced":    "The BX and EX operators of the content do not balance.",
	"inline-image-invalid":        "An inline image in the content is malformed.",
	"xobject-invalid":             "The content paints an XObject that is not there or has no valid subtype.",
	"form-xobject-recursion":      "A form XObject paints itself.",
	"page-resources-cycle":        "The chain of parents of a page, searched for its resources, is a loop.",
	"content-limit":               "The content is larger or deeper than uacheck reads, so it did not check all of it.",
	"content-unsupported":         "The content has an inline image or XObject of a kind whose extent or content uacheck cannot verify, so it did not check all of it.",
	"content-stream-unreadable":   "uacheck could not read a content stream, so it did not check it.",
	"content-object-unresolved":   "uacheck could not resolve an object that the content uses, so it did not check all of the content.",
	"content-syntax-unrecognised": "uacheck stopped reading the content at a place that it cannot classify, so it did not check all of it.",
}

type syntaxKey struct {
	code string
	page int
}

type syntaxReport struct {
	findings []rule.Finding
	found    map[syntaxKey]int
	// units has the worst outcome of each checked unit. The pass outcome stands for
	// a unit without a finding.
	units map[string]rule.Outcome
}

func (s *syntaxReport) unit(name string) {
	if _, known := s.units[name]; !known {
		s.units[name] = rule.OutcomePass
	}
}

// add keeps one finding for each code and page, page zero for the document, and
// counts the occurrences.
func (s *syntaxReport) add(outcome rule.Outcome, code string, page int, unit string) *rule.Finding {
	if s.units[unit] != rule.OutcomeWarn {
		s.units[unit] = outcome
	}
	key := syntaxKey{code, page}
	if i, ok := s.found[key]; ok {
		f := &s.findings[i]
		f.Facts["occurrences"] = f.Facts["occurrences"].(int) + 1
		return f
	}
	target := rule.DocumentTarget()
	if page > 0 {
		target = rule.PageTarget(page)
	}
	s.found[key] = len(s.findings)
	s.findings = append(s.findings, rule.Finding{
		RuleID: syntaxID, Outcome: outcome, Code: code, Message: syntaxMessages[code],
		Facts: map[string]any{"occurrences": 1}, Target: target,
	})
	return &s.findings[len(s.findings)-1]
}

func (s *syntaxReport) result() rule.Result {
	r := rule.Result{RuleID: syntaxID, Outcome: rule.OutcomePass, Findings: s.findings}
	for _, outcome := range s.units {
		switch outcome {
		case rule.OutcomePass:
			r.Counts.Passed++
		case rule.OutcomeWarn:
			r.Counts.Warned++
		}
	}
	switch {
	case r.Counts.Warned > 0:
		r.Outcome = rule.OutcomeWarn
	case len(r.Findings) > 0:
		r.Outcome = rule.OutcomeUndecided
	}
	return r
}

// Reasons of the cross-reference proof that show the data to be wrong. Its other
// reasons can also mean that the proof does not cover the file.
var xrefMistakes = map[string]string{
	"xref_object_header_mismatch":            "xref-entry-mismatch",
	"xref_object_stream_header_mismatch":     "xref-entry-mismatch",
	"xref_object_stream_membership_mismatch": "xref-entry-mismatch",
	"xref_object_stream_missing":             "xref-entry-mismatch",
	"xref_subsection_invalid":                "xref-subsection-invalid",
	"xref_entry_outside_size":                "xref-entry-outside-size",
}

func (s *syntaxReport) file(ctx context.Context, doc *facts.Document) error {
	const unit = "file"
	s.unit(unit)
	observed := doc.PDF.Facts
	recovery := observed.Recovery
	if recovery.RepairOffset != 0 {
		s.add(rule.OutcomeWarn, "xref-repaired", 0, unit)
	}
	if recovery.DiscardRecords > 0 || recovery.SaturatedSources > 0 || recovery.SaturatedTrailerKeys > 0 {
		s.add(rule.OutcomeWarn, "object-syntax-replaced", 0, unit)
	}
	reason := observed.RevisionChainReason
	switch {
	case !observed.XRefChainComplete && !observed.XRefChainLimited:
		s.add(rule.OutcomeWarn, "xref-chain-incomplete", 0, unit)
	case xrefMistakes[reason] != "":
		s.add(rule.OutcomeWarn, xrefMistakes[reason], 0, unit)
	// A table that had to be searched for is already reported.
	case recovery.RepairOffset == 0 && (!observed.XRefEntriesVerified || observed.XRefChainLimited):
		f := s.add(rule.OutcomeUndecided, "xref-unverified", 0, unit)
		switch {
		case observed.XRefChainLimited:
			f.Facts["problem"] = "reader-limit"
		// Other errors have spaces, and can quote the file.
		case reason != "" && strings.Trim(reason, "abcdefghijklmnopqrstuvwxyz_") == "":
			f.Facts["problem"] = strings.ReplaceAll(reason, "_", "-")
		}
	}
	trailers, err := doc.PDF.SyntaxTrailers(ctx)
	if err != nil {
		if stop := ctx.Err(); stop != nil {
			return stop
		}
		s.add(rule.OutcomeUndecided, "trailer-unreadable", 0, unit)
		return nil
	}
	for _, trailer := range trailers {
		if pdf.RepeatsXRefChainKey(trailer) {
			s.add(rule.OutcomeWarn, "trailer-duplicate-key", 0, unit)
		}
	}
	return nil
}

func (s *syntaxReport) pageTree(ctx context.Context, doc *facts.Document) error {
	why, err := doc.PageTreeProblem(ctx)
	if err != nil || why == "" {
		return err
	}
	outcome, code := rule.OutcomeWarn, "page-tree-incomplete"
	if why == facts.WhyUnreadable || why == facts.WhyMissing {
		outcome, code = rule.OutcomeUndecided, "page-tree-unreadable"
	}
	s.add(outcome, code, 0, "file").Facts["problem"] = why
	return nil
}

// syntaxProblem is what a diagnostic of the reader means for this rule.
type syntaxProblem struct {
	outcome rule.Outcome
	code    string
}

// structureProblems classifies the diagnostics of the structure read. A code that
// is not here keeps its part of the structure from being checked. An empty code is
// no matter of syntax: a text string that cannot be decoded is a matter of its
// encoding, and the others are about how objects refer to each other, which other
// rules judge.
var structureProblems = map[string]syntaxProblem{
	"source_syntax_invalid":       {rule.OutcomeWarn, "structure-syntax-error"},
	"wrong_type":                  {rule.OutcomeWarn, "structure-syntax-error"},
	"duplicate_keys":              {rule.OutcomeWarn, "structure-syntax-error"},
	"reference_cycle":             {rule.OutcomeWarn, "structure-syntax-error"},
	"cycle":                       {rule.OutcomeWarn, "structure-syntax-error"},
	"unexpected_child_type":       {rule.OutcomeWarn, "structure-syntax-error"},
	"number_tree_odd_nums":        {rule.OutcomeWarn, "structure-syntax-error"},
	"number_tree_duplicate_key":   {rule.OutcomeWarn, "structure-syntax-error"},
	"number_tree_key_order":       {rule.OutcomeWarn, "structure-syntax-error"},
	"number_tree_limits_type":     {rule.OutcomeWarn, "structure-syntax-error"},
	"node_limit":                  {rule.OutcomeUndecided, "structure-limit"},
	"work_limit":                  {rule.OutcomeUndecided, "structure-limit"},
	"depth_limit":                 {rule.OutcomeUndecided, "structure-limit"},
	"byte_limit":                  {rule.OutcomeUndecided, "structure-limit"},
	"text_string_invalid":         {},
	"parent_mismatch":             {},
	"parent_identity_unavailable": {},
	"shared_node":                 {},
	"role_map_cycle":              {},
	"outline_prev_mismatch":       {},
	"outline_last_mismatch":       {},
}

func (s *syntaxReport) structure(ctx context.Context, doc *facts.Document) error {
	const unit = "structure"
	structure, err := doc.PDF.StructureSyntax(ctx)
	if err != nil {
		return err
	}
	if state := structure.Root.State; state != "absent" && state != "null" {
		s.unit(unit)
	}
	streams := attributeStreams(structure)
	for _, d := range structure.Diagnostics {
		if d.Code == "wrong_type" && streams[d.Path] {
			continue
		}
		problem, known := structureProblems[d.Code]
		switch {
		case !known:
			problem.outcome, problem.code = rule.OutcomeUndecided, "structure-unreadable"
		case problem.code == "":
			continue
		// The read also looks through the catalog and the other objects that are not
		// part of the structure.
		case problem.outcome == rule.OutcomeWarn && (d.Path == "catalog" || strings.HasPrefix(d.Path, "objects/")):
			problem.code = "object-syntax-error"
		}
		f := s.add(problem.outcome, problem.code, 0, unit)
		kind := strings.ReplaceAll(d.Code, "_", "-")
		kinds, _ := f.Facts["problems"].([]string)
		if i, found := slices.BinarySearch(kinds, kind); !found {
			f.Facts["problems"] = slices.Insert(kinds, i, kind)
		}
		if _, ok := f.Facts["object"]; !ok && d.Ref != nil && d.Ref.Object > 0 {
			f.Facts["object"] = objectText(*d.Ref)
		}
	}
	return nil
}

// attributeStreams has the paths of the attribute objects that are streams, and of
// the revision numbers that follow them. An attribute object may be a stream (ISO
// 32000-1, 14.7.5), but the reader expects a dictionary, and then takes a number
// after it for another attribute object.
func attributeStreams(structure *pdf.StructureFacts) map[string]bool {
	paths := map[string]bool{}
	is := func(a pdf.StructureAttribute, kind string) bool {
		return a.Slot.Value != nil && a.Slot.Value.Kind == kind
	}
	note := func(attributes []pdf.StructureAttribute) {
		for _, a := range attributes {
			if is(a, "stream") {
				paths[a.Path] = true
			}
		}
	}
	for _, node := range structure.Nodes {
		if node.Attributes == nil {
			continue
		}
		direct := node.Attributes.Direct
		note(direct)
		// Only /A has revision numbers; the lists of the class map have none.
		for i := 1; i < len(direct); i++ {
			if is(direct[i-1], "stream") && is(direct[i], "integer") {
				paths[direct[i].Path] = true
			}
		}
		for _, class := range node.Attributes.Classes {
			note(class.Attributes)
		}
	}
	return paths
}

func objectText(ref pdf.Ref) string {
	return fmt.Sprintf("%d %d R", ref.Object, ref.Generation)
}

// contentProblems classifies the diagnostics of the content read, as
// structureProblems does. A code that is not here is undecided, because the reader
// also passes on errors that it has no name for.
var contentProblems = map[string]syntaxProblem{
	"source_source_syntax_invalid": {rule.OutcomeWarn, "object-syntax-invalid"},
	"source_wrong_type":            {rule.OutcomeWarn, "object-type-invalid"},
	"source_duplicate_keys":        {rule.OutcomeWarn, "duplicate-key"},
	"source_reference_cycle":       {rule.OutcomeWarn, "reference-cycle"},
	"unknown_operator":             {rule.OutcomeWarn, "content-operator-unknown"},
	"operator_operands_invalid":    {rule.OutcomeWarn, "content-operands-invalid"},
	"trailing_operands":            {rule.OutcomeWarn, "content-operands-invalid"},
	"operand_invalid":              {rule.OutcomeWarn, "content-token-malformed"},
	"name_invalid":                 {rule.OutcomeWarn, "content-token-malformed"},
	"literal_invalid":              {rule.OutcomeWarn, "content-token-malformed"},
	"operator_name_invalid":        {rule.OutcomeWarn, "content-token-malformed"},
	"hex_invalid":                  {rule.OutcomeWarn, "content-token-malformed"},
	"dictionary_key_invalid":       {rule.OutcomeWarn, "content-token-malformed"},
	"duplicate_property_key":       {rule.OutcomeWarn, "content-token-malformed"},
	"operand_truncated":            {rule.OutcomeWarn, "content-truncated"},
	"literal_truncated":            {rule.OutcomeWarn, "content-truncated"},
	"hex_truncated":                {rule.OutcomeWarn, "content-truncated"},
	"array_truncated":              {rule.OutcomeWarn, "content-truncated"},
	"dictionary_truncated":         {rule.OutcomeWarn, "content-truncated"},
	"text_nested":                  {rule.OutcomeWarn, "text-object-unbalanced"},
	"text_underflow":               {rule.OutcomeWarn, "text-object-unbalanced"},
	"text_unclosed":                {rule.OutcomeWarn, "text-object-unbalanced"},
	"text_show_outside_object":     {rule.OutcomeWarn, "text-outside-text-object"},
	"marked_unclosed":              {rule.OutcomeWarn, "marked-content-unbalanced"},
	"marked_underflow":             {rule.OutcomeWarn, "marked-content-unbalanced"},
	"marked_text_crossing":         {rule.OutcomeWarn, "marked-content-unbalanced"},
	"marked_properties_invalid":    {rule.OutcomeWarn, "marked-content-invalid"},
	"mcid_invalid":                 {rule.OutcomeWarn, "marked-content-invalid"},
	"compatibility_unclosed":       {rule.OutcomeWarn, "compatibility-unbalanced"},
	"compatibility_underflow":      {rule.OutcomeWarn, "compatibility-unbalanced"},
	"inline_dictionary_invalid":    {rule.OutcomeWarn, "inline-image-invalid"},
	"inline_duplicate_key":         {rule.OutcomeWarn, "inline-image-invalid"},
	"inline_filter_invalid":        {rule.OutcomeWarn, "inline-image-invalid"},
	"inline_bpc_invalid":           {rule.OutcomeWarn, "inline-image-invalid"},
	"inline_hex_invalid":           {rule.OutcomeWarn, "inline-image-invalid"},
	"inline_ascii85_invalid":       {rule.OutcomeWarn, "inline-image-invalid"},
	"inline_data_truncated":        {rule.OutcomeWarn, "inline-image-invalid"},
	"xobject_unavailable":          {rule.OutcomeWarn, "xobject-invalid"},
	"xobject_subtype_invalid":      {rule.OutcomeWarn, "xobject-invalid"},
	"form_cycle":                   {rule.OutcomeWarn, "form-xobject-recursion"},
	"resource_parent_cycle":        {rule.OutcomeWarn, "page-resources-cycle"},
	"content_limit":                {rule.OutcomeUndecided, "content-limit"},
	"content_work_limit":           {rule.OutcomeUndecided, "content-limit"},
	"content_depth_limit":          {rule.OutcomeUndecided, "content-limit"},
	"content_byte_limit":           {rule.OutcomeUndecided, "content-limit"},
	"marked_depth_limit":           {rule.OutcomeUndecided, "content-limit"},
	"inline_decode_limit":          {rule.OutcomeUndecided, "content-limit"},
	"inline_byte_limit":            {rule.OutcomeUndecided, "content-limit"},
	// Valid images can end in ways that the reader does not follow.
	"inline_extent_unsupported":     {rule.OutcomeUndecided, "content-unsupported"},
	"inline_geometry_unsupported":   {rule.OutcomeUndecided, "content-unsupported"},
	"inline_end_invalid":            {rule.OutcomeUndecided, "content-unsupported"},
	"inline_data_separator_invalid": {rule.OutcomeUndecided, "content-unsupported"},
	"inline_duplicate_alias":        {rule.OutcomeUndecided, "content-unsupported"},
	"xobject_subtype_unsupported":   {rule.OutcomeUndecided, "content-unsupported"},
	"content_decode_unavailable":    {rule.OutcomeUndecided, "content-stream-unreadable"},
	"content_stream_unverified":     {rule.OutcomeUndecided, "content-stream-unreadable"},
	"contents_type_invalid":         {rule.OutcomeUndecided, "content-stream-unreadable"},
	"form_stream_missing":           {rule.OutcomeUndecided, "content-stream-unreadable"},
	"content_source_unavailable":    {rule.OutcomeUndecided, "content-stream-unreadable"},
	"page_source_unavailable":       {rule.OutcomeUndecided, "content-stream-unreadable"},
	// A reference to an undefined object is no error (ISO 32000-1, 7.3.10), but what
	// is behind a reference that the reader cannot resolve was not checked.
	"source_dangling_reference":            {rule.OutcomeUndecided, "content-object-unresolved"},
	"source_reference_identity_unverified": {rule.OutcomeUndecided, "content-object-unresolved"},
	"source_string_decryption_unavailable": {rule.OutcomeUndecided, "content-object-unresolved"},
}

// linkageDiagnostics are about how marked content and the structure tree refer to
// each other, which other rules judge.
var linkageDiagnostics = []string{"linkage_", "structure_", "parent_tree_", "mcid_unreferenced", "duplicate_mcid", "duplicate_struct_parents_context"}

func (s *syntaxReport) content(ctx context.Context, doc *facts.Document) error {
	content, err := doc.PDF.ContentSyntaxWithoutTrace(ctx, nil)
	if err != nil {
		return err
	}
	contexts := make(map[string]int, len(content.Contexts))
	for i := range content.Contexts {
		contexts[content.Contexts[i].Path] = i
		s.unit("content/" + strconv.Itoa(i))
	}
	// The unit of a path is the content around it.
	unitOf := func(path string) string {
		for at := path; at != ""; at = at[:max(strings.LastIndexByte(at, '/'), 0)] {
			if i, ok := contexts[at]; ok {
				return "content/" + strconv.Itoa(i)
			}
		}
		return "content"
	}
	limited := false
	for _, d := range content.Diagnostics {
		if slices.ContainsFunc(linkageDiagnostics, func(prefix string) bool { return strings.HasPrefix(d.Code, prefix) }) {
			continue
		}
		// The entries of a property list are free, unless its tag defines them. A
		// wrong MCID is reported for the sequence that has it.
		if d.Code == "source_wrong_type" && (d.Path == "content/properties/Type" || d.Path == "content/properties/Subtype" || d.Path == "content/properties/MCID") {
			continue
		}
		problem, known := contentProblems[d.Code]
		if !known {
			problem.outcome, problem.code = rule.OutcomeUndecided, "content-syntax-unrecognised"
		}
		// A value that could not be resolved proves nothing, nor does a name that is
		// not found without the resources.
		i, ok := contexts[d.Path]
		if d.Unresolved || ok && content.Contexts[i].Resources.State == "unverified" &&
			(problem.code == "xobject-invalid" || d.Code == "marked_properties_invalid") {
			problem.outcome, problem.code = rule.OutcomeUndecided, "content-object-unresolved"
		}
		limited = limited || problem.code == "content-limit"
		f := s.add(problem.outcome, problem.code, pageOfPath(d.Path), unitOf(d.Path))
		if at := d.Position; at != nil && at.Stream.Object > 0 {
			if _, ok := f.Facts["object"]; !ok {
				f.Facts["object"], f.Facts["offset"] = objectText(at.Stream), at.Offset
			}
		}
	}
	for i := range content.Contexts {
		c := &content.Contexts[i]
		if !c.SaveUnclosed && !c.RestoreUnmatched {
			continue
		}
		f := s.add(rule.OutcomeWarn, "graphics-state-unbalanced", pageOfPath(c.Path), "content/"+strconv.Itoa(i))
		if _, ok := f.Facts["object"]; !ok && c.Form != nil && c.Form.Object > 0 {
			f.Facts["object"] = objectText(*c.Form)
		}
	}
	if content.Stopped && !limited {
		s.add(rule.OutcomeUndecided, "content-limit", 0, "content")
	}
	return nil
}

// pageOfPath is the page number of a path of the reader, such as "pages/0/forms",
// or zero when the path is about no page.
func pageOfPath(path string) int {
	rest, ok := strings.CutPrefix(path, "pages/")
	if !ok {
		return 0
	}
	number, _, _ := strings.Cut(rest, "/")
	index, err := strconv.Atoi(number)
	if err != nil || index < 0 {
		return 0
	}
	return index + 1
}
