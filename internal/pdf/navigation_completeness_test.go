package pdf

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestNavigationGeometryProvenance(t *testing.T) {
	objects := navigationObjects()
	objects[1] = strings.Replace(objects[1], "/Count 1 /Kids [3 0 R]", "/Count 2 /Kids [3 0 R 12 0 R]", 1)
	objects = append(objects, "<< /Type /Page /Parent 2 0 R /Resources << >> >>")
	_, f := navigationRead(t, objects, true)
	if !f.CompleteContext {
		t.Fatal(f.Diagnostics, f.ContextDiagnostics)
	}
	for _, page := range f.Pages {
		for _, node := range page.Geometry {
			if node.Slot == nil || !reflect.DeepEqual(node.Ref, slotRef(*node.Slot)) || !reflect.DeepEqual(node.Source, slotSource(*node.Slot)) || node.Source.Object != node.Ref.Object {
				t.Fatalf("geometry provenance disagrees: %+v", node)
			}
		}
	}
}

func TestNavigationIndependentCompleteness(t *testing.T) {
	for _, mutation := range []string{"unsupported-image", "context-depth", "context-work", "context-cycle", "content-limit", "font-partial", "structure-partial", "no-content", "no-structure"} {
		t.Run(mutation, func(t *testing.T) {
			objects := navigationObjects()
			switch mutation {
			case "unsupported-image":
				objects[0] = strings.Replace(objects[0], "/Type /Catalog", "/Type /Catalog /Extra 12 0 R", 1)
				objects = append(objects, pdftest.Stream("/Type /XObject /Subtype /Image /Filter /DCTDecode", "owned undecoded image"))
			case "context-depth":
				objects[0] = strings.Replace(objects[0], "/Type /Catalog", "/Type /Catalog /Extra 12 0 R", 1)
				for i := 12; i < 90; i++ {
					objects = append(objects, fmt.Sprintf("<< /Next %d 0 R >>", i+1))
				}
				objects = append(objects, "<< >>")
			case "context-work":
				objects[0] = strings.Replace(objects[0], "/Type /Catalog", "/Type /Catalog /Extra 12 0 R", 1)
				objects = append(objects, "["+strings.Repeat("0 ", 3000)+"]")
			case "context-cycle":
				objects[0] = strings.Replace(objects[0], "/Type /Catalog", "/Type /Catalog /Extra 12 0 R", 1)
				objects = append(objects, "13 0 R", "12 0 R")
			}
			d, err := Read(t.Context(), pdftest.Serialize(objects))
			if err != nil {
				t.Fatal(err)
			}
			if err = d.VerifyNoRepair(t.Context()); err != nil {
				t.Fatal(err)
			}
			s, err := d.StructureSyntax(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			c, err := d.ContentSyntax(t.Context(), s)
			if err != nil {
				t.Fatal(err)
			}
			switch mutation {
			case "content-limit":
				c, err = d.ContentSyntaxWithLimits(t.Context(), s, ContentLimits{Depth: 64, Events: 1, Work: 100000, Bytes: 64 << 20})
				if err != nil {
					t.Fatal(err)
				}
				if c.Complete {
					t.Fatal("content limit did not stop")
				}
			case "font-partial":
				c.Fonts.Complete = false
			case "structure-partial":
				s.Complete = false
			case "no-content":
				c = nil
			case "no-structure":
				s = nil
			}
			limits := GraphLimits{Depth: 64, Nodes: 10000, Work: 100000}
			if mutation == "context-work" {
				limits.Work = 10000
			}
			f, err := d.NavigationSyntaxWithLimits(t.Context(), s, c, limits)
			if err != nil {
				t.Fatal(err)
			}
			if !f.Complete || f.CompleteContext {
				t.Fatalf("navigation complete=%v full context=%v diagnostics=%v / %v / %v", f.Complete, f.CompleteContext, f.Diagnostics, f.JoinDiagnostics, f.ContextDiagnostics)
			}
			contextGap := strings.HasPrefix(mutation, "context-") || mutation == "unsupported-image"
			if f.SourceContextComplete == contextGap {
				t.Fatalf("source closure=%v diagnostics=%v", f.SourceContextComplete, f.ContextDiagnostics)
			}
			joinGap := mutation == "content-limit" || mutation == "structure-partial" || mutation == "no-content" || mutation == "no-structure"
			if f.JoinsComplete == joinGap {
				t.Fatalf("joins=%v diagnostics=%v", f.JoinsComplete, f.JoinDiagnostics)
			}
			for _, join := range f.ContentLinks {
				if join.Conclusive == joinGap {
					t.Fatal("join conclusiveness", join)
				}
			}
			if mutation == "unsupported-image" {
				found := false
				for _, o := range f.Context {
					if ref := slotRef(o.Slot); ref != nil && ref.Object == 12 {
						found = o.PayloadState == "unavailable"
					}
				}
				if !found {
					t.Fatal("unsupported image payload missing")
				}
			}
		})
	}
}

func TestNavigationParentTreeWithoutOBJR(t *testing.T) {
	for _, raw := range []string{"7 0 R", "<< /Subtype /Link /StructParent 1 /Rect [0 0 1 1] >>"} {
		objects := navigationObjects()
		objects[5] = strings.Replace(objects[5], " << /Type /OBJR /Obj 7 0 R /Pg 3 0 R >>", "", 1)
		objects[2] = strings.Replace(objects[2], "/Annots [7 0 R]", "/Annots ["+raw+"]", 1)
		d, f := navigationRead(t, objects, true)
		if !f.CompleteContext || len(f.OBJRs) != 0 || len(f.Annotations[0].ParentTreePaths) != 1 {
			t.Fatal(f.Diagnostics, f.Annotations)
		}
		s, _ := d.StructureSyntax(t.Context())
		f, err := d.NavigationSyntax(t.Context(), s, nil)
		if err != nil || f.JoinsComplete || f.CompleteContext || len(f.Annotations[0].ParentTreePaths) != 1 {
			t.Fatal(f, err)
		}
	}
}

func TestNavigationUnownedOBJRIsInconclusive(t *testing.T) {
	objects := navigationObjects()
	objects[3] = "<< /Type /StructTreeRoot /K << /Type /OBJR /Obj 7 0 R /Pg 3 0 R >> >>"
	objects[7] = pdftest.Stream("", "")
	_, f := navigationRead(t, objects, true)
	if !f.Complete || !f.SourceContextComplete || f.JoinsComplete || f.CompleteContext || len(f.OBJRs) != 1 || f.OBJRs[0].Conclusive {
		t.Fatal(f.Complete, f.SourceContextComplete, f.JoinsComplete, f.CompleteContext, f.Diagnostics, f.JoinDiagnostics, f.OBJRs)
	}
}
