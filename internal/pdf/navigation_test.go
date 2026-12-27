package pdf

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"bytes"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func navigationObjects() []string {
	stream := "/Link << /MCID 0 >> BDC EMC"
	return []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /Dests << /Legacy [3 0 R /XYZ null 10 0] >> /Names << /Dests 11 0 R >> >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] /MediaBox [0 0 100 100] /Rotate 90 >>",
		"<< /Type /Page /Parent 2 0 R /Resources << >> /Contents 8 0 R /Annots [7 0 R] /StructParents 0 >>",
		"<< /Type /StructTreeRoot /K 5 0 R /ParentTree 10 0 R >>",
		"<< /Type /StructElem /S /Document /P 4 0 R /K 6 0 R >>",
		"<< /Type /StructElem /S /Link /P 5 0 R /Pg 3 0 R /K [0 << /Type /OBJR /Obj 7 0 R /Pg 3 0 R >>] >>",
		"<< /Type /Annot /Subtype /Link /Rect [0 0 50 20] /StructParent 1 /A << /S /GoTo /D /Legacy /Next null >> /Dest (named) /Unknown null >>",
		pdftest.Stream("", stream),
		"null",
		"<< /Nums [0 [6 0 R] 1 6 0 R] >>",
		"<< /Names [(named) [3 0 R /Fit]] /Limits [(named) (named)] >>",
	}
}

func navigationRead(t *testing.T, objects []string, certify bool) (*Document, *NavigationFacts) {
	t.Helper()
	d, err := Read(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	if certify {
		if err = d.VerifyNoRepair(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	s, err := d.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	c, err := d.ContentSyntax(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	f, err := d.NavigationSyntax(t.Context(), s, c)
	if err != nil {
		t.Fatal(err)
	}
	return d, f
}

func TestNavigationIdentityAndDestinations(t *testing.T) {
	d, f := navigationRead(t, navigationObjects(), true)
	if !f.Complete || !f.CompleteContext {
		t.Fatalf("facts=%+v structure=%+v", f, d.Facts)
	}
	if f.Schema != "navigation-2" || f.HeaderVersion != "1.7" {
		t.Fatal(f.Schema, f.HeaderVersion)
	}
	if len(f.Annotations) != 1 || len(f.OBJRs) != 1 || f.OBJRs[0].Annotation == nil || *f.OBJRs[0].Annotation != 0 || !f.OBJRs[0].Conclusive {
		t.Fatal(f.OBJRs, f.Annotations)
	}
	a := f.Annotations[0]
	if a.Slot.Form != "reference" || slotRef(a.Slot).Object != 7 || slotSource(a.Slot).Offset == nil || a.Fields["Unknown"].State != "null" || a.Fields["P"].State != "absent" || len(a.ParentTreePaths) != 1 || len(a.PagePaths) != 1 {
		t.Fatal(a)
	}
	if len(f.ContentLinks) != 1 || !f.ContentLinks[0].Conclusive || !reflect.DeepEqual(f.ContentLinks[0].Annotations, []int{0}) {
		t.Fatal(f.ContentLinks)
	}
	if len(f.NameTree) != 1 || len(f.Named) != 2 {
		t.Fatal(f.NameTree, f.Named)
	}
	for _, dest := range f.Destinations {
		if !reflect.DeepEqual(dest.TargetPages, []int{0}) {
			t.Fatal(dest)
		}
	}
	geometry := f.Pages[0].Geometry
	if len(geometry) != 2 || geometry[0].Fields["MediaBox"].State != "absent" || geometry[1].Fields["MediaBox"].State != "present" || geometry[0].Fields["Rotate"].State != "absent" {
		t.Fatal(geometry)
	}
	stream := false
	for _, o := range f.Context {
		if o.PayloadState == "decoded" {
			stream = true
			if !bytes.Equal(o.Payload, []byte("/Link << /MCID 0 >> BDC EMC")) {
				t.Fatal(o)
			}
		}
	}
	if !stream || len(f.Trailers) != 1 {
		t.Fatal(f.Context, f.Trailers)
	}
	// Differential adapter check: compare the annotation key set and its raw
	// destination shape against a fresh pinned parser read, not the graph cache.
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationStrict
	cpu, err := api.ReadContext(t.Context(), bytes.NewReader(pdftest.Serialize(navigationObjects())), conf)
	if err != nil {
		t.Fatal(err)
	}
	ann, err := cpu.DereferenceDict(*types.NewIndirectRef(7, 0))
	if err != nil {
		t.Fatal(err)
	}
	for key := range ann {
		if _, ok := a.Fields[key]; !ok {
			t.Fatalf("missing key %s", key)
		}
	}
	if len(a.Fields) != 8 {
		t.Fatal(len(a.Fields), len(ann))
	} // Physical null Unknown and absent P survive parser normalization.
}

func TestNavigationSourceStatesAndMutation(t *testing.T) {
	mutations := []struct {
		name                string
		object              int
		before, after, code string
	}{
		{"null-subtype", 6, "/Subtype /Link", "/Subtype null", "annotation_subtype_unavailable"},
		{"wrong-subtype", 6, "/Subtype /Link", "/Subtype 1", "wrong_type"},
		{"wrong-action", 6, "/A << /S /GoTo /D /Legacy /Next null >>", "/A true", "wrong_type"},
		{"wrong-dest", 6, "/Dest (named)", "/Dest true", "wrong_type"},
		{"short-rect", 6, "/Rect [0 0 50 20]", "/Rect [0]", "annotation_rect_malformed"},
		{"nonpage-target", 0, "[3 0 R /XYZ", "[5 0 R /XYZ", "destination_page_unresolved"},
		{"dangling-target", 0, "[3 0 R /XYZ", "[99 1 R /XYZ", "dangling_reference"},
		{"wrong-generation", 0, "[3 0 R /XYZ", "[3 1 R /XYZ", "dangling_reference"},
		{"bad-operand", 0, "/XYZ null 10 0", "/XYZ null (x) 0", "destination_operand_malformed"},
		{"bad-arity", 0, "/XYZ null 10 0", "/XYZ null 10", "destination_mode_or_arity"},
		{"bad-mode", 0, "/XYZ null 10 0", "/Bogus null 10 0", "destination_mode_or_arity"},
		{"missing-name", 6, "/Dest (named)", "/Dest (missing)", "named_destination_unresolved"},
		{"duplicate-name", 10, "/Names [(named) [3 0 R /Fit]]", "/Names [(named) [3 0 R /Fit] (named) [3 0 R /Fit]]", "name_tree_duplicate_key"},
		{"odd-name", 10, "/Names [(named) [3 0 R /Fit]]", "/Names [(named)]", "name_tree_odd_names"},
		{"wrong-name-key", 10, "/Names [(named) [3 0 R /Fit]]", "/Names [true [3 0 R /Fit]]", "wrong_type"},
		{"name-tree-cycle", 10, "/Names [(named) [3 0 R /Fit]]", "/Kids [11 0 R]", "name_tree_repeated_node"},
		{"unresolved-objr", 5, "/Obj 7 0 R", "/Obj 99 0 R", "dangling_reference"},
		{"null-objr", 5, "/Obj 7 0 R", "/Obj null", "objr_annotation_unavailable"},
	}
	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			objects := navigationObjects()
			objects[m.object] = strings.Replace(objects[m.object], m.before, m.after, 1)
			_, f := navigationRead(t, objects, false)
			if f.Complete {
				t.Fatal("mutation falsely complete")
			}
			found := false
			for _, d := range f.Diagnostics {
				found = found || d.Code == m.code
			}
			if !found {
				t.Fatalf("missing %s: %+v", m.code, f.Diagnostics)
			}
		})
	}
}

func TestNavigationNoRepairAndLimits(t *testing.T) {
	d, f := navigationRead(t, navigationObjects(), false)
	if !f.Complete || f.Certificate || f.CompleteContext {
		t.Fatal(f)
	}
	s, _ := d.StructureSyntax(t.Context())
	c, _ := d.ContentSyntax(t.Context(), s)
	for _, limits := range []GraphLimits{{Depth: 1, Nodes: 1000, Work: 10000}, {Depth: 64, Nodes: 1, Work: 10000}, {Depth: 64, Nodes: 1000, Work: 1}} {
		f, err := d.NavigationSyntaxWithLimits(t.Context(), s, c, limits)
		if err != nil {
			t.Fatal(err)
		}
		if f.Complete || f.CompleteContext {
			t.Fatal("limit falsely complete", limits)
		}
		for _, j := range f.ContentLinks {
			if j.Conclusive {
				t.Fatal("partial conclusive")
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.NavigationSyntax(ctx, s, c); err != context.Canceled {
		t.Fatal(err)
	}
	d.Structure, d.Content, d.Navigation = s, c, f
	if err := d.VerifyNoRepair(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d.Structure != nil || d.Content != nil || d.Navigation != nil {
		t.Fatal("stale pre-certificate observations")
	}
}

func FuzzNavigation(f *testing.F) {
	for _, value := range []string{"null", "true", "99 0 R", "<< /S /GoTo /D [3 0 R /Fit] >>", "<< /Names [(a) null] >>"} {
		f.Add(value)
	}
	f.Fuzz(func(t *testing.T, value string) {
		if len(value) > 4096 {
			t.Skip()
		}
		objects := navigationObjects()
		objects[6] = "<< /Subtype /Link /Rect [0 0 1 1] /Dest " + value + " >>"
		d, err := Read(t.Context(), pdftest.Serialize(objects))
		if err != nil {
			return
		}
		s, err := d.StructureSyntax(t.Context())
		if err != nil {
			return
		}
		c, err := d.ContentSyntax(t.Context(), s)
		if err != nil {
			return
		}
		facts, err := d.NavigationSyntaxWithLimits(t.Context(), s, c, GraphLimits{Depth: 16, Nodes: 1000, Work: 5000})
		if err == nil {
			if _, err := json.Marshal(facts); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestNavigationRepresentationsAndDirectIdentity(t *testing.T) {
	original := pdftest.Serialize(navigationObjects())
	for _, compressed := range []bool{false, true} {
		conf := model.NewStatelessConfiguration()
		conf.ValidationMode = model.ValidationStrict
		conf.WriteXRefStream, conf.WriteObjectStream = true, compressed
		cpu, err := api.ReadContext(t.Context(), bytes.NewReader(original), conf)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := api.WriteContext(t.Context(), cpu, &out); err != nil {
			t.Fatal(err)
		}
		d, err := ReadStructure(t.Context(), out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if !d.Navigation.Complete || len(d.Navigation.OBJRs) != 1 || d.Navigation.OBJRs[0].Annotation == nil {
			t.Fatal(d.Navigation.Diagnostics)
		}
		a := d.Navigation.Annotations[*d.Navigation.OBJRs[0].Annotation]
		if slotRef(a.Slot) == nil || slotSource(a.Slot) == nil || (compressed && slotSource(a.Slot).Stream == nil) {
			t.Fatal(a.Slot)
		}
	}
	encrypted, err := pdftest.EncryptWithRC4Passwords(t.Context(), original, "", "owned-owner")
	if err != nil {
		t.Fatal(err)
	}
	d, err := ReadStructure(t.Context(), encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Navigation.Complete || string(d.Navigation.Annotations[0].Fields["Dest"].Value.Bytes) != "named" {
		t.Fatal(d.Navigation.Diagnostics)
	}
	o := navigationObjects()
	o[5] = strings.Replace(o[5], "/Obj 7 0 R", "/Obj << /Subtype /Link /Rect [0 0 1 1] /Dest [3 0 R /Fit] >>", 1)
	_, f := navigationRead(t, o, false)
	if !f.Complete || len(f.Annotations) != 2 || f.OBJRs[0].Annotation == nil || *f.OBJRs[0].Annotation != 1 || f.OBJRs[0].Object.Form != "direct" {
		t.Fatal(f.OBJRs, f.Diagnostics)
	}
}

func TestNavigationForwardPageAndAmbiguousNames(t *testing.T) {
	o := navigationObjects()
	o[1] = "<< /Type /Pages /Count 2 /Kids [3 0 R 12 0 R] /MediaBox [0 0 100 100] >>"
	o = append(o, "<< /Type /Page /Parent 2 0 R /Resources << >> >>")
	o[0] = strings.Replace(o[0], "[3 0 R /XYZ", "[12 0 R /XYZ", 1)
	_, f := navigationRead(t, o, false)
	if !f.Complete {
		t.Fatal(f.Diagnostics)
	}
	for _, d := range f.Destinations {
		if d.Path == "catalog/Dests/4c6567616379" && (d.Page == nil || *d.Page != 1) {
			t.Fatal(d)
		}
	}
	o[10] = "<< /Names [(named) [3 0 R /Fit] (named) [12 0 R /Fit]] >>"
	_, f = navigationRead(t, o, false)
	for _, d := range f.Destinations {
		if d.Path == "pages/0/Annots[0]/Dest" && !reflect.DeepEqual(d.TargetPages, []int{0, 1}) {
			t.Fatal(d)
		}
	}
	if f.Complete {
		t.Fatal("ambiguous lookup falsely complete")
	}
}

func TestNavigationNestedMarkedOwner(t *testing.T) {
	o := navigationObjects()
	o[5] = strings.Replace(o[5], "/K [0 ", "/K [12 0 R ", 1)
	o[9] = "<< /Nums [0 [12 0 R] 1 6 0 R] >>"
	o = append(o, "<< /Type /StructElem /S /Span /P 6 0 R /Pg 3 0 R /K 0 >>")
	_, f := navigationRead(t, o, true)
	if !f.CompleteContext || len(f.ContentLinks) != 1 || !reflect.DeepEqual(f.ContentLinks[0].Annotations, []int{0}) {
		t.Fatal(f.ContentLinks, f.Diagnostics)
	}
}

func TestNavigationBinaryDictionaryKeys(t *testing.T) {
	o := navigationObjects()
	o[6] = strings.Replace(o[6], "/Unknown null", "/#ff true /#fe false /Unknown null", 1)
	_, f := navigationRead(t, o, false)
	if !f.Complete {
		t.Fatal(f.Diagnostics)
	}
	found := map[byte]bool{}
	for _, entry := range f.Annotations[0].Entries {
		if len(entry.Name) == 1 && entry.Name[0] >= 254 {
			found[entry.Name[0]] = true
			if entry.Slot.State != "present" {
				t.Fatal(entry)
			}
		}
	}
	if len(found) != 2 {
		t.Fatal(f.Annotations[0].Entries)
	}
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var round NavigationFacts
	if err = json.Unmarshal(data, &round); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.Annotations[0].Entries, round.Annotations[0].Entries) {
		t.Fatal("binary key identity lost")
	}
}

func TestNavigationTypedAnnotationFields(t *testing.T) {
	// Every exposed fixed annotation slot is exercised with all scalar/container
	// kinds, null and absence. Wrong kinds must retain their exact source value.
	values := []string{"null", "true", "12", "1.5", "(text)", "/Name", "[]", "<< >>", "99 0 R"}
	fields := map[string]string{"Type": "name", "Subtype": "name", "Rect": "array", "StructParent": "integer", "A": "dictionary", "Dest": "name,string,array", "P": "dictionary"}
	for key, allowed := range fields {
		for _, raw := range append([]string{""}, values...) {
			t.Run(key+"="+raw, func(t *testing.T) {
				o := navigationObjects()
				o[6] = "<< /Subtype /Link /Rect [0 0 1 1]"
				// Build once per key, so no duplicate dictionary key can mask this slot.
				if key == "Subtype" {
					o[6] = "<< /Rect [0 0 1 1]"
				}
				if key == "Rect" {
					o[6] = "<< /Subtype /Link"
				}
				if raw != "" {
					o[6] += " /" + key + " " + raw
				}
				o[6] += " >>"
				_, f := navigationRead(t, o, false)
				slot := f.Annotations[0].Fields[key]
				want := "present"
				switch {
				case raw == "":
					want = "absent"
				case raw == "null":
					want = "null"
				case raw == "99 0 R":
					want = "unverified"
				default:
					if slot.Value == nil {
						t.Fatal(slot)
					}
					if !strings.Contains(","+allowed+",", ","+slot.Value.Kind+",") {
						want = "wrong_type"
					}
				}
				if slot.State != want {
					t.Fatalf("state %s want %s: %+v", slot.State, want, slot)
				}
				if want == "wrong_type" {
					found := false
					for _, d := range f.Diagnostics {
						found = found || d.Code == "wrong_type"
					}
					if !found {
						t.Fatal("missing exact wrong_type diagnostic")
					}
				}
			})
		}
	}
}

func TestNavigationMalformedDestinationDefinitions(t *testing.T) {
	for _, raw := range []string{"null", "true", "/Legacy", "<< /D null >>", "<< >>", "<< /D 11 0 R >>", "[3 0 R /FitR null 0 1 1]"} {
		t.Run(raw, func(t *testing.T) {
			o := navigationObjects()
			o[10] = "<< /Names [(named) " + raw + "] >>"
			_, f := navigationRead(t, o, false)
			if f.Complete {
				t.Fatal("malformed definition falsely complete", raw)
			}
		})
	}
	// A duplicate source key now loads (ADR 0008) and reaches the structure
	// facts as a duplicate diagnostic, so the destination source stays undecided.
	o := navigationObjects()
	o[6] = strings.Replace(o[6], "/Unknown null", "/Duplicate true /Duplicate false", 1)
	dupDoc, err := ReadStructure(t.Context(), pdftest.Serialize(o))
	if err != nil {
		t.Fatalf("duplicate source key refused: %v", err)
	}
	var duplicateDiag bool
	for _, d := range dupDoc.Structure.Diagnostics {
		duplicateDiag = duplicateDiag || d.Code == "duplicate_keys"
	}
	if !duplicateDiag {
		t.Fatalf("duplicate source key is not reported: %+v", dupDoc.Structure.Diagnostics)
	}
	var f *NavigationFacts
	o = navigationObjects()
	o[6] = strings.Replace(o[6], "[0 0 50 20]", "[12 0 R 0 50 20]", 1)
	o = append(o, "0")
	_, f = navigationRead(t, o, false)
	if !f.Complete {
		t.Fatal("valid indirect number refused", f.Diagnostics)
	}
}

func TestNavigationOBJRAliasProvenance(t *testing.T) {
	o := navigationObjects()
	o[5] = strings.Replace(o[5], "<< /Type /OBJR /Obj 7 0 R /Pg 3 0 R >>", "12 0 R", 1)
	o = append(o, "<< /Type /OBJR /Obj 13 0 R /Pg 3 0 R >>", "7 0 R")
	_, f := navigationRead(t, o, true)
	if !f.CompleteContext || len(f.Annotations) != 1 || len(f.OBJRs) != 1 {
		t.Fatal(f.Diagnostics)
	}
	hops := f.OBJRs[0].Object.References
	if len(hops) != 2 || hops[0].Ref.Object != 13 || hops[1].Ref.Object != 7 || !hops[0].Verified || !hops[1].Verified || hops[0].Source == nil || hops[1].Source == nil {
		t.Fatal("OBJR occurrence lost alias provenance", hops)
	}
}
