package pdf

import (
	"strings"
	"testing"
)

func TestNavigationEdgeCases(t *testing.T) {
	t.Run("geometry-slot-identity", func(t *testing.T) {
		_, f := navigationRead(t, navigationObjects(), true)
		for _, g := range f.Pages[0].Geometry {
			if *g.Ref != *slotRef(*g.Slot) {
				t.Errorf("path=%s node_ref=%+v slot_ref=%+v", g.Path, g.Ref, slotRef(*g.Slot))
			}
		}
	})
	t.Run("no-destinations-name-tree", func(t *testing.T) {
		o := navigationObjects()
		o[0] = strings.Replace(o[0], " /Names << /Dests 11 0 R >>", " /Names << /JavaScript 11 0 R >>", 1)
		_, f := navigationRead(t, o, true)
		t.Logf("complete=%v complete_context=%v root=%s diagnostics=%v", f.Complete, f.CompleteContext, f.NameTreeRoot.State, f.Diagnostics)
	})
	t.Run("context-alias-cycle", func(t *testing.T) {
		o := navigationObjects()
		o[0] = strings.Replace(o[0], "/Type /Catalog", "/Type /Catalog /Custom 12 0 R", 1)
		o = append(o, "13 0 R", "12 0 R")
		_, f := navigationRead(t, o, false)
		t.Logf("complete=%v diagnostics=%v", f.Complete, f.Diagnostics)
	})
	t.Run("absent-annotation-parent-tree", func(t *testing.T) {
		o := navigationObjects()
		o[5] = strings.Replace(o[5], " << /Type /OBJR /Obj 7 0 R /Pg 3 0 R >>", "", 1)
		_, f := navigationRead(t, o, true)
		if len(f.Annotations[0].ParentTreePaths) != 1 {
			t.Errorf("complete=%v parent_tree_paths=%v, want one retained key match", f.Complete, f.Annotations[0].ParentTreePaths)
		}
	})
	t.Run("fitr-null-target", func(t *testing.T) {
		o := navigationObjects()
		o[6] = strings.Replace(o[6], "/Dest (named)", "/Dest [null /Fit]", 1)
		_, f := navigationRead(t, o, false)
		t.Logf("complete=%v destinations=%+v", f.Complete, f.Destinations)
	})
}
