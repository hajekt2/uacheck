package structure

import (
	"context"
	"fmt"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

const (
	ruleParentTreeMatchesPages = "parent-tree-matches-pages"
	ruleElementsKnowParent     = "structure-elements-know-their-parent"
	ruleElementsWellFormed     = "structure-elements-well-formed"
	ruleElementsListedOnce     = "structure-elements-listed-once"

	// maxReportedAnnotPages caps how many page numbers are serialized into
	// an objr-annotation-wrong-page finding's facts when an annotation is
	// shared across many pages.
	maxReportedAnnotPages = 20
)

// ParentTreeMatchesPages checks that the structure tree, the ParentTree number
// tree, pages, Form XObject content streams, and referenced objects (OBJR)
// refer to each other consistently (ISO 32000-1:2008, 14.7.4.4 and 7.9.7).
//
// This is a quality rule: problems emit warn (never fail), so it never changes
// the conformance verdict or default exit code.
func ParentTreeMatchesPages(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	si, err := doc.StructureIntegrity(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := integrityOutcome{result: rule.Result{RuleID: ruleParentTreeMatchesPages}}
	if si.CatalogUnknown || si.RootState == facts.Unknown {
		out.reportRootUnknown(si, "whether the ParentTree matches the pages and content items")
		return out.finish(), nil
	}
	if si.RootState == facts.Absent {
		return out.finish(), nil
	}

	pt := &si.ParentTree
	// Report structural defects in the ParentTree itself when it is present.
	ptUsable := false
	switch pt.State {
	case facts.Present:
		ptUsable = true
		for i, issue := range pt.Issues {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			target := si.ContainerTarget("parent-tree", fmt.Sprintf("issue:%d", i+1), issue.NodeRef, i+1)
			reportParentTreeIssue(&out, target, issue)
		}
		if pt.Truncated {
			out.undecided(
				si.ContainerTarget("parent-tree", "limit", pt.Ref, 1),
				pt.TruncateWhy,
				"The ParentTree exceeds uacheck's inspection bounds, so uacheck could not verify every entry.",
				map[string]any{"entry": "ParentTree", "nodes_visited": pt.NodesVisited},
			)
		}
	case facts.Unknown:
		target := si.ContainerTarget("parent-tree", "root", pt.Ref, 1)
		if pt.Why == facts.WhyWrongType {
			out.warn(target, "parent-tree-wrong-type",
				"The StructTreeRoot ParentTree entry is not a dictionary (ISO 32000-1, Table 322). Rebuild the structure tree and ParentTree so content items can map back to structure elements.",
				map[string]any{"entry": "ParentTree", "value_kind": pt.Kind})
		} else {
			out.undecided(target, pt.Why,
				"uacheck could not read the StructTreeRoot ParentTree entry, so it could not verify ParentTree consistency.",
				map[string]any{"entry": "ParentTree"})
		}
	case facts.Absent:
		if pt.HasContentItems {
			out.warn(
				si.ContainerTarget("structure-root", "parent-tree-missing", si.RootRef, 1),
				"parent-tree-missing",
				"The structure tree contains content items, but StructTreeRoot has no ParentTree entry (ISO 32000-1, Table 322 and 14.7.4.4). Re-export the file as tagged PDF or rebuild the ParentTree.",
				map[string]any{"entry": "ParentTree"},
			)
		}
	}

	// Deduplication sets matching ISO 32000-1 page/stream/key structure.
	seenPageProblem := map[pdf.Ref]bool{}
	seenStreamProblem := map[pdf.Ref]bool{}
	seenMissingKey := map[int64]bool{}
	pageProblemSeq := 0
	streamProblemSeq := 0

	checkMCIDLink := func(owner *facts.IntegrityElement, kidIndex int, mcid int64, validMCID bool,
		useStream bool, stmRef *pdf.Ref, stmPage int,
		pgRef *pdf.Ref, pgNum int, pgIsPage bool, pgState facts.State, pgDirect bool, pgWhy, pgKind string) error {

		if !validMCID {
			// Invalid/negative MCID is reported by structure-elements-well-formed;
			// it cannot be indexed in a ParentTree array.
			return nil
		}
		mcidInt := int(mcid)
		kidTarget := owner.KidTarget(fmt.Sprintf("kid:%d", kidIndex), pgNum, mcidInt, pgNum > 0)
		if useStream {
			kidTarget = owner.KidTarget(fmt.Sprintf("kid:%d", kidIndex), stmPage, mcidInt, false)
		}

		var keyInfo *facts.ParentKeyInfo
		var containerRef pdf.Ref
		if useStream {
			containerRef = *stmRef
			keyInfo = pt.StreamStructParents[containerRef]
		} else {
			switch {
			case pgState == facts.Absent:
				out.undecided(kidTarget, "mcid-page-missing",
					"This marked-content item has no Pg entry on either its reference or its structure element, so uacheck could not determine which page's StructParents key applies.",
					map[string]any{"mcid": mcidInt})
				return nil
			case pgState == facts.Unknown:
				if pgWhy == facts.WhyWrongType {
					out.warn(kidTarget, "mcid-page-invalid",
						"The Pg entry for this marked-content item is not a page dictionary, so its ParentTree entry cannot be resolved.",
						map[string]any{"mcid": mcidInt, "value_kind": pgKind})
				} else {
					out.undecided(kidTarget, pgWhy,
						"uacheck could not read the Pg entry for this marked-content item, so it could not verify its ParentTree link.",
						map[string]any{"mcid": mcidInt})
				}
				return nil
			case pgDirect || pgRef == nil || !pgIsPage:
				out.warn(kidTarget, "mcid-page-invalid",
					"The Pg entry for this marked-content item is not an indirect reference to a page dictionary, so its ParentTree entry cannot be resolved.",
					map[string]any{"mcid": mcidInt})
				return nil
			}
			containerRef = *pgRef
			keyInfo = pt.PageStructParents[containerRef]
		}

		if keyInfo == nil {
			out.undecided(kidTarget, facts.WhyUnreadable,
				"uacheck could not read StructParents for the page or content stream of this marked-content item.",
				map[string]any{"mcid": mcidInt})
			return nil
		}

		switch keyInfo.State {
		case facts.Absent:
			if !seenContainer(useStream, containerRef, seenPageProblem, seenStreamProblem) {
				if useStream {
					streamProblemSeq++
					out.warn(si.StreamTarget(stmPage, stmRef, fmt.Sprintf("stream-missing-key:%d", streamProblemSeq), streamProblemSeq),
						"stream-missing-struct-parents",
						"This content stream holds tagged marked content, but it has no StructParents entry (ISO 32000-1, 14.7.4.4). Add a StructParents key matching its ParentTree entry.",
						map[string]any{"entry": "StructParents"})
				} else {
					pageProblemSeq++
					out.warn(si.PageTarget(pgNum, pgRef, fmt.Sprintf("page-missing-key:%d", pageProblemSeq), pageProblemSeq),
						"page-missing-struct-parents",
						"This page holds tagged marked content, but the page dictionary has no StructParents entry (ISO 32000-1, 14.7.4.4). Add a StructParents key matching its ParentTree entry.",
						map[string]any{"entry": "StructParents"})
				}
			}
			return nil
		case facts.Unknown:
			if !seenContainer(useStream, containerRef, seenPageProblem, seenStreamProblem) {
				if keyInfo.Why == facts.WhyWrongType {
					if useStream {
						streamProblemSeq++
						out.warn(si.StreamTarget(stmPage, stmRef, fmt.Sprintf("stream-bad-key:%d", streamProblemSeq), streamProblemSeq),
							"struct-parents-wrong-type",
							"This content stream's StructParents entry is not an integer (ISO 32000-1, 14.7.4.4).",
							map[string]any{"entry": "StructParents", "value_kind": keyInfo.Kind})
					} else {
						pageProblemSeq++
						out.warn(si.PageTarget(pgNum, pgRef, fmt.Sprintf("page-bad-key:%d", pageProblemSeq), pageProblemSeq),
							"struct-parents-wrong-type",
							"This page's StructParents entry is not an integer (ISO 32000-1, 14.7.4.4).",
							map[string]any{"entry": "StructParents", "value_kind": keyInfo.Kind})
					}
				} else {
					if useStream {
						streamProblemSeq++
						out.undecided(si.StreamTarget(stmPage, stmRef, fmt.Sprintf("stream-unread-key:%d", streamProblemSeq), streamProblemSeq),
							keyInfo.Why,
							"uacheck could not read this content stream's StructParents entry, so it could not verify its ParentTree link.",
							map[string]any{"entry": "StructParents"})
					} else {
						pageProblemSeq++
						out.undecided(si.PageTarget(pgNum, pgRef, fmt.Sprintf("page-unread-key:%d", pageProblemSeq), pageProblemSeq),
							keyInfo.Why,
							"uacheck could not read this page's StructParents entry, so it could not verify its ParentTree link.",
							map[string]any{"entry": "StructParents"})
					}
				}
			}
			return nil
		}

		if !ptUsable {
			return nil
		}

		entry, found, err := pt.LookupEntry(ctx, keyInfo.Key)
		if err != nil {
			return err
		}
		if !found {
			if pt.Incomplete {
				if !seenMissingKey[keyInfo.Key] {
					seenMissingKey[keyInfo.Key] = true
					out.undecided(si.ContainerTarget("parent-tree", fmt.Sprintf("missing-key:%d", keyInfo.Key), pt.Ref, 1),
						"parent-tree-incomplete",
						"uacheck did not find this StructParents key in the inspected portion of ParentTree, and parts of ParentTree could not be read.",
						map[string]any{"key": keyInfo.Key})
				}
				return nil
			}
			if !seenMissingKey[keyInfo.Key] {
				seenMissingKey[keyInfo.Key] = true
				out.warn(si.ContainerTarget("parent-tree", fmt.Sprintf("missing-key:%d", keyInfo.Key), pt.Ref, 1),
					"parent-tree-entry-missing",
					"No ParentTree entry exists for this StructParents key (ISO 32000-1, 14.7.4.4). Rebuild the ParentTree so every page and content stream maps back to its structure elements.",
					map[string]any{"key": keyInfo.Key})
			}
			return nil
		}
		if entry.Duplicate {
			// Duplicate key already reported on ParentTree.
			return nil
		}
		if entry.State == facts.Unknown {
			out.undecided(kidTarget, entry.Why,
				"uacheck could not read the ParentTree entry for this marked-content item.",
				map[string]any{"key": keyInfo.Key, "mcid": mcidInt})
			return nil
		}
		if entry.State == facts.Absent {
			if !seenMissingKey[keyInfo.Key] {
				seenMissingKey[keyInfo.Key] = true
				out.warn(si.ContainerTarget("parent-tree", fmt.Sprintf("missing-key:%d", keyInfo.Key), pt.Ref, 1),
					"parent-tree-entry-missing",
					"The ParentTree entry for this StructParents key is null (ISO 32000-1, 14.7.4.4). Rebuild the ParentTree with an array mapping each MCID to its owning structure element.",
					map[string]any{"key": keyInfo.Key})
			}
			return nil
		}
		if entry.Kind != "array" {
			out.warn(kidTarget, "parent-tree-entry-not-array",
				"The ParentTree entry for this StructParents key is not an array indexed by MCID (ISO 32000-1, 14.7.4.4).",
				map[string]any{"key": keyInfo.Key, "mcid": mcidInt, "value_kind": entry.Kind})
			return nil
		}
		if mcidInt >= entry.ArrayLen {
			out.warn(kidTarget, "parent-tree-mcid-missing",
				"The ParentTree array for this StructParents key has no slot for this MCID (ISO 32000-1, 14.7.4.4).",
				map[string]any{"key": keyInfo.Key, "mcid": mcidInt, "array_length": entry.ArrayLen})
			return nil
		}
		slot, slotOK, err := pt.LookupSlot(ctx, entry, mcidInt)
		if err != nil {
			return err
		}
		if !slotOK {
			out.warn(kidTarget, "parent-tree-mcid-missing",
				"The ParentTree array for this StructParents key has no slot for this MCID (ISO 32000-1, 14.7.4.4).",
				map[string]any{"key": keyInfo.Key, "mcid": mcidInt, "array_length": entry.ArrayLen})
			return nil
		}
		switch {
		case slot.State == facts.Unknown:
			out.undecided(kidTarget, slot.Why,
				"uacheck could not read the ParentTree slot for this MCID.",
				map[string]any{"key": keyInfo.Key, "mcid": mcidInt})
		case slot.State == facts.Absent:
			out.warn(kidTarget, "parent-tree-mcid-null",
				"The ParentTree slot for this MCID is null instead of pointing back to its owning structure element (ISO 32000-1, 14.7.4.4).",
				map[string]any{"key": keyInfo.Key, "mcid": mcidInt})
		case slot.Kind != "dictionary":
			out.warn(kidTarget, "parent-tree-slot-wrong-type",
				"The ParentTree slot for this MCID is not a reference to a structure element dictionary (ISO 32000-1, 14.7.4.4).",
				map[string]any{"key": keyInfo.Key, "mcid": mcidInt, "value_kind": slot.Kind})
		case slot.Direct || slot.Ref == nil:
			out.warn(kidTarget, "parent-tree-slot-not-indirect",
				"The ParentTree slot for this MCID is a direct dictionary instead of an indirect reference to the owning structure element (ISO 32000-1, 14.7.4.4).",
				map[string]any{"key": keyInfo.Key, "mcid": mcidInt})
		case owner.Direct || owner.Ref == nil || *slot.Ref != *owner.Ref:
			observed := map[string]any{"key": keyInfo.Key, "mcid": mcidInt}
			if got := facts.ObjectLabel(slot.Ref); got != "" {
				observed["parent_tree_target"] = got
			}
			out.warn(kidTarget, "parent-tree-mcid-mismatch",
				"The ParentTree slot for this MCID points to a different structure element than the one that owns it (ISO 32000-1, 14.7.4.4).",
				observed)
		default:
			out.pass()
		}
		return nil
	}

	for _, elem := range si.Elements {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		for _, num := range elem.NumericMCIDs {
			if err := checkMCIDLink(elem, num.KidIndex, num.MCID, num.ValidMCID,
				false, nil, 0,
				elem.PgRef, elem.PgPage, elem.PgIsPage, elem.PgState, elem.PgDirect, elem.PgWhy, elem.PgKind); err != nil {
				return rule.Result{}, err
			}
		}
		for _, mcr := range elem.MCRKids {
			if mcr.MCIDState == facts.Unknown && mcr.MCIDWhy != facts.WhyWrongType {
				_, pgNum, _, _, _, _, _ := mcr.EffectivePage()
				out.undecided(elem.KidTarget(fmt.Sprintf("kid:%d", mcr.KidIndex), pgNum, 0, false),
					mcr.MCIDWhy,
					"uacheck could not read this marked-content reference's MCID entry, so it could not verify its ParentTree link.",
					map[string]any{"entry": "MCID"})
				continue
			}
			if mcr.MCIDState != facts.Present {
				continue
			}
			if mcr.StmState == facts.Unknown {
				if mcr.StmWhy == facts.WhyWrongType {
					out.warn(elem.KidTarget(fmt.Sprintf("kid:%d", mcr.KidIndex), mcr.PgPage, int(mcr.MCID), false),
						"mcr-stream-wrong-type",
						"This marked-content reference's Stm entry is not a content stream, so its ParentTree entry cannot be resolved.",
						map[string]any{"entry": "Stm", "value_kind": mcr.StmKind})
				} else {
					out.undecided(elem.KidTarget(fmt.Sprintf("kid:%d", mcr.KidIndex), mcr.PgPage, int(mcr.MCID), false),
						mcr.StmWhy,
						"uacheck could not read this marked-content reference's Stm entry, so it could not verify its ParentTree link.",
						map[string]any{"entry": "Stm"})
				}
				continue
			}
			if mcr.StmState == facts.Present {
				if mcr.StmDirect || mcr.StmRef == nil {
					out.warn(elem.KidTarget(fmt.Sprintf("kid:%d", mcr.KidIndex), mcr.PgPage, int(mcr.MCID), false),
						"mcr-stream-not-indirect",
						"This marked-content reference's Stm entry is not an indirect reference to a content stream (ISO 32000-1, Table 324).",
						map[string]any{"entry": "Stm"})
					continue
				}
				_, stmPage, _, _, _, _, _ := mcr.EffectivePage()
				if err := checkMCIDLink(elem, mcr.KidIndex, mcr.MCID, mcr.MCIDValid,
					true, mcr.StmRef, stmPage,
					nil, 0, false, facts.Absent, false, "", ""); err != nil {
					return rule.Result{}, err
				}
				continue
			}
			pgRef, pgNum, pgIsPage, pgState, pgDirect, pgWhy, pgKind := mcr.EffectivePage()
			if err := checkMCIDLink(elem, mcr.KidIndex, mcr.MCID, mcr.MCIDValid,
				false, nil, 0,
				pgRef, pgNum, pgIsPage, pgState, pgDirect, pgWhy, pgKind); err != nil {
				return rule.Result{}, err
			}
		}
		for _, objr := range elem.OBJRKids {
			if err := checkOBJRLink(ctx, &out, si, elem, objr, ptUsable); err != nil {
				return rule.Result{}, err
			}
		}
	}

	for i, gap := range si.Gaps {
		if !gap.HidesContent {
			continue
		}
		var target rule.Target
		if gap.Element != nil {
			target = gap.Element.Target(fmt.Sprintf("gap:%d", i+1))
		} else {
			target = si.ContainerTarget("structure-root", fmt.Sprintf("gap:%d", i+1), si.RootRef, i+1)
		}
		out.undecided(target, gap.Reason,
			"Part of the structure tree could not be read here, so there may be content items whose ParentTree links uacheck did not check.",
			nil)
	}

	return out.finish(), nil
}

func seenContainer(useStream bool, ref pdf.Ref, pages, streams map[pdf.Ref]bool) bool {
	if useStream {
		if streams[ref] {
			return true
		}
		streams[ref] = true
		return false
	}
	if pages[ref] {
		return true
	}
	pages[ref] = true
	return false
}

func checkOBJRLink(ctx context.Context, out *integrityOutcome, si *facts.StructureIntegrity, owner *facts.IntegrityElement, objr *facts.IntegrityOBJR, ptUsable bool) error {
	if objr.ObjState == facts.Absent {
		// Missing /Obj is reported by structure-elements-well-formed.
		return nil
	}
	kidTarget := owner.KidTarget(fmt.Sprintf("kid:%d", objr.KidIndex), objr.EffectivePageNumber(), 0, false)
	if objr.ObjState == facts.Unknown {
		out.undecided(kidTarget, objr.ObjWhy,
			"uacheck could not read the Obj entry of this object reference, so it could not verify its ParentTree link.",
			map[string]any{"entry": "Obj"})
		return nil
	}
	if objr.ObjDirect || objr.ObjRef == nil || (objr.ObjKind != "dictionary" && objr.ObjKind != "stream") {
		// Non-indirect or scalar /Obj is reported by structure-elements-well-formed.
		return nil
	}

	// Check page consistency for annotation targets when page annotations were readable.
	warned := false
	addWarn := func(code, msg string, observed map[string]any) {
		if !warned {
			out.warn(kidTarget, code, msg, observed)
			warned = true
		} else {
			out.warnExtra(kidTarget, code, msg, observed)
		}
	}
	pageIssue := false
	if objr.TargetClassUnknown {
		out.undecided(kidTarget, "objr-target-class-"+objr.TargetClassWhy,
			"uacheck could not determine whether the object referenced by this OBJR is an annotation, so its page Annots membership could not be verified.",
			nil)
		pageIssue = true
	} else if objr.TargetClass == facts.OBJRTargetAnnotation {
		if len(objr.AnnotPages) == 0 {
			if si.AnnotIndexIncomplete {
				out.undecided(kidTarget, "annotation-pages-unresolved",
					"uacheck could not read every page's Annots array, so it could not verify which page lists this referenced annotation.",
					nil)
				pageIssue = true
			} else {
				observed := map[string]any{}
				if lbl := facts.ObjectLabel(objr.ObjRef); lbl != "" {
					observed["obj"] = lbl
				}
				addWarn("objr-annotation-not-on-page",
					"This object reference names an annotation that no page's Annots array lists (ISO 32000-1, 14.7.4.3).",
					observed)
				pageIssue = true
			}
		} else {
			pgRef, declaredPage, pgIsPage, pgState, pgDirect, pgWhy, pgKind := objr.EffectivePage()
			switch {
			case pgState == facts.Unknown:
				if pgWhy == facts.WhyWrongType {
					addWarn("objr-pg-wrong-type",
						"The Pg entry for this object reference is not a page dictionary (ISO 32000-1, Table 325).",
						map[string]any{"entry": "Pg", "value_kind": pgKind})
				} else {
					out.undecided(kidTarget, "objr-pg-"+pgWhy,
						"uacheck could not read the Pg entry for this object reference, so it could not verify which page lists the annotation.",
						map[string]any{"entry": "Pg"})
				}
				pageIssue = true
			case pgState == facts.Present && declaredPage == 0:
				switch {
				case pgDirect || pgRef == nil:
					addWarn("objr-pg-not-indirect",
						"The Pg entry for this object reference is not an indirect reference to a page dictionary (ISO 32000-1, Table 325).",
						map[string]any{"entry": "Pg"})
				case !pgIsPage:
					addWarn("objr-pg-not-page",
						"The Pg entry for this object reference does not refer to a page dictionary (ISO 32000-1, Table 325).",
						map[string]any{"entry": "Pg"})
				case si.PageTreeIncomplete:
					out.undecided(kidTarget, "page-tree-incomplete",
						"The Pg entry for this object reference points to a Page dictionary not in the parsed page tree, and the page tree could not be read completely.",
						map[string]any{"entry": "Pg"})
				default:
					observed := map[string]any{"entry": "Pg"}
					if lbl := facts.ObjectLabel(pgRef); lbl != "" {
						observed["page_object"] = lbl
					}
					addWarn("objr-pg-not-in-page-tree",
						"The Pg entry for this object reference refers to a Page dictionary that is not in the document's page tree (ISO 32000-1, Table 325).",
						observed)
				}
				pageIssue = true
			case declaredPage > 0:
				_, onDeclared := slices.BinarySearch(objr.AnnotPages, declaredPage)
				if !onDeclared {
					if si.AnnotPageIncomplete(declaredPage) {
						out.undecided(kidTarget, "annotation-pages-unresolved",
							"uacheck could not read the declared page's Annots array completely, so it could not verify whether it lists this referenced annotation.",
							map[string]any{"declared_page": declaredPage})
						pageIssue = true
					} else {
						observed := map[string]any{
							"declared_page": declaredPage,
						}
						if len(objr.AnnotPages) > maxReportedAnnotPages {
							observed["annotation_pages"] = objr.AnnotPages[:maxReportedAnnotPages]
							observed["annotation_pages_total"] = len(objr.AnnotPages)
							observed["annotation_pages_truncated"] = true
						} else {
							observed["annotation_pages"] = objr.AnnotPages
						}
						addWarn("objr-annotation-wrong-page",
							"This object reference's Pg entry does not match the page that lists the referenced annotation in Annots (ISO 32000-1, Table 325).",
							observed)
						pageIssue = true
					}
				}
			}
		}
	}

	sp := objr.TargetStructParent
	if sp == nil {
		out.undecided(kidTarget, facts.WhyUnreadable,
			"uacheck could not read StructParent on the referenced object.",
			map[string]any{"entry": "StructParent"})
		return nil
	}
	switch sp.State {
	case facts.Absent:
		observed := map[string]any{"entry": "StructParent"}
		if lbl := facts.ObjectLabel(objr.ObjRef); lbl != "" {
			observed["obj"] = lbl
		}
		if objr.TargetHasStructParents {
			observed["has_struct_parents"] = true
		}
		addWarn("objr-missing-struct-parent",
			"The object referenced by this OBJR has no StructParent entry (ISO 32000-1, 14.7.4.4). Add a StructParent key matching its ParentTree entry.",
			observed)
		return nil
	case facts.Unknown:
		if sp.Why == facts.WhyWrongType {
			addWarn("struct-parent-wrong-type",
				"The StructParent entry on the referenced object is not an integer (ISO 32000-1, 14.7.4.4).",
				map[string]any{"entry": "StructParent", "value_kind": sp.Kind})
		} else {
			out.undecided(kidTarget, sp.Why,
				"uacheck could not read the StructParent entry on the referenced object, so it could not verify its ParentTree link.",
				map[string]any{"entry": "StructParent"})
		}
		return nil
	}

	if !ptUsable {
		return nil
	}

	pt := &si.ParentTree
	entry, found, err := pt.LookupEntry(ctx, sp.Key)
	if err != nil {
		return err
	}
	if !found {
		if pt.Incomplete {
			out.undecided(kidTarget, "parent-tree-incomplete",
				"uacheck did not find this StructParent key in the inspected portion of ParentTree, and parts of ParentTree could not be read.",
				map[string]any{"key": sp.Key})
			return nil
		}
		addWarn("parent-tree-objr-entry-missing",
			"No ParentTree entry exists for this object's StructParent key (ISO 32000-1, 14.7.4.4). Rebuild the ParentTree so this object maps back to its structure element.",
			map[string]any{"key": sp.Key})
		return nil
	}
	if entry.Duplicate {
		return nil
	}
	if entry.State == facts.Unknown {
		out.undecided(kidTarget, entry.Why,
			"uacheck could not read the ParentTree entry for this object's StructParent key.",
			map[string]any{"key": sp.Key})
		return nil
	}
	if entry.State == facts.Absent {
		addWarn("parent-tree-objr-entry-null",
			"The ParentTree entry for this object's StructParent key is null instead of pointing to its owning structure element (ISO 32000-1, 14.7.4.4).",
			map[string]any{"key": sp.Key})
		return nil
	}
	if entry.Kind != "dictionary" {
		addWarn("parent-tree-objr-entry-wrong-type",
			"The ParentTree entry for this object's StructParent key is not a structure element dictionary (ISO 32000-1, 14.7.4.4).",
			map[string]any{"key": sp.Key, "value_kind": entry.Kind})
		return nil
	}
	if entry.Direct || entry.Ref == nil {
		addWarn("parent-tree-objr-entry-not-indirect",
			"The ParentTree entry for this object's StructParent key is a direct dictionary instead of an indirect reference to its owning structure element (ISO 32000-1, 14.7.4.4).",
			map[string]any{"key": sp.Key})
		return nil
	}
	if owner.Direct || owner.Ref == nil || *entry.Ref != *owner.Ref {
		observed := map[string]any{"key": sp.Key}
		if got := facts.ObjectLabel(entry.Ref); got != "" {
			observed["parent_tree_target"] = got
		}
		addWarn("parent-tree-objr-mismatch",
			"The ParentTree entry for this object's StructParent key points to a different structure element than the one that owns it (ISO 32000-1, 14.7.4.4).",
			observed)
		return nil
	}
	if !pageIssue {
		out.pass()
	}
	return nil
}

func reportParentTreeIssue(out *integrityOutcome, target rule.Target, issue facts.ParentTreeIssue) {
	switch issue.Kind {
	case facts.ParentTreeIssueCycle:
		out.warn(target, "parent-tree-cycle",
			"The ParentTree Kids hierarchy contains a circular reference (ISO 32000-1, 7.9.7). Rebuild the ParentTree as an acyclic number tree.",
			nil)
	case facts.ParentTreeIssueSharedKid:
		out.warn(target, "parent-tree-shared-kid",
			"A ParentTree node is referenced more than once in Kids (ISO 32000-1, 7.9.7). Rebuild the ParentTree as a tree without shared nodes.",
			nil)
	case facts.ParentTreeIssueKidsWrongType:
		out.warn(target, "parent-tree-kids-wrong-type",
			"A ParentTree node has a Kids entry that is not an array (ISO 32000-1, Table 37).",
			map[string]any{"entry": "Kids", "value_kind": issue.ValueKind})
	case facts.ParentTreeIssueKidWrongType:
		out.warn(target, "parent-tree-kid-wrong-type",
			"A ParentTree Kids array contains an entry that is not a node dictionary (ISO 32000-1, Table 37).",
			map[string]any{"entry": "Kids", "value_kind": issue.ValueKind})
	case facts.ParentTreeIssueNumsWrongType:
		out.warn(target, "parent-tree-nums-wrong-type",
			"A ParentTree node has a Nums entry that is not an array (ISO 32000-1, Table 37).",
			map[string]any{"entry": "Nums", "value_kind": issue.ValueKind})
	case facts.ParentTreeIssueNumsOddLength:
		out.warn(target, "parent-tree-nums-odd-length",
			"A ParentTree Nums array has an odd number of elements instead of key-value pairs (ISO 32000-1, Table 37).",
			map[string]any{"entry": "Nums"})
	case facts.ParentTreeIssueKeyWrongType:
		out.warn(target, "parent-tree-key-wrong-type",
			"A ParentTree Nums entry has a key that is not an integer (ISO 32000-1, 7.9.7).",
			map[string]any{"entry": "Nums", "value_kind": issue.ValueKind})
	case facts.ParentTreeIssueDuplicateKey:
		out.warn(target, "parent-tree-duplicate-key",
			"The ParentTree defines the same integer key more than once (ISO 32000-1, 7.9.7).",
			map[string]any{"key": issue.Key})
	case facts.ParentTreeIssueKeysNotAscending:
		out.warn(target, "parent-tree-keys-not-ascending",
			"Keys in a ParentTree Nums array are not in ascending numerical order (ISO 32000-1, 7.9.7).",
			map[string]any{"key": issue.Key, "previous_key": issue.PrevKey})
	case facts.ParentTreeIssueUndecided:
		out.undecided(target, issue.Why,
			"uacheck could not read part of the ParentTree number tree, so some ParentTree entries could not be checked.",
			map[string]any{"entry": "ParentTree"})
	}
}

// StructureElementsKnowTheirParent checks ISO 32000-1:2008, 14.7.2 Table 323:
// every structure element listed in StructTreeRoot /K must have /P pointing to
// StructTreeRoot, and every child structure element listed in a parent
// element's /K must have /P pointing back to that parent element.
//
// This is a quality rule: problems emit warn (never fail), so it never changes
// the conformance verdict or default exit code.
func StructureElementsKnowTheirParent(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	si, err := doc.StructureIntegrity(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := integrityOutcome{result: rule.Result{RuleID: ruleElementsKnowParent}}
	if si.CatalogUnknown || si.RootState == facts.Unknown {
		out.reportRootUnknown(si, "whether structure elements point back to their parents")
		return out.finish(), nil
	}
	if si.RootState == facts.Absent {
		return out.finish(), nil
	}

	for _, link := range si.ParentLinks {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if link.IsDuplicateInParent {
			continue
		}
		disc := ""
		if link.ChildOrdinal > 1 {
			disc = fmt.Sprintf("parent-link:%d", link.ChildOrdinal)
		}
		target := link.Child.Target(disc)
		child := link.Child

		switch {
		case child.PState == facts.Absent:
			out.warn(target, "element-parent-missing",
				"This structure element has no P entry pointing to its parent (ISO 32000-1, Table 323). Set P to an indirect reference to the parent structure element or StructTreeRoot.",
				map[string]any{"entry": "P"})
		case child.PState == facts.Unknown:
			if child.PWhy == facts.WhyWrongType {
				out.warn(target, "element-parent-wrong-type",
					"This structure element's P entry is not a dictionary reference (ISO 32000-1, Table 323). Set P to an indirect reference to the parent structure element or StructTreeRoot.",
					map[string]any{"entry": "P", "value_kind": child.PKind})
			} else {
				out.undecided(target, child.PWhy,
					parentUnknownMessage(child.PWhy),
					map[string]any{"entry": "P"})
			}
		case child.PDirect || child.PRef == nil:
			out.warn(target, "element-parent-not-indirect",
				"This structure element's P entry is a direct dictionary instead of an indirect reference to its parent (ISO 32000-1, Table 323).",
				map[string]any{"entry": "P"})
		case link.ExpectedParentDirect || link.ExpectedParentRef == nil:
			observed := map[string]any{"entry": "P"}
			if got := facts.ObjectLabel(child.PRef); got != "" {
				observed["actual_parent"] = got
			}
			out.warn(target, "element-parent-mismatch",
				"This structure element's parent is a direct dictionary rather than an indirect object, so P cannot point back to it by indirect reference (ISO 32000-1, Table 323).",
				observed)
		case *child.PRef != *link.ExpectedParentRef:
			observed := map[string]any{"entry": "P"}
			if exp := facts.ObjectLabel(link.ExpectedParentRef); exp != "" {
				observed["expected_parent"] = exp
			}
			if got := facts.ObjectLabel(child.PRef); got != "" {
				observed["actual_parent"] = got
			}
			if link.IsShared {
				observed["shared_child"] = true
			}
			out.warn(target, "element-parent-mismatch",
				"This structure element's P entry does not point to the parent that lists it as a child (ISO 32000-1, Table 323). Set P to an indirect reference to its parent.",
				observed)
		default:
			out.pass()
		}
	}

	for i, gap := range si.Gaps {
		if !gap.HidesElements {
			continue
		}
		var target rule.Target
		if gap.Element != nil {
			target = gap.Element.Target(fmt.Sprintf("gap:%d", i+1))
		} else {
			target = si.ContainerTarget("structure-root", fmt.Sprintf("gap:%d", i+1), si.RootRef, i+1)
		}
		out.undecided(target, gap.Reason,
			"Part of the structure tree could not be read here, so there may be child structure elements whose P entries uacheck did not check.",
			nil)
	}

	return out.finish(), nil
}

// StructureElementsListedOnce checks that the K entries lead to every structure element once.
// Each one belongs to one parent (ISO 32000-1:2008, 14.7.2, Table 323), and everything in an
// element that is listed again is read again. A loop belongs to StructureElementsWellFormed.
//
// The standards have no condition of their own for this, so it is a quality rule.
func StructureElementsListedOnce(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	si, err := doc.StructureIntegrity(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := integrityOutcome{result: rule.Result{RuleID: ruleElementsListedOnce}}
	if si.CatalogUnknown || si.RootState == facts.Unknown {
		out.reportRootUnknown(si, "whether structure elements are listed once")
		return out.finish(), nil
	}
	if si.RootState == facts.Absent {
		return out.finish(), nil
	}

	private := map[*facts.IntegrityElement]bool{}
	links := map[*facts.IntegrityElement][]*facts.IntegrityParentLink{}
	for _, e := range si.Elements { // parents first
		private[e] = e.SName == "Private" || private[e.Parent]
	}
	for _, link := range si.ParentLinks {
		// Nobody reads what a Private element has (ISO 32000-1, Table 333).
		if !link.IsCycle && !private[link.Parent] {
			links[link.Child] = append(links[link.Child], link)
		}
	}
	// An element without any content is not read, however often it is listed.
	content := map[*facts.IntegrityElement]bool{}
	for _, e := range slices.Backward(si.Elements) {
		if content[e] || len(e.NumericMCIDs)+len(e.MCRKids)+len(e.OBJRKids) > 0 {
			content[e], content[e.Parent] = true, true
		}
	}
	for _, e := range si.Elements {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		listed := links[e]
		if len(listed) < 2 || !content[e] {
			out.pass()
			continue
		}
		sameParent := !slices.ContainsFunc(listed, func(link *facts.IntegrityParentLink) bool { return link.Parent != listed[0].Parent })
		where := "its parent lists it more than once"
		if !sameParent {
			where = "more than one parent lists it"
		}
		out.warn(e.Target(""), "element-listed-again",
			fmt.Sprintf("The structure tree leads to this element %d times, because %s. Assistive technology can read it and everything in it each time. Keep the reference at the place where the content belongs, and remove the others from the K entries.", len(listed), where),
			map[string]any{"times_listed": len(listed), "same_parent": sameParent})
	}

	for i, gap := range si.Gaps {
		if !gap.HidesElements {
			continue
		}
		var target rule.Target
		if gap.Element != nil {
			target = gap.Element.Target(fmt.Sprintf("gap:%d", i+1))
		} else {
			target = si.ContainerTarget("structure-root", fmt.Sprintf("gap:%d", i+1), si.RootRef, i+1)
		}
		out.undecided(target, gap.Reason,
			"Part of the structure tree could not be read here, so uacheck does not know whether an element is listed again there.",
			nil)
	}
	return out.finish(), nil
}

// StructureElementsWellFormed checks dictionary well-formedness of
// StructTreeRoot, every structure element, and every kid in /K
// (ISO 32000-1:2008, Tables 322, 323, 324, 325):
//   - StructTreeRoot: required /Type /StructTreeRoot; only structure elements in /K.
//   - Structure elements: required /S (name) and /P (indirect dict ref; wrong-target
//     /P mismatches belong to structure-elements-know-their-parent), optional /Type
//     equal to /StructElem if present, valid /Pg if present, and no invalid/cyclic kids.
//   - Numeric MCID kids: non-negative integer, with /Pg present on owning element.
//   - MCR kids: required /Type /MCR, required non-negative integer /MCID, valid /Pg
//     (required unless owner has /Pg or MCR has /Stm), valid indirect /Stm if present.
//   - OBJR kids: required /Type /OBJR, required indirect /Obj, valid /Pg if present.
//
// This is a quality rule: problems emit warn (never fail), so it never changes
// the conformance verdict or default exit code.
func StructureElementsWellFormed(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	si, err := doc.StructureIntegrity(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	out := integrityOutcome{result: rule.Result{RuleID: ruleElementsWellFormed}}
	if si.CatalogUnknown || si.RootState == facts.Unknown {
		out.reportRootUnknown(si, "whether structure elements are well formed")
		return out.finish(), nil
	}
	if si.RootState == facts.Absent {
		return out.finish(), nil
	}

	// Check StructTreeRoot /Type (Table 322: Required, /StructTreeRoot).
	rootTarget := si.ContainerTarget("structure-root", "root", si.RootRef, 1)
	switch {
	case si.RootTypeState == facts.Absent:
		out.warn(rootTarget, "root-type-missing",
			"StructTreeRoot has no Type entry; ISO 32000-1, Table 322 requires Type to be /StructTreeRoot.",
			map[string]any{"entry": "Type"})
	case si.RootTypeState == facts.Present && si.RootType != "StructTreeRoot":
		observed := map[string]any{"entry": "Type"}
		setNameFact(observed, "type", si.RootType)
		out.warn(rootTarget, "root-type-invalid",
			"StructTreeRoot has a Type entry other than /StructTreeRoot (ISO 32000-1, Table 322).",
			observed)
	case si.RootTypeState == facts.Unknown:
		if si.RootTypeWhy == facts.WhyWrongType {
			out.warn(rootTarget, "root-type-wrong-type",
				"StructTreeRoot has a Type entry that is not a PDF name (ISO 32000-1, Table 322).",
				map[string]any{"entry": "Type", "value_kind": si.RootTypeKind})
		} else {
			out.undecided(rootTarget, si.RootTypeWhy,
				"uacheck could not read StructTreeRoot's Type entry.",
				map[string]any{"entry": "Type"})
		}
	}

	// Check invalid kids directly under StructTreeRoot /K.
	for _, bk := range si.RootBadKids {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		reportBadKid(&out, si, bk, true)
	}

	// Check every visited structure element and its content kids.
	for _, elem := range si.Elements {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		judgeElementWellFormed(&out, elem)

		for _, bk := range elem.BadKids {
			reportBadKid(&out, si, bk, false)
		}
		for _, num := range elem.NumericMCIDs {
			judgeNumericMCIDWellFormed(&out, elem, num)
		}
		for _, mcr := range elem.MCRKids {
			judgeMCRWellFormed(&out, elem, mcr)
		}
		for _, objr := range elem.OBJRKids {
			judgeOBJRWellFormed(&out, elem, objr)
		}
	}

	for i, gap := range si.Gaps {
		var target rule.Target
		if gap.Element != nil {
			target = gap.Element.Target(fmt.Sprintf("gap:%d", i+1))
		} else {
			target = si.ContainerTarget("structure-root", fmt.Sprintf("gap:%d", i+1), si.RootRef, i+1)
		}
		out.undecided(target, gap.Reason,
			"Part of the structure tree could not be read here, so there may be structure elements or kids that uacheck did not check.",
			nil)
	}

	return out.finish(), nil
}

func judgeElementWellFormed(out *integrityOutcome, elem *facts.IntegrityElement) {
	target := elem.Target("")
	warned := false
	uncertain := false
	addWarn := func(code, msg string, observed map[string]any) {
		if !warned {
			out.warn(target, code, msg, observed)
			warned = true
		} else {
			out.warnExtra(target, code, msg, observed)
		}
	}
	addUndecided := func(code, msg string, observed map[string]any) {
		uncertain = true
		out.undecided(target, code, msg, observed)
	}

	// Required /P (Table 323: indirect dict ref). Wrong-target /P mismatches
	// are reported by structure-elements-know-their-parent to avoid double-reporting.
	switch {
	case elem.PState == facts.Absent:
		addWarn("element-parent-missing",
			"This structure element is missing its required P entry (ISO 32000-1, Table 323).",
			map[string]any{"entry": "P"})
	case elem.PState == facts.Unknown:
		if elem.PWhy == facts.WhyWrongType {
			addWarn("element-parent-wrong-type",
				"This structure element's P entry is not a dictionary reference (ISO 32000-1, Table 323).",
				map[string]any{"entry": "P", "value_kind": elem.PKind})
		} else {
			addUndecided("element-parent-"+elem.PWhy,
				parentUnknownMessage(elem.PWhy),
				map[string]any{"entry": "P"})
		}
	case elem.PDirect || elem.PRef == nil:
		addWarn("element-parent-not-indirect",
			"This structure element's P entry is a direct dictionary instead of an indirect reference (ISO 32000-1, Table 323).",
			map[string]any{"entry": "P"})
	}

	// Optional /Type (Table 323: if present, must be /StructElem).
	switch {
	case elem.TypeState == facts.Present && elem.TypeName != "StructElem":
		observed := map[string]any{"entry": "Type"}
		setNameFact(observed, "type", elem.TypeName)
		addWarn("element-type-invalid",
			"This structure element's Type entry is not /StructElem (ISO 32000-1, Table 323). Set Type to /StructElem or omit it.",
			observed)
	case elem.TypeState == facts.Unknown:
		if elem.TypeWhy == facts.WhyWrongType {
			addWarn("element-type-wrong-type",
				"This structure element's Type entry is not a PDF name (ISO 32000-1, Table 323).",
				map[string]any{"entry": "Type", "value_kind": elem.TypeKind})
		} else {
			addUndecided("element-type-"+elem.TypeWhy,
				"uacheck could not read this structure element's Type entry.",
				map[string]any{"entry": "Type"})
		}
	}

	// Required /S (Table 323: PDF name).
	switch {
	case elem.SState == facts.Absent:
		addWarn("element-role-missing",
			"This structure element is missing its required S (structure type) entry (ISO 32000-1, Table 323).",
			map[string]any{"entry": "S"})
	case elem.SState == facts.Unknown:
		switch elem.SWhy {
		case facts.WhyWrongType:
			addWarn("element-role-wrong-type",
				"This structure element's S entry is not a PDF name (ISO 32000-1, Table 323).",
				map[string]any{"entry": "S", "value_kind": elem.SKind})
		case facts.WhyLongName:
			addUndecided(facts.WhyLongName,
				"This structure element's S entry exceeds uacheck's 127-byte name limit (ISO 32000-1, Annex C.1).",
				map[string]any{"entry": "S"})
		default:
			addUndecided("element-role-"+elem.SWhy,
				"uacheck could not read this structure element's S entry.",
				map[string]any{"entry": "S"})
		}
	}

	// Optional /Pg (Table 323: indirect reference to a page dictionary).
	switch {
	case elem.PgState == facts.Unknown:
		if elem.PgWhy == facts.WhyWrongType {
			addWarn("element-pg-wrong-type",
				"This structure element's Pg entry is not a page dictionary reference (ISO 32000-1, Table 323).",
				map[string]any{"entry": "Pg", "value_kind": elem.PgKind})
		} else {
			addUndecided("element-pg-"+elem.PgWhy,
				"uacheck could not read this structure element's Pg entry.",
				map[string]any{"entry": "Pg"})
		}
	case elem.PgState == facts.Present && elem.PgDirect:
		addWarn("element-pg-not-indirect",
			"This structure element's Pg entry is a direct dictionary instead of an indirect reference to a page object (ISO 32000-1, Table 323).",
			map[string]any{"entry": "Pg"})
	case elem.PgState == facts.Present && !elem.PgIsPage:
		addWarn("element-pg-not-page",
			"This structure element's Pg entry does not refer to a page dictionary (ISO 32000-1, Table 323).",
			map[string]any{"entry": "Pg"})
	}

	if !warned && !uncertain {
		out.pass()
	}
}

func judgeNumericMCIDWellFormed(out *integrityOutcome, owner *facts.IntegrityElement, num *facts.IntegrityNumericMCID) {
	target := owner.KidTarget(fmt.Sprintf("kid:%d", num.KidIndex), owner.PgPage, int(num.MCID), num.ValidMCID && owner.PgPage > 0)
	warned := false
	uncertain := false
	addWarn := func(code, msg string, observed map[string]any) {
		if !warned {
			out.warn(target, code, msg, observed)
			warned = true
		} else {
			out.warnExtra(target, code, msg, observed)
		}
	}
	if !num.ValidMCID {
		addWarn("mcid-invalid",
			"This marked-content identifier in K is negative or out of range (ISO 32000-1, 14.7.4.2).",
			map[string]any{"mcid": num.MCID})
	}
	switch owner.PgState {
	case facts.Absent:
		addWarn("mcid-missing-page",
			"This structure element contains an integer marked-content identifier in K, but has no Pg entry identifying the page (ISO 32000-1, 14.7.4.2 and Table 323).",
			map[string]any{"entry": "Pg", "mcid": num.MCID})
	case facts.Unknown:
		if owner.PgWhy != facts.WhyWrongType {
			uncertain = true
		}
	}
	if !warned && !uncertain {
		out.pass()
	}
}

func judgeMCRWellFormed(out *integrityOutcome, owner *facts.IntegrityElement, mcr *facts.IntegrityMCR) {
	_, pgNum, _, _, _, _, _ := mcr.EffectivePage()
	hasPageMCID := mcr.StmState == facts.Absent && mcr.MCIDState == facts.Present && mcr.MCIDValid && pgNum > 0
	target := owner.KidTarget(fmt.Sprintf("kid:%d", mcr.KidIndex), pgNum, int(mcr.MCID), hasPageMCID)
	warned := false
	uncertain := false
	addWarn := func(code, msg string, observed map[string]any) {
		if !warned {
			out.warn(target, code, msg, observed)
			warned = true
		} else {
			out.warnExtra(target, code, msg, observed)
		}
	}
	addUndecided := func(code, msg string, observed map[string]any) {
		uncertain = true
		out.undecided(target, code, msg, observed)
	}

	// Required /Type /MCR (Table 324).
	switch {
	case mcr.TypeState == facts.Absent:
		addWarn("mcr-type-missing",
			"This marked-content reference dictionary is missing its required Type entry /MCR (ISO 32000-1, Table 324).",
			map[string]any{"entry": "Type"})
	case mcr.TypeState == facts.Present && mcr.TypeName != "MCR":
		observed := map[string]any{"entry": "Type"}
		setNameFact(observed, "type", mcr.TypeName)
		addWarn("mcr-type-invalid",
			"This marked-content reference dictionary has a Type entry other than /MCR (ISO 32000-1, Table 324).",
			observed)
	case mcr.TypeState == facts.Unknown:
		if mcr.TypeWhy == facts.WhyWrongType {
			addWarn("mcr-type-wrong-type",
				"This marked-content reference dictionary's Type entry is not a PDF name (ISO 32000-1, Table 324).",
				map[string]any{"entry": "Type", "value_kind": mcr.TypeKind})
		} else {
			addUndecided("mcr-type-"+mcr.TypeWhy,
				"uacheck could not read this marked-content reference dictionary's Type entry.",
				map[string]any{"entry": "Type"})
		}
	}

	// Required /MCID integer >= 0 (Table 324).
	switch {
	case mcr.MCIDState == facts.Absent:
		addWarn("mcr-mcid-missing",
			"This marked-content reference dictionary is missing its required integer MCID entry (ISO 32000-1, Table 324).",
			map[string]any{"entry": "MCID"})
	case mcr.MCIDState == facts.Unknown:
		if mcr.MCIDWhy == facts.WhyWrongType {
			addWarn("mcr-mcid-wrong-type",
				"This marked-content reference dictionary's MCID entry is not an integer (ISO 32000-1, Table 324).",
				map[string]any{"entry": "MCID", "value_kind": mcr.MCIDKind})
		} else {
			addUndecided("mcr-mcid-"+mcr.MCIDWhy,
				"uacheck could not read this marked-content reference dictionary's MCID entry.",
				map[string]any{"entry": "MCID"})
		}
	case !mcr.MCIDValid:
		addWarn("mcr-mcid-invalid",
			"This marked-content reference dictionary's MCID entry is negative or out of range (ISO 32000-1, Table 324).",
			map[string]any{"entry": "MCID", "mcid": mcr.MCID})
	}

	// Optional /Stm (indirect ref to stream, Table 324).
	switch {
	case mcr.StmState == facts.Unknown:
		if mcr.StmWhy == facts.WhyWrongType {
			addWarn("mcr-stm-wrong-type",
				"This marked-content reference dictionary's Stm entry is not a content stream (ISO 32000-1, Table 324).",
				map[string]any{"entry": "Stm", "value_kind": mcr.StmKind})
		} else {
			addUndecided("mcr-stm-"+mcr.StmWhy,
				"uacheck could not read this marked-content reference dictionary's Stm entry.",
				map[string]any{"entry": "Stm"})
		}
	case mcr.StmState == facts.Present && mcr.StmDirect:
		addWarn("mcr-stm-not-indirect",
			"This marked-content reference dictionary's Stm entry is not an indirect reference (ISO 32000-1, Table 324).",
			map[string]any{"entry": "Stm"})
	}

	// /Pg on MCR (Table 324: indirect ref to page dict; required if owning element has no Pg and MCR has no Stm).
	switch {
	case mcr.PgState == facts.Unknown:
		if mcr.PgWhy == facts.WhyWrongType {
			addWarn("mcr-pg-wrong-type",
				"This marked-content reference dictionary's Pg entry is not a page dictionary reference (ISO 32000-1, Table 324).",
				map[string]any{"entry": "Pg", "value_kind": mcr.PgKind})
		} else {
			addUndecided("mcr-pg-"+mcr.PgWhy,
				"uacheck could not read this marked-content reference dictionary's Pg entry.",
				map[string]any{"entry": "Pg"})
		}
	case mcr.PgState == facts.Present && mcr.PgDirect:
		addWarn("mcr-pg-not-indirect",
			"This marked-content reference dictionary's Pg entry is a direct dictionary instead of an indirect reference to a page object (ISO 32000-1, Table 324).",
			map[string]any{"entry": "Pg"})
	case mcr.PgState == facts.Present && !mcr.PgIsPage:
		addWarn("mcr-pg-not-page",
			"This marked-content reference dictionary's Pg entry does not refer to a page dictionary (ISO 32000-1, Table 324).",
			map[string]any{"entry": "Pg"})
	case mcr.PgState == facts.Absent && owner.PgState == facts.Absent && mcr.StmState == facts.Absent:
		addWarn("mcr-missing-page",
			"This marked-content reference has no Pg entry on either the MCR or its structure element (ISO 32000-1, Table 324).",
			map[string]any{"entry": "Pg"})
	case mcr.PgState == facts.Absent && owner.PgState == facts.Unknown && owner.PgWhy != facts.WhyWrongType && mcr.StmState == facts.Absent:
		uncertain = true
	}

	if !warned && !uncertain {
		out.pass()
	}
}

func judgeOBJRWellFormed(out *integrityOutcome, owner *facts.IntegrityElement, objr *facts.IntegrityOBJR) {
	target := owner.KidTarget(fmt.Sprintf("kid:%d", objr.KidIndex), objr.EffectivePageNumber(), 0, false)
	warned := false
	uncertain := false
	addWarn := func(code, msg string, observed map[string]any) {
		if !warned {
			out.warn(target, code, msg, observed)
			warned = true
		} else {
			out.warnExtra(target, code, msg, observed)
		}
	}
	addUndecided := func(code, msg string, observed map[string]any) {
		uncertain = true
		out.undecided(target, code, msg, observed)
	}

	// Required /Type /OBJR (Table 325).
	switch {
	case objr.TypeState == facts.Absent:
		addWarn("objr-type-missing",
			"This object reference dictionary is missing its required Type entry /OBJR (ISO 32000-1, Table 325).",
			map[string]any{"entry": "Type"})
	case objr.TypeState == facts.Present && objr.TypeName != "OBJR":
		observed := map[string]any{"entry": "Type"}
		setNameFact(observed, "type", objr.TypeName)
		addWarn("objr-type-invalid",
			"This object reference dictionary has a Type entry other than /OBJR (ISO 32000-1, Table 325).",
			observed)
	case objr.TypeState == facts.Unknown:
		if objr.TypeWhy == facts.WhyWrongType {
			addWarn("objr-type-wrong-type",
				"This object reference dictionary's Type entry is not a PDF name (ISO 32000-1, Table 325).",
				map[string]any{"entry": "Type", "value_kind": objr.TypeKind})
		} else {
			addUndecided("objr-type-"+objr.TypeWhy,
				"uacheck could not read this object reference dictionary's Type entry.",
				map[string]any{"entry": "Type"})
		}
	}

	// Required /Obj (indirect reference to referenced object, Table 325).
	switch {
	case objr.ObjState == facts.Absent:
		addWarn("objr-obj-missing",
			"This object reference dictionary is missing its required Obj entry (ISO 32000-1, Table 325).",
			map[string]any{"entry": "Obj"})
	case objr.ObjState == facts.Unknown:
		addUndecided("objr-obj-"+objr.ObjWhy,
			"uacheck could not read this object reference dictionary's Obj entry.",
			map[string]any{"entry": "Obj"})
	case objr.ObjDirect || objr.ObjRef == nil:
		addWarn("objr-obj-not-indirect",
			"This object reference dictionary's Obj entry is not an indirect reference (ISO 32000-1, Table 325).",
			map[string]any{"entry": "Obj", "value_kind": objr.ObjKind})
	case objr.ObjKind != "dictionary" && objr.ObjKind != "stream":
		addWarn("objr-obj-wrong-type",
			"This object reference dictionary's Obj entry does not refer to a PDF dictionary or stream object (ISO 32000-1, 14.7.4.3 and Table 325).",
			map[string]any{"entry": "Obj", "value_kind": objr.ObjKind})
	}

	// Optional /Pg (indirect ref to page dict, Table 325).
	switch {
	case objr.PgState == facts.Unknown:
		if objr.PgWhy == facts.WhyWrongType {
			addWarn("objr-pg-wrong-type",
				"This object reference dictionary's Pg entry is not a page dictionary reference (ISO 32000-1, Table 325).",
				map[string]any{"entry": "Pg", "value_kind": objr.PgKind})
		} else {
			addUndecided("objr-pg-"+objr.PgWhy,
				"uacheck could not read this object reference dictionary's Pg entry.",
				map[string]any{"entry": "Pg"})
		}
	case objr.PgState == facts.Present && objr.PgDirect:
		addWarn("objr-pg-not-indirect",
			"This object reference dictionary's Pg entry is a direct dictionary instead of an indirect reference to a page object (ISO 32000-1, Table 325).",
			map[string]any{"entry": "Pg"})
	case objr.PgState == facts.Present && !objr.PgIsPage:
		addWarn("objr-pg-not-page",
			"This object reference dictionary's Pg entry does not refer to a page dictionary (ISO 32000-1, Table 325).",
			map[string]any{"entry": "Pg"})
	}

	if !warned && !uncertain {
		out.pass()
	}
}

func reportBadKid(out *integrityOutcome, si *facts.StructureIntegrity, bk *facts.IntegrityBadKid, underRoot bool) {
	var target rule.Target
	if bk.Owner != nil {
		target = bk.Owner.Target(fmt.Sprintf("kid:%d", bk.KidIndex))
	} else {
		target = si.ContainerTarget("structure-root", fmt.Sprintf("kid:%d", bk.KidIndex), bk.Ref, bk.KidIndex+1)
	}

	if bk.Why == facts.WhyKidLoop {
		out.warn(target, "structure-tree-cycle",
			"This K entry creates a circular reference in the structure tree (ISO 32000-1, 14.7.2). Remove the circular reference so the structure tree is acyclic.",
			map[string]any{"entry": "K"})
		return
	}
	if bk.Why != "" {
		// Unreadable/missing/duplicate-key kid is already covered by si.Gaps.
		return
	}
	if underRoot {
		observed := map[string]any{"entry": "K", "value_kind": bk.Kind}
		if bk.DictType != "" {
			setNameFact(observed, "type", bk.DictType)
		}
		out.warn(target, "root-kid-not-element",
			"StructTreeRoot's K entry contains a kid that is not a structure element dictionary (ISO 32000-1, Table 322).",
			observed)
		return
	}
	if bk.Kind == "dictionary" && bk.DictType != "" {
		observed := map[string]any{"entry": "Type"}
		setNameFact(observed, "type", bk.DictType)
		out.warn(target, "kid-type-invalid",
			"This kid dictionary in K has an unrecognised Type entry (expected /StructElem, /MCR, or /OBJR per ISO 32000-1, Table 323).",
			observed)
		return
	}
	if bk.Kind == "dictionary" && bk.DictTypeKind != "" {
		out.warn(target, "kid-type-wrong-type",
			"This kid dictionary in K has a Type entry that is not a PDF name (ISO 32000-1, Table 323).",
			map[string]any{"entry": "Type", "value_kind": bk.DictTypeKind})
		return
	}
	out.warn(target, "kid-invalid-type",
		"This structure element's K entry contains an entry that is not a valid kid (expected a structure element, MCR, OBJR, or integer MCID per ISO 32000-1, Table 323).",
		map[string]any{"entry": "K", "value_kind": bk.Kind})
}

func parentUnknownMessage(why string) string {
	switch why {
	case facts.WhyDuplicateKey:
		return "This structure element contains more than one P entry, so its effective parent is ambiguous."
	case facts.WhyMissing:
		return "This structure element's P entry refers to a missing object, so uacheck could not verify its parent."
	default:
		return "This structure element's P entry could not be read, so uacheck could not verify its parent."
	}
}

type integrityOutcome struct {
	result rule.Result
	doubts int
}

func (o *integrityOutcome) pass() { o.result.Counts.Passed++ }

func (o *integrityOutcome) warn(target rule.Target, code, message string, observed map[string]any) {
	o.result.Counts.Warned++
	o.warnExtra(target, code, message, observed)
}

func (o *integrityOutcome) warnExtra(target rule.Target, code, message string, observed map[string]any) {
	o.result.Findings = append(o.result.Findings, rule.Finding{
		RuleID:  o.result.RuleID,
		Outcome: rule.OutcomeWarn,
		Code:    code,
		Message: message,
		Facts:   observed,
		Target:  target,
	})
}

func (o *integrityOutcome) undecided(target rule.Target, code, message string, observed map[string]any) {
	if o.doubts >= maxDoubts {
		o.result.Drop(rule.OutcomeUndecided, 1)
		return
	}
	o.doubts++
	o.result.Findings = append(o.result.Findings, rule.Finding{
		RuleID:  o.result.RuleID,
		Outcome: rule.OutcomeUndecided,
		Code:    code,
		Message: message,
		Facts:   observed,
		Target:  target,
	})
}

func (o *integrityOutcome) reportRootUnknown(si *facts.StructureIntegrity, concern string) {
	var target rule.Target
	var subject, entry, why string
	if si.CatalogUnknown {
		subject, entry, why = "the document catalog", "Catalog", si.CatalogWhy
		target = si.ContainerTarget("catalog", "root", si.CatalogRef, 1)
	} else {
		subject, entry, why = "the catalog StructTreeRoot entry", "StructTreeRoot", si.RootWhy
		target = si.ContainerTarget("structure-root", "root", si.RootRef, 1)
	}
	observed := map[string]any{"entry": entry}
	var cause string
	switch why {
	case facts.WhyMissing:
		cause = "A reference names an object that uacheck could not find."
	case facts.WhyWrongType:
		cause = "The value is not a dictionary."
		if si.RootKind != "" {
			observed["value_kind"] = si.RootKind
		}
	case facts.WhyDuplicateKey:
		cause = "The dictionary contains more than one " + entry + " entry."
	default:
		cause = "The object may be unreadable, or references may loop or exceed the limit of 32 in a row."
	}
	o.undecided(target, why, "uacheck could not read "+subject+", so it could not determine "+concern+". "+cause, observed)
}

func (o *integrityOutcome) finish() rule.Result {
	r := o.result
	switch {
	case r.Counts.Warned > 0:
		r.Outcome = rule.OutcomeWarn
	case len(r.Findings) > 0 || r.Dropped[rule.OutcomeUndecided] > 0:
		r.Outcome = rule.OutcomeUndecided
	case r.Counts.Passed > 0:
		r.Outcome = rule.OutcomePass
	default:
		r.Outcome = rule.OutcomeNotApplicable
	}
	return r
}
