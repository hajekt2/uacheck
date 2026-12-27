package pdftest

import (
	"fmt"
	"strings"
)

// WorkCeilingStructureObjects authors a flat structure tree of n typed children
// under one root, with an indirect role map. Reaching roles() is observable
// through the RoleMap slot, and the flat tree keeps the node count well below
// the 10,000 graph-node ceiling. Tests size it against a graph work budget: 3,500
// children for about 137,000 charges (above the loading budget) and 7,000 children for
// about 273,000 charges (above twice the loading budget, and above the default ceiling
// when the read limits are 20,000 nodes).
func WorkCeilingStructureObjects(n int) []string {
	children := make([]string, n)
	for i := range children {
		children[i] = fmt.Sprintf("%d 0 R", i+5)
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [" + strings.Join(children, " ") + "] /RoleMap << /Probe /Span >> >>",
	}
	for i := 0; i < n; i++ {
		objects = append(objects, "<< /Type /StructElem /S /Probe /P 4 0 R /Pg 3 0 R >>")
	}
	return objects
}
