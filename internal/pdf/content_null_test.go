package pdf

import (
	"fmt"
	"strings"
	"testing"
)

func TestContentOptionalMCIDStates(t *testing.T) {
	for _, form := range []string{"inline", "named", "indirect dictionary"} {
		for _, tc := range []struct {
			name, entry, object, state string
			valid                      bool
		}{
			{name: "absent", state: "absent", valid: true},
			{name: "null", entry: "/MCID null", state: "null", valid: true},
			{name: "indirect null", entry: "/MCID 9 0 R", object: "null", state: "null", valid: true},
			{name: "negative", entry: "/MCID -1"},
			{name: "wrong type", entry: "/MCID /Invalid"},
			{name: "indirect wrong type", entry: "/MCID 9 0 R", object: "(invalid)"},
			{name: "unavailable", entry: "/MCID 99 0 R"},
		} {
			// References are permitted in named resource dictionaries, not in
			// dictionaries written directly in the content stream (ISO 14.6.2).
			if form == "inline" && strings.Contains(tc.entry, " R") {
				continue
			}
			t.Run(form+"/"+tc.name, func(t *testing.T) {
				properties := "<< " + tc.entry + " >>"
				operand := properties
				if form != "inline" {
					operand = "/P0"
				}
				o := contentObjects("/Span " + operand + " BDC BT (visible) Tj ET EMC /Span << /MCID 0 >> BDC BT (later) Tj ET EMC")
				o[6] = "<< /Nums [0 [6 0 R]] >>"
				if tc.object != "" {
					o = append(o, tc.object)
				}
				if form == "indirect dictionary" {
					o = append(o, properties)
					properties = fmt.Sprintf("%d 0 R", len(o))
				}
				o[1] = strings.Replace(o[1], "<< /MCID 0 >>", properties, 1)
				f := readContent(t, o)
				if !tc.valid {
					if f.Parsed || !contentDiagnostic(f, "mcid_invalid") || len(f.Contexts[0].Text) != 0 {
						t.Fatal("invalid MCID did not stop observation", f.Diagnostics, f.Contexts)
					}
					return
				}
				if !f.Parsed || !f.Complete || len(f.Contexts) != 1 || len(f.Contexts[0].Marked) != 2 || len(f.Contexts[0].Text) != 2 {
					t.Fatal("optional MCID hid spans", f.Diagnostics, f.Contexts)
				}
				first, later := f.Contexts[0].Marked[0], f.Contexts[0].Marked[1]
				if first.MCID != nil || first.MCIDSource.State != tc.state || first.End == nil || later.MCID == nil || *later.MCID != 0 || later.End == nil {
					t.Fatal("MCID source state or later observation lost", first, later)
				}
				if tc.state == "null" && (first.MCIDSource.Value == nil || first.MCIDSource.Value.Kind != "null") {
					t.Fatal("null source value lost", first.MCIDSource)
				}
				if tc.object != "" && (first.MCIDSource.Form != "reference" || len(first.MCIDSource.References) != 1 || !first.MCIDSource.References[0].Verified || first.MCIDSource.References[0].Ref.Object != 9) {
					t.Fatal("indirect null source lost", first.MCIDSource)
				}
				if len(f.Links) != 1 || f.Links[0].Marked == nil || *f.Links[0].Marked != 1 || !f.Links[0].Conclusive {
					t.Fatal("optional MCID created a link or hid the later link", f.Links)
				}
			})
		}
	}
}

func TestContentNullPropertyValuesPreserveObservations(t *testing.T) {
	for _, named := range []bool{false, true} {
		properties := "<< /Type null /Subtype null /ActualText null /Alt null /E null /Lang null /BBox null /Attached null >>"
		operand := properties
		if named {
			operand = "/P0"
		}
		o := contentObjects("/Artifact " + operand + " BDC BT (visible) Tj ET EMC")
		o[0] = "<< /Type /Catalog /Pages 2 0 R >>"
		o[2] = strings.Replace(o[2], "/StructParents 0", "", 1)
		o[1] = strings.Replace(o[1], "<< /MCID 0 >>", properties, 1)
		f := readContent(t, o)
		if !f.Complete || !f.Parsed || len(f.Contexts[0].Marked) != 1 || len(f.Contexts[0].Text) != 1 {
			t.Fatal("null optional property hid observations", named, f.Diagnostics, f.Contexts)
		}
		m := f.Contexts[0].Marked[0]
		if !m.Artifact || m.ArtifactType.State != "null" || m.ArtifactSubtype.State != "null" || m.MCIDSource.State != "absent" || len(m.Properties.Value.Entries) != 8 {
			t.Fatal("null property state lost", named, m)
		}
		for _, entry := range m.Properties.Value.Entries {
			if entry.Value.Kind != "null" {
				t.Fatal("null property value lost", named, entry)
			}
		}
	}
}

func TestContentNullNamedPropertiesRemainUnavailable(t *testing.T) {
	for _, replacement := range []string{"", "/Properties null", "/Properties << /P0 null >>", "/Properties << /P0 9 0 R >>"} {
		o := contentObjects("/Span /P0 BDC BT (hidden) Tj ET EMC")
		o[1] = strings.Replace(o[1], "/Properties << /P0 << /MCID 0 >> >>", replacement, 1)
		o = append(o, "null")
		f := readContent(t, o)
		if f.Parsed || !contentDiagnostic(f, "marked_properties_invalid") || len(f.Contexts[0].Marked) != 0 || len(f.Contexts[0].Text) != 0 {
			t.Fatal("unavailable required property dictionary was accepted", replacement, f.Diagnostics, f.Contexts)
		}
	}
}
