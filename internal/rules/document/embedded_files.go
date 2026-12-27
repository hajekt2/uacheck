package document

import (
	"context"
	"fmt"
	"maps"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// EmbeddedFileCarriesNames implements ISO 14289-1, 7.11 and 7.18.7 (Matterhorn
// 21-001 and 28-016): every file specification dictionary for an embedded file
// shall contain both an F file specification string and a UF Unicode text
// string (ISO 32000-1, 7.11.3 Table 44). Desc is recommended only and is not
// required for conformance; attachment contents are not inspected.
func EmbeddedFileCarriesNames(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	ef, err := doc.EmbeddedFiles(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := embeddedFilesOutcome{result: rule.Result{RuleID: "embedded-file-carries-names"}}

	for _, spec := range ef.Specs {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		embeddedFilesJudgeSpec(&out, spec)
	}
	for _, gap := range ef.Gaps {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		embeddedFilesReportGap(&out, gap)
	}
	return out.finish(), nil
}

type embeddedFilesOutcome struct {
	result rule.Result
}

func (o *embeddedFilesOutcome) pass() { o.result.Counts.Passed++ }

func (o *embeddedFilesOutcome) fail(target rule.Target, code, message string, observed map[string]any) {
	o.result.Counts.Failed++
	o.add(rule.OutcomeFail, target, code, message, observed)
}

func (o *embeddedFilesOutcome) undecided(target rule.Target, code, message string, observed map[string]any) {
	o.add(rule.OutcomeUndecided, target, code, message, observed)
}

func (o *embeddedFilesOutcome) add(outcome rule.Outcome, target rule.Target, code, message string, observed map[string]any) {
	o.result.Findings = append(o.result.Findings, rule.Finding{
		RuleID:  o.result.RuleID,
		Outcome: outcome,
		Code:    code,
		Message: message,
		Facts:   observed,
		Target:  target,
	})
}

func (o *embeddedFilesOutcome) finish() rule.Result {
	r := o.result
	switch {
	case r.Counts.Failed > 0:
		r.Outcome = rule.OutcomeFail
	case r.Counts.Warned > 0:
		r.Outcome = rule.OutcomeWarn
	case len(r.Findings) > 0:
		r.Outcome = rule.OutcomeUndecided
	case r.Counts.Passed > 0:
		r.Outcome = rule.OutcomePass
	default:
		r.Outcome = rule.OutcomeNotApplicable
	}
	return r
}

type nameCheckStatus int

const (
	nameOK nameCheckStatus = iota
	nameFail
	nameUndecided
)

type nameJudgment struct {
	status    nameCheckStatus
	code      string
	reason    string // short phrase used when both keys fail together
	message   string
	valueKind string
	isNull    bool
}

func embeddedFilesJudgeSpec(out *embeddedFilesOutcome, spec *facts.EmbeddedFileSpec) {
	subject, lower := embeddedFileSpecSubject(spec)
	baseFacts := embeddedFileSpecFacts(spec)

	if spec.EFUnknown && !spec.NamesChecked {
		embeddedFilesReportSpecEFUnknown(out, spec, subject, lower, baseFacts)
		return
	}

	fJudge := judgeFName(spec.F, subject, lower)
	ufJudge := judgeUFName(spec.UF, subject, lower)

	switch {
	case fJudge.status == nameOK && ufJudge.status == nameOK:
		if !spec.EFUnknown {
			out.pass()
		}
	case fJudge.status == nameFail && ufJudge.status == nameFail:
		observed := cloneFacts(baseFacts)
		observed["f_issue"] = fJudge.code
		observed["uf_issue"] = ufJudge.code
		if fJudge.valueKind != "" {
			observed["f_value_kind"] = fJudge.valueKind
		}
		if ufJudge.valueKind != "" {
			observed["uf_value_kind"] = ufJudge.valueKind
		}
		code, msg := combinedNameFailure(subject, fJudge, ufJudge)
		out.fail(spec, code, msg, observed)
	case fJudge.status == nameFail:
		observed := cloneFacts(baseFacts)
		observed["entry"] = "F"
		if fJudge.isNull {
			observed["null"] = true
		}
		if fJudge.valueKind != "" {
			observed["value_kind"] = fJudge.valueKind
		}
		out.fail(spec, fJudge.code, fJudge.message, observed)
		if ufJudge.status == nameUndecided {
			ufFacts := cloneFacts(baseFacts)
			ufFacts["entry"] = "UF"
			out.undecided(spec, ufJudge.code, ufJudge.message, ufFacts)
		}
	case ufJudge.status == nameFail:
		observed := cloneFacts(baseFacts)
		observed["entry"] = "UF"
		if ufJudge.isNull {
			observed["null"] = true
		}
		if ufJudge.valueKind != "" {
			observed["value_kind"] = ufJudge.valueKind
		}
		out.fail(spec, ufJudge.code, ufJudge.message, observed)
		if fJudge.status == nameUndecided {
			fFacts := cloneFacts(baseFacts)
			fFacts["entry"] = "F"
			out.undecided(spec, fJudge.code, fJudge.message, fFacts)
		}
	default:
		if fJudge.status == nameUndecided {
			fFacts := cloneFacts(baseFacts)
			fFacts["entry"] = "F"
			out.undecided(spec, fJudge.code, fJudge.message, fFacts)
		}
		if ufJudge.status == nameUndecided {
			ufFacts := cloneFacts(baseFacts)
			ufFacts["entry"] = "UF"
			out.undecided(spec, ufJudge.code, ufJudge.message, ufFacts)
		}
	}

	if spec.EFUnknown {
		embeddedFilesReportSpecEFUnknown(out, spec, subject, lower, baseFacts)
	}
	if spec.EFEntryDuplicate {
		efFacts := cloneFacts(baseFacts)
		efFacts["entry"] = "EF"
		out.undecided(spec, "ef-entry-duplicate-key", "The EF dictionary of "+lower+" contains a repeated file key whose dropped value could not be inspected.", efFacts)
	}
}

func judgeFName(name facts.EmbeddedFileName, subject, lower string) nameJudgment {
	switch name.State {
	case facts.EmbeddedFilePresent:
		if name.NonEmpty {
			return nameJudgment{status: nameOK}
		}
		return nameJudgment{
			status:  nameFail,
			code:    "f-empty",
			reason:  "an empty F entry",
			message: subject + " has an empty F entry. Set F to a non-empty file specification string, or attach the file again with a tool that writes both F and UF.",
		}
	case facts.EmbeddedFileAbsent:
		return nameJudgment{
			status:  nameFail,
			code:    "f-missing",
			reason:  "no F entry",
			message: subject + " has no F entry. Add a non-empty file specification string for F, or attach the file again with a tool that writes both F and UF.",
		}
	case facts.EmbeddedFileNull:
		return nameJudgment{
			status:  nameFail,
			code:    "f-null",
			reason:  "a null F entry",
			isNull:  true,
			message: subject + " has a null F entry, which is treated as absent. Replace F with a non-empty file specification string, or attach the file again with a tool that writes both F and UF.",
		}
	default:
		switch name.Why {
		case facts.WhyWrongType:
			return nameJudgment{
				status:    nameFail,
				code:      "f-wrong-type",
				reason:    "an F entry that is not a string",
				valueKind: name.ValueKind,
				message:   subject + " has an F entry that is not a string. Replace F with a non-empty file specification string, or attach the file again with a tool that writes both F and UF.",
			}
		case facts.WhyDuplicateKey:
			return nameJudgment{
				status:  nameUndecided,
				code:    "f-duplicate-key",
				message: subject + " contains more than one F entry, so uacheck cannot determine which F value a reader uses. Keep a single non-empty F string entry.",
			}
		case facts.WhyMissing:
			return nameJudgment{
				status:  nameUndecided,
				code:    "f-unresolved",
				message: "The F entry of " + lower + " refers to a missing object, so uacheck could not verify whether it is a non-empty file name.",
			}
		default:
			return nameJudgment{
				status:  nameUndecided,
				code:    "f-unreadable",
				message: "The F entry of " + lower + " could not be read, so uacheck could not verify whether it is a non-empty file name.",
			}
		}
	}
}

func judgeUFName(name facts.EmbeddedFileName, subject, lower string) nameJudgment {
	switch name.State {
	case facts.EmbeddedFilePresent:
		if name.NonEmpty {
			return nameJudgment{status: nameOK}
		}
		return nameJudgment{
			status:  nameFail,
			code:    "uf-empty",
			reason:  "an empty UF entry",
			message: subject + " has an empty UF entry. Set UF to a non-empty Unicode text string, or attach the file again with a tool that writes both F and UF.",
		}
	case facts.EmbeddedFileAbsent:
		return nameJudgment{
			status:  nameFail,
			code:    "uf-missing",
			reason:  "no UF entry",
			message: subject + " has no UF entry. Add a non-empty Unicode text string for UF, or attach the file again with a tool that writes both F and UF.",
		}
	case facts.EmbeddedFileNull:
		return nameJudgment{
			status:  nameFail,
			code:    "uf-null",
			reason:  "a null UF entry",
			isNull:  true,
			message: subject + " has a null UF entry, which is treated as absent. Replace UF with a non-empty Unicode text string, or attach the file again with a tool that writes both F and UF.",
		}
	default:
		switch name.Why {
		case facts.WhyWrongType:
			return nameJudgment{
				status:    nameFail,
				code:      "uf-wrong-type",
				reason:    "a UF entry that is not a text string",
				valueKind: name.ValueKind,
				message:   subject + " has a UF entry that is not a text string. Replace UF with a non-empty Unicode text string, or attach the file again with a tool that writes both F and UF.",
			}
		case facts.WhyDuplicateKey:
			return nameJudgment{
				status:  nameUndecided,
				code:    "uf-duplicate-key",
				message: subject + " contains more than one UF entry, so uacheck cannot determine which UF value a reader uses. Keep a single non-empty UF Unicode text string entry.",
			}
		case facts.WhyMissing:
			return nameJudgment{
				status:  nameUndecided,
				code:    "uf-unresolved",
				message: "The UF entry of " + lower + " refers to a missing object, so uacheck could not verify whether it is a non-empty Unicode file name.",
			}
		case facts.WhyBadText:
			return nameJudgment{
				status:  nameUndecided,
				code:    "uf-undecodable",
				message: "The UF entry of " + lower + " is not a valid PDF text string, so uacheck could not verify whether it is non-empty.",
			}
		case facts.WhyEmbeddedFileNameLimit:
			return nameJudgment{
				status:  nameUndecided,
				code:    "uf-name-read-limit",
				message: "The UF entry of " + lower + " exceeds uacheck's cumulative UF byte limit, so uacheck skipped decoding it.",
			}
		default:
			return nameJudgment{
				status:  nameUndecided,
				code:    "uf-unreadable",
				message: "The UF entry of " + lower + " could not be read, so uacheck could not verify whether it is a non-empty Unicode file name.",
			}
		}
	}
}

func combinedNameFailure(subject string, fJudge, ufJudge nameJudgment) (code, message string) {
	const repair = " Give it both a non-empty F file specification string and a non-empty UF Unicode text string, or attach the file again with a tool that writes both entries."
	switch {
	case fJudge.code == "f-missing" && ufJudge.code == "uf-missing":
		return "file-names-missing", subject + " has neither an F nor a UF entry." + repair
	case fJudge.code == "f-null" && ufJudge.code == "uf-null":
		return "file-names-null", subject + " has null F and UF entries, which are treated as absent." + repair
	case fJudge.code == "f-empty" && ufJudge.code == "uf-empty":
		return "file-names-empty", subject + " has empty F and UF entries." + repair
	default:
		return "file-names-invalid", subject + " has " + fJudge.reason + " and " + ufJudge.reason + "." + repair
	}
}

func embeddedFilesReportSpecEFUnknown(out *embeddedFilesOutcome, spec *facts.EmbeddedFileSpec, subject, lower string, baseFacts map[string]any) {
	if spec.TypeUnknown {
		observed := cloneFacts(baseFacts)
		observed["entry"] = "Type"
		switch spec.TypeWhy {
		case facts.WhyWrongType:
			observed["value_kind"] = spec.TypeValueKind
			out.undecided(spec, "filespec-type-wrong-type", "A dictionary with an EF entry has a Type entry that is not a name, so uacheck could not determine whether it is an embedded file specification.", observed)
		case facts.WhyDuplicateKey:
			out.undecided(spec, "filespec-type-duplicate-key", "A dictionary with an EF entry contains more than one Type entry, so uacheck could not determine whether it is an embedded file specification.", observed)
		case facts.WhyMissing:
			out.undecided(spec, "filespec-type-unresolved", "A dictionary with an EF entry has a Type entry referring to a missing object, so uacheck could not determine whether it is an embedded file specification.", observed)
		default:
			out.undecided(spec, "filespec-type-unreadable", "A dictionary with an EF entry has an unreadable Type entry, so uacheck could not determine whether it is an embedded file specification.", observed)
		}
		return
	}

	observed := cloneFacts(baseFacts)
	observed["entry"] = "EF"
	switch spec.EFState {
	case facts.EmbeddedFileAbsent:
		out.undecided(spec, "ef-missing", subject+" omits the EF dictionary expected for an entry in the EmbeddedFiles name tree, so uacheck could not verify whether it embeds a file.", observed)
	case facts.EmbeddedFileNull:
		observed["null"] = true
		out.undecided(spec, "ef-null", subject+" has a null EF entry in the EmbeddedFiles name tree, so uacheck could not verify whether it embeds a file.", observed)
	case facts.EmbeddedFilePresent:
		switch spec.EFWhy {
		case facts.WhyEmbeddedFileNoStream:
			out.undecided(spec, "ef-no-stream", subject+" has an EF dictionary with no embedded file stream, so uacheck could not verify whether it embeds a file.", observed)
		case facts.WhyEmbeddedFileStreamWrongType:
			out.undecided(spec, "ef-stream-wrong-type", "The EF dictionary of "+lower+" references a stream whose Type is not EmbeddedFile, so uacheck could not verify whether it embeds a file.", observed)
		case facts.WhyEmbeddedFileStreamTypeWrongType:
			if spec.EFValueKind != "" {
				observed["value_kind"] = spec.EFValueKind
			}
			out.undecided(spec, "ef-stream-type-wrong-type", "The EF dictionary of "+lower+" references a stream whose Type entry is not a name, so uacheck could not verify whether it is an embedded file stream.", observed)
		case facts.WhyEmbeddedFileStreamTypeDuplicateKey:
			out.undecided(spec, "ef-stream-type-duplicate-key", "The EF dictionary of "+lower+" references a stream with more than one Type entry, so uacheck could not verify whether it is an embedded file stream.", observed)
		case facts.WhyEmbeddedFileStreamTypeUnresolved:
			out.undecided(spec, "ef-stream-type-unresolved", "The EF dictionary of "+lower+" references a stream whose Type entry refers to a missing object, so uacheck could not verify whether it is an embedded file stream.", observed)
		case facts.WhyEmbeddedFileStreamTypeUnreadable:
			out.undecided(spec, "ef-stream-type-unreadable", "The EF dictionary of "+lower+" references a stream whose Type entry could not be read, so uacheck could not verify whether it is an embedded file stream.", observed)
		case facts.WhyEmbeddedFileDictTypeWrongType:
			if spec.EFValueKind != "" {
				observed["value_kind"] = spec.EFValueKind
			}
			out.undecided(spec, "ef-dict-type-wrong-type", "The EF dictionary of "+lower+" has a Type entry that is not a name, so uacheck could not verify whether it is an embedded file dictionary.", observed)
		case facts.WhyEmbeddedFileDictTypeDuplicateKey:
			out.undecided(spec, "ef-dict-type-duplicate-key", "The EF dictionary of "+lower+" contains more than one Type entry, so uacheck could not verify whether it is an embedded file dictionary.", observed)
		case facts.WhyEmbeddedFileDictTypeUnresolved:
			out.undecided(spec, "ef-dict-type-unresolved", "The EF dictionary of "+lower+" has a Type entry referring to a missing object, so uacheck could not verify whether it is an embedded file dictionary.", observed)
		case facts.WhyEmbeddedFileDictTypeUnreadable:
			out.undecided(spec, "ef-dict-type-unreadable", "The EF dictionary of "+lower+" has an unreadable Type entry, so uacheck could not verify whether it is an embedded file dictionary.", observed)
		case facts.WhyEmbeddedFileUntypedAmbiguous:
			out.undecided(spec, "untyped-ef-ambiguous", "An untyped dictionary contains an EF dictionary referencing an untyped stream without other file specification entries, so uacheck could not determine whether it is an embedded file specification.", observed)
		case facts.WhyEmbeddedFileContextConflict:
			out.undecided(spec, "ef-context-conflict", "A dictionary carries contradictory embedded-file context or Type evidence, so uacheck could not determine whether embedded file name requirements apply.", observed)
		case facts.WhyWrongType:
			observed["value_kind"] = spec.EFValueKind
			out.undecided(spec, "ef-entry-wrong-type", "The EF dictionary of "+lower+" has a file entry that is not a stream, so uacheck could not verify whether it embeds a file.", observed)
		case facts.WhyDuplicateKey:
			out.undecided(spec, "ef-entry-duplicate-key", "The EF dictionary of "+lower+" contains a repeated file key, so uacheck could not verify its embedded file stream.", observed)
		case facts.WhyMissing:
			out.undecided(spec, "ef-entry-unresolved", "The EF dictionary of "+lower+" refers to a missing object, so uacheck could not verify whether it embeds a file.", observed)
		default:
			out.undecided(spec, "ef-entry-unreadable", "The EF dictionary of "+lower+" has an unreadable file entry, so uacheck could not verify whether it embeds a file.", observed)
		}
	default:
		switch spec.EFWhy {
		case facts.WhyWrongType:
			observed["value_kind"] = spec.EFValueKind
			out.undecided(spec, "ef-wrong-type", "The EF entry of "+lower+" is not a dictionary, so uacheck could not verify whether it embeds a file.", observed)
		case facts.WhyDuplicateKey:
			out.undecided(spec, "ef-duplicate-key", subject+" contains more than one EF entry, so uacheck cannot determine which EF dictionary a reader uses.", observed)
		case facts.WhyMissing:
			out.undecided(spec, "ef-unresolved", "The EF entry of "+lower+" refers to a missing object, so uacheck could not verify whether it embeds a file.", observed)
		default:
			out.undecided(spec, "ef-unreadable", "The EF entry of "+lower+" could not be read, so uacheck could not verify whether it embeds a file.", observed)
		}
	}
}

func embeddedFilesReportGap(out *embeddedFilesOutcome, gap facts.EmbeddedFileGap) {
	observed := map[string]any{"scope": string(gap.Scope)}
	if gap.Page > 0 {
		observed["page"] = gap.Page
	}
	if gap.Slot >= 0 {
		observed["slot_index"] = gap.Slot
	}
	if gap.ValueKind != "" {
		observed["value_kind"] = gap.ValueKind
	}
	if gap.Count > 1 {
		observed["count"] = gap.Count
	}
	if gap.State == facts.EmbeddedFileNull {
		observed["null"] = true
	}

	switch gap.Scope {
	case facts.GapCatalog:
		reportGapByWhy(out, gap, "catalog", "The document catalog", "", "", "a dictionary", "inspect the document for embedded files", observed)
	case facts.GapNames:
		reportGapByWhy(out, gap, "names", "The catalog Names entry", "The document catalog", "Names", "a dictionary", "check the EmbeddedFiles name tree", observed)
	case facts.GapEmbeddedFiles:
		reportGapByWhy(out, gap, "embedded-files", "The Names EmbeddedFiles entry", "The catalog Names dictionary", "EmbeddedFiles", "a dictionary", "check the EmbeddedFiles name tree", observed)
	case facts.GapTreeNode:
		out.undecided(gap, "tree-node-empty", "A child node of the EmbeddedFiles name tree has neither Kids nor Names, so uacheck could not verify whether embedded files were omitted.", observed)
	case facts.GapTreeKids:
		if gap.State == facts.EmbeddedFileNull {
			out.undecided(gap, "tree-kids-null", "A node of the EmbeddedFiles name tree has a null Kids entry, so uacheck could not read its child nodes.", observed)
			return
		}
		reportGapByWhy(out, gap, "tree-kids", "A Kids entry in the EmbeddedFiles name tree", "An EmbeddedFiles name tree node", "Kids", "an array", "walk the EmbeddedFiles name tree", observed)
	case facts.GapTreeNames:
		switch {
		case gap.Why == facts.WhyEmbeddedFileNamesMalformed:
			out.undecided(gap, "tree-names-malformed", "A Names array in the EmbeddedFiles name tree has an odd number of entries instead of name-value pairs, so uacheck could not verify every entry.", observed)
		case gap.State == facts.EmbeddedFileNull:
			out.undecided(gap, "tree-names-null", "A node of the EmbeddedFiles name tree has a null Names entry, so uacheck could not read its embedded file entries.", observed)
		default:
			reportGapByWhy(out, gap, "tree-names", "A Names entry in the EmbeddedFiles name tree", "An EmbeddedFiles name tree node", "Names", "an array", "read the EmbeddedFiles name tree", observed)
		}
	case facts.GapTreeKid:
		switch {
		case gap.Why == facts.WhyEmbeddedFileTreeDepth:
			out.undecided(gap, "tree-depth-limit", "The EmbeddedFiles name tree exceeds uacheck's nesting depth limit, so uacheck did not inspect deeper nodes.", observed)
		case gap.State == facts.EmbeddedFileNull:
			out.undecided(gap, "tree-kid-null", "A Kids entry in the EmbeddedFiles name tree is null or undefined instead of a child node dictionary, so uacheck could not verify whether embedded files were lost.", observed)
		default:
			reportGapByWhy(out, gap, "tree-kid", "A child node in the EmbeddedFiles name tree", "", "", "a dictionary", "walk the EmbeddedFiles name tree", observed)
		}
	case facts.GapTreeCycle:
		out.undecided(gap, "tree-cycle", "The Kids entries of the EmbeddedFiles name tree form a cycle, so uacheck stopped walking that branch.", observed)
	case facts.GapTreeEntry:
		if gap.State == facts.EmbeddedFileNull {
			out.undecided(gap, "tree-entry-null", "An entry in the EmbeddedFiles name tree is null instead of a file specification dictionary, so uacheck could not verify its names.", observed)
			return
		}
		reportGapByWhy(out, gap, "tree-entry", "An entry in the EmbeddedFiles name tree", "", "", "a file specification dictionary", "verify its F and UF entries", observed)
	case facts.GapPageTree:
		out.undecided(gap, "page-tree-incomplete", "The page tree count did not match the pages read, so uacheck could not verify every page for file attachment annotations.", observed)
	case facts.GapPage:
		reportGapByWhy(out, gap, "page", "This page dictionary", "", "", "a dictionary", "check its annotations for file attachments", observed)
	case facts.GapPageAnnots:
		reportGapByWhy(out, gap, "page-annots", "The Annots entry on this page", "This page dictionary", "Annots", "an array", "check this page for file attachment annotations", observed)
	case facts.GapAnnot:
		reportGapByWhy(out, gap, "annotation", "An annotation entry on this page", "", "", "a dictionary", "determine whether it is a file attachment annotation", observed)
	case facts.GapAnnotSubtype:
		reportGapByWhy(out, gap, "annotation-subtype", "The Subtype entry of an annotation on this page", "This annotation dictionary", "Subtype", "a name", "determine whether it is a file attachment annotation", observed)
	case facts.GapFileAttachmentFS:
		switch gap.State {
		case facts.EmbeddedFileAbsent:
			out.undecided(gap, "file-attachment-fs-missing", "This file attachment annotation omits the required FS entry, so uacheck could not verify its file specification.", observed)
		case facts.EmbeddedFileNull:
			out.undecided(gap, "file-attachment-fs-null", "This file attachment annotation has a null FS entry instead of a file specification, so uacheck could not verify its file specification.", observed)
		default:
			reportGapByWhy(out, gap, "file-attachment-fs", "The FS entry of this file attachment annotation", "This file attachment annotation", "FS", "a file specification", "verify its F and UF entries", observed)
		}
	case facts.GapGraph:
		switch gap.Why {
		case facts.WhyDuplicateKey:
			out.undecided(gap, "document-graph-duplicate-key", "A reachable dictionary contains a repeated associated-files key, so uacheck could not verify whether another embedded file specification was hidden.", observed)
		case facts.WhyMissing:
			out.undecided(gap, "document-graph-unresolved", "A reachable object reference in the document could not be resolved, so uacheck could not verify whether additional embedded file specifications exist.", observed)
		default:
			out.undecided(gap, "document-graph-unreadable", "A reachable object in the document could not be read, so uacheck could not verify whether additional embedded file specifications exist.", observed)
		}
	case facts.GapWalkLimit:
		out.undecided(gap, "document-walk-limit", "The document object graph exceeded uacheck's traversal limit, so uacheck could not verify whether additional embedded file specifications exist.", observed)
	default:
		out.undecided(gap, "embedded-files-unreadable", "Part of the document could not be read, so uacheck could not verify all embedded file specifications.", observed)
	}
}

func reportGapByWhy(out *embeddedFilesOutcome, target rule.Target, prefix, subject, container, key, wantType, action string, observed map[string]any) {
	switch gapWhy(target) {
	case facts.WhyWrongType:
		out.undecided(target, prefix+"-wrong-type", subject+" is not "+wantType+", so uacheck could not "+action+".", observed)
	case facts.WhyDuplicateKey:
		out.undecided(target, prefix+"-duplicate-key", container+" contains more than one "+key+" entry, so uacheck could not "+action+".", observed)
	case facts.WhyMissing:
		if prefix == "catalog" {
			out.undecided(target, "catalog-unresolved", subject+" is missing or unresolved, so uacheck could not "+action+".", observed)
			return
		}
		out.undecided(target, prefix+"-unresolved", subject+" refers to a missing object, so uacheck could not "+action+".", observed)
	default:
		out.undecided(target, prefix+"-unreadable", subject+" could not be read, so uacheck could not "+action+".", observed)
	}
}

func gapWhy(target rule.Target) string {
	if g, ok := target.(facts.EmbeddedFileGap); ok {
		return g.Why
	}
	return ""
}

func embeddedFileSpecSubject(spec *facts.EmbeddedFileSpec) (upper, lower string) {
	switch {
	case spec.InTree && spec.InFileAttachment:
		return "This embedded file specification (in the EmbeddedFiles name tree and referenced by a file attachment annotation)", "this embedded file specification (in the EmbeddedFiles name tree and referenced by a file attachment annotation)"
	case spec.InTree:
		if spec.Repeated {
			return "This embedded file specification in the EmbeddedFiles name tree (referenced more than once)", "this embedded file specification in the EmbeddedFiles name tree (referenced more than once)"
		}
		return "This embedded file specification in the EmbeddedFiles name tree", "this embedded file specification in the EmbeddedFiles name tree"
	case spec.InFileAttachment:
		if spec.Repeated || len(spec.Pages) > 1 {
			return "This file attachment annotation's embedded file specification (referenced more than once)", "this file attachment annotation's embedded file specification (referenced more than once)"
		}
		return "This file attachment annotation's embedded file specification", "this file attachment annotation's embedded file specification"
	default:
		if spec.Repeated {
			return "This embedded file specification (referenced more than once)", "this embedded file specification (referenced more than once)"
		}
		return "This embedded file specification", "this embedded file specification"
	}
}

func embeddedFileSpecFacts(spec *facts.EmbeddedFileSpec) map[string]any {
	observed := map[string]any{
		"origin": string(spec.Origin),
	}
	if spec.Repeated {
		observed["repeated"] = true
	}
	if len(spec.Pages) > 0 {
		if len(spec.Pages) == 1 {
			observed["page"] = spec.Pages[0]
		} else {
			pages := make([]int, len(spec.Pages))
			copy(pages, spec.Pages)
			observed["pages"] = pages
		}
	}
	if spec.Object() != "" && spec.AnnotObject() != "" {
		observed["annotation_object"] = spec.AnnotObject()
	}
	if spec.InTree && (spec.InFileAttachment || spec.InOther) {
		var also []string
		if spec.InFileAttachment {
			also = append(also, string(facts.EmbeddedFileOriginFileAttachment))
		}
		if spec.InOther {
			also = append(also, string(facts.EmbeddedFileOriginOther))
		}
		observed["also_in"] = also
	} else if spec.InFileAttachment && spec.InOther {
		observed["also_in"] = []string{string(facts.EmbeddedFileOriginOther)}
	}
	if spec.Origin == facts.EmbeddedFileOriginFileAttachment && len(spec.Pages) > 1 {
		observed["shared_pages"] = fmt.Sprintf("%d", len(spec.Pages))
	}
	return observed
}

func cloneFacts(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+2)
	maps.Copy(out, in)
	return out
}
