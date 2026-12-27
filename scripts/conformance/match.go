package main

import (
	"slices"

	"ua1.dev/uacheck/internal/rule"
)

// A corpus file or veraPDF test is normally covered by the rules that cite its
// clause. conditionsByTest lists the exceptions: the rules are then chosen by
// Matterhorn condition.
var conditionsByTest = []struct {
	clause     string
	tests      []int // empty means every test of the clause
	conditions []string
}{
	// Clause 7.2 is headed "Text", but the test files under it also cover how
	// elements nest. Table and list rules cite 7.5 and 7.6 instead.
	{"7.2", []int{2, 21, 22, 23, 24, 25, 29, 30, 31, 32, 33, 34}, []string{"11-001", "11-002", "11-003", "11-004", "11-005", "11-006"}},
	{"7.2", []int{3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 36, 37, 38, 39, 41, 42, 43}, []string{"09-004"}},
	{"7.2", []int{17, 18, 19, 20, 40}, []string{"09-005"}},
	{"7.2", []int{26, 27, 28}, []string{"09-006"}},
	// The file attachment annotation files of 7.18.7 are decided by the rule for
	// embedded file names, which cites 7.11 and carries condition 28-016.
	{"7.18.7", nil, []string{"28-016"}},
}

// coveringFile returns the conformance rules that answer the label of a file.
// The defect set names conditions itself. There a rule with conditions covers a
// file that shares one, and a rule without covers the files of its clause.
func coveringFile(defs []rule.Definition, f file) []string {
	if f.Corpus != corpusDefects {
		return covering(defs, f.Clause, f.Test)
	}
	var ids []string
	for _, def := range defs {
		match := def.Clause == f.Clause
		if len(def.Conditions) > 0 {
			match = slices.ContainsFunc(def.Conditions, func(c string) bool { return slices.Contains(f.Conditions, c) })
		}
		if match && def.Category == rule.Conformance {
			ids = append(ids, def.ID)
		}
	}
	return ids
}

// covering returns the conformance rules that answer one clause and test.
func covering(defs []rule.Definition, clause string, test int) []string {
	var conditions []string
	for _, row := range conditionsByTest {
		if row.clause == clause && (len(row.tests) == 0 || slices.Contains(row.tests, test)) {
			conditions = row.conditions
			break
		}
	}
	var ids []string
	for _, def := range defs {
		if def.Category != rule.Conformance {
			continue
		}
		match := def.Clause == clause
		if conditions != nil {
			match = slices.ContainsFunc(def.Conditions, func(c string) bool { return slices.Contains(conditions, c) })
		}
		if match {
			ids = append(ids, def.ID)
		}
	}
	return ids
}
