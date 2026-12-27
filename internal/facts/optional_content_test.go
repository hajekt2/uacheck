package facts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func openOptionalContentDoc(t *testing.T, catalogExtra string, extraObjects ...string) *Document {
	t.Helper()
	objects := []string{
		fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R %s >>", catalogExtra),
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
	}
	objects = append(objects, extraObjects...)
	doc, err := Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func openDamagedOptionalContentDoc(t *testing.T, catalogExtra string, extraObjects ...string) *Document {
	t.Helper()
	objects := []string{
		fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R %s >>", catalogExtra),
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
	}
	objects = append(objects, extraObjects...)
	raw := pdftest.Serialize(objects)
	// Shift startxref so the reader repairs the file and cannot prove missing
	// object references are undefined (ISO 32000-1, 7.3.10).
	at := bytes.LastIndex(raw, []byte("startxref\n")) + len("startxref\n")
	raw = append(append(bytes.Clone(raw[:at]), '1'), raw[at:]...)
	doc, err := Open(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestOptionalContentRootStates(t *testing.T) {
	t.Run("nil document", func(t *testing.T) {
		var doc *Document
		oc, err := doc.OptionalContent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !oc.CatalogUnknown || oc.State != OptionalContentUnknown || oc.Why != WhyMissing {
			t.Fatalf("got %+v", oc)
		}
	})

	cases := []struct {
		name      string
		catalog   string
		extra     []string
		damaged   bool
		wantState OptionalContentState
		wantWhy   string
		wantKind  string
	}{
		{"absent", "", nil, false, OptionalContentAbsent, "", ""},
		{"direct null", "/OCProperties null", nil, false, OptionalContentNull, "", ""},
		{"indirect null", "/OCProperties 4 0 R", []string{"null"}, false, OptionalContentNull, "", ""},
		{"proven undefined ref", "/OCProperties 99 0 R", nil, false, OptionalContentNull, "", ""},
		{"unresolved ref in damaged file", "/OCProperties 99 0 R", nil, true, OptionalContentUnknown, WhyMissing, ""},
		{"wrong type integer", "/OCProperties 42", nil, false, OptionalContentUnknown, WhyWrongType, "integer"},
		{"wrong type array", "/OCProperties []", nil, false, OptionalContentUnknown, WhyWrongType, "array"},
		{"duplicate key", "/OCProperties << /D << >> >> /OCProperties << /D << >> >>", nil, false, OptionalContentUnknown, WhyDuplicateKey, ""},
		{"reference cycle", "/OCProperties 4 0 R", []string{"4 0 R"}, false, OptionalContentUnknown, WhyUnreadable, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var doc *Document
			if tc.damaged {
				doc = openDamagedOptionalContentDoc(t, tc.catalog, tc.extra...)
			} else {
				doc = openOptionalContentDoc(t, tc.catalog, tc.extra...)
			}
			oc, err := doc.OptionalContent(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if oc.CatalogUnknown {
				t.Fatalf("CatalogUnknown should be false: %+v", oc)
			}
			if oc.State != tc.wantState || oc.Why != tc.wantWhy || oc.ValueKind != tc.wantKind {
				t.Fatalf("got state=%v why=%q kind=%q, want state=%v why=%q kind=%q",
					oc.State, oc.Why, oc.ValueKind, tc.wantState, tc.wantWhy, tc.wantKind)
			}
		})
	}
}

func TestOptionalContentDefaultAndConfigs(t *testing.T) {
	t.Run("default only with indirect values", func(t *testing.T) {
		doc := openOptionalContentDoc(t, "/OCProperties 4 0 R",
			"<< /OCGs [] /D 5 0 R >>",
			"<< /Name 6 0 R /AS 7 0 R >>",
			"(Default Layer)",
			"[]",
		)
		oc, err := doc.OptionalContent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if oc.State != OptionalContentPresent || oc.ref == nil || oc.ref.Object != 4 {
			t.Fatalf("OCProperties = %+v", oc)
		}
		if oc.ConfigsState != OptionalContentAbsent || oc.HasAlternateConfig {
			t.Fatalf("Configs = state %v hasAlt=%v", oc.ConfigsState, oc.HasAlternateConfig)
		}
		if oc.Default.State != OptionalContentPresent || oc.Default.Config == nil {
			t.Fatalf("Default = %+v", oc.Default)
		}
		cfg := oc.Default.Config
		if !cfg.Default || cfg.ref == nil || cfg.ref.Object != 5 {
			t.Fatalf("cfg = %+v", cfg)
		}
		if cfg.Name.State != OptionalContentPresent || !cfg.Name.NonEmpty {
			t.Fatalf("Name = %+v", cfg.Name)
		}
		if cfg.AS.State != OptionalContentPresent || cfg.AS.ValueKind != "array" {
			t.Fatalf("AS = %+v", cfg.AS)
		}
	})

	t.Run("empty configs array", func(t *testing.T) {
		doc := openOptionalContentDoc(t, "/OCProperties << /OCGs [] /D << >> /Configs [] >>")
		oc, err := doc.OptionalContent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if oc.ConfigsState != OptionalContentPresent || oc.ConfigsTotal != 0 || oc.HasAlternateConfig {
			t.Fatalf("unexpected Configs: %+v", oc)
		}
	})

	t.Run("repeated indirect configuration across D, Configs and alias chain", func(t *testing.T) {
		doc := openOptionalContentDoc(t, "/OCProperties << /OCGs [] /D 4 0 R /Configs [4 0 R 5 0 R 6 0 R] >>",
			"<< /Name (Shared) /AS [] >>",
			"4 0 R",
			"<< /Name (Distinct) >>",
		)
		oc, err := doc.OptionalContent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !oc.HasAlternateConfig {
			t.Fatalf("HasAlternateConfig should be true")
		}
		shared := oc.Default.Config
		if len(shared.AlsoInConfigs) != 2 || shared.AlsoInConfigs[0] != 0 || shared.AlsoInConfigs[1] != 1 {
			t.Fatalf("AlsoInConfigs = %v, want [0 1]", shared.AlsoInConfigs)
		}
		if !oc.Configs[0].Repeated || !oc.Configs[1].Repeated || oc.Configs[2].Repeated {
			t.Fatalf("Repeated flags = [%v %v %v], want [true true false]",
				oc.Configs[0].Repeated, oc.Configs[1].Repeated, oc.Configs[2].Repeated)
		}
		if oc.Configs[0].Config != shared || oc.Configs[1].Config != shared {
			t.Fatalf("repeated slots must point to shared config")
		}
	})

	t.Run("mixed valid, null, wrong-type, unresolved and unreadable configs", func(t *testing.T) {
		doc := openDamagedOptionalContentDoc(t,
			"/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [null 42 99 0 R 4 0 R << /Name (Alt) >>] >>",
			"4 0 R", // cycle
		)
		oc, err := doc.OptionalContent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !oc.HasAlternateConfig {
			t.Fatalf("HasAlternateConfig should be true")
		}
		if len(oc.Configs) != 5 {
			t.Fatalf("len(Configs) = %d, want 5", len(oc.Configs))
		}
		if oc.Configs[0].State != OptionalContentNull {
			t.Errorf("Configs[0] = %+v, want Null", oc.Configs[0])
		}
		if oc.Configs[1].State != OptionalContentUnknown || oc.Configs[1].Why != WhyWrongType || oc.Configs[1].ValueKind != "integer" {
			t.Errorf("Configs[1] = %+v, want WrongType integer", oc.Configs[1])
		}
		if oc.Configs[2].State != OptionalContentUnknown || oc.Configs[2].Why != WhyMissing {
			t.Errorf("Configs[2] = %+v, want Missing", oc.Configs[2])
		}
		if oc.Configs[3].State != OptionalContentUnknown || oc.Configs[3].Why != WhyUnreadable {
			t.Errorf("Configs[3] = %+v, want Unreadable", oc.Configs[3])
		}
		if oc.Configs[4].State != OptionalContentPresent || !oc.Configs[4].Config.Name.NonEmpty {
			t.Errorf("Configs[4] = %+v, want Present NonEmpty", oc.Configs[4])
		}
	})
}

func TestOptionalContentNameAndASDetails(t *testing.T) {
	nameCases := []struct {
		name         string
		entry        string
		extra        []string
		damaged      bool
		wantState    OptionalContentState
		wantNonEmpty bool
		wantWhy      string
		wantKind     string
	}{
		{"absent", "", nil, false, OptionalContentAbsent, false, "", ""},
		{"null", "/Name null", nil, false, OptionalContentNull, false, "", ""},
		{"undefined ref", "/Name 99 0 R", nil, false, OptionalContentNull, false, "", ""},
		{"unresolved ref", "/Name 99 0 R", nil, true, OptionalContentUnknown, false, WhyMissing, ""},
		{"empty literal", "/Name ()", nil, false, OptionalContentPresent, false, "", ""},
		{"utf16be bom only", "/Name <FEFF>", nil, false, OptionalContentPresent, false, "", ""},
		{"efbbbf is three pdfdoc characters", "/Name <EFBBBF>", nil, false, OptionalContentPresent, true, "", ""},
		{"efbbbf with pdfdoc byte 0xe9", "/Name <EFBBBFE9>", nil, false, OptionalContentPresent, true, "", ""},
		{"efbbbf with undefined pdfdoc byte 0x00", "/Name <EFBBBF00>", nil, false, OptionalContentUnknown, false, WhyBadText, ""},
		{"utf16be equivalent of efbbbf", "/Name <FEFF00EF00BB00BF>", nil, false, OptionalContentPresent, true, "", ""},
		{"utf16be language escape only", "/Name <FEFF001B656E001B>", nil, false, OptionalContentPresent, false, "", ""},
		{"spaces", "/Name (   )", nil, false, OptionalContentPresent, true, "", ""},
		{"ascii", "/Name (Print)", nil, false, OptionalContentPresent, true, "", ""},
		{"utf16be text", "/Name <FEFF00410042>", nil, false, OptionalContentPresent, true, "", ""},
		{"efbbbf prefix with ascii is pdfdoc", "/Name <EFBBBF4142>", nil, false, OptionalContentPresent, true, "", ""},
		{"wrong type name", "/Name /Print", nil, false, OptionalContentUnknown, false, WhyWrongType, "name"},
		{"wrong type integer", "/Name 7", nil, false, OptionalContentUnknown, false, WhyWrongType, "integer"},
		{"duplicate key", "/Name (A) /Name (B)", nil, false, OptionalContentUnknown, false, WhyDuplicateKey, ""},
		{"truncated utf16be", "/Name <FEFF00>", nil, false, OptionalContentUnknown, false, WhyBadText, ""},
		{"unpaired surrogate", "/Name <FEFFD800>", nil, false, OptionalContentUnknown, false, WhyBadText, ""},
		{"undefined pdfdoc byte", "/Name <00>", nil, false, OptionalContentUnknown, false, WhyBadText, ""},
		{"cycle", "/Name 4 0 R", []string{"4 0 R"}, false, OptionalContentUnknown, false, WhyUnreadable, ""},
	}
	for _, tc := range nameCases {
		t.Run("Name/"+tc.name, func(t *testing.T) {
			catalog := fmt.Sprintf("/OCProperties << /OCGs [] /D << %s >> >>", tc.entry)
			var doc *Document
			if tc.damaged {
				doc = openDamagedOptionalContentDoc(t, catalog, tc.extra...)
			} else {
				doc = openOptionalContentDoc(t, catalog, tc.extra...)
			}
			oc, err := doc.OptionalContent(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got := oc.Default.Config.Name
			if got.State != tc.wantState || got.NonEmpty != tc.wantNonEmpty || got.Why != tc.wantWhy || got.ValueKind != tc.wantKind {
				t.Fatalf("got %+v, want state=%v nonEmpty=%v why=%q kind=%q", got, tc.wantState, tc.wantNonEmpty, tc.wantWhy, tc.wantKind)
			}
		})
	}

	asCases := []struct {
		name      string
		entry     string
		extra     []string
		damaged   bool
		wantState OptionalContentState
		wantKind  string
		wantWhy   string
	}{
		{"absent", "", nil, false, OptionalContentAbsent, "", ""},
		{"null", "/AS null", nil, false, OptionalContentNull, "", ""},
		{"indirect null", "/AS 4 0 R", []string{"null"}, false, OptionalContentNull, "", ""},
		{"undefined ref", "/AS 99 0 R", nil, false, OptionalContentNull, "", ""},
		{"unresolved ref", "/AS 99 0 R", nil, true, OptionalContentUnknown, "", WhyMissing},
		{"empty array", "/AS []", nil, false, OptionalContentPresent, "array", ""},
		{"non-empty array", "/AS [<< /Event /View /Category [/Zoom] /OCGs [] >>]", nil, false, OptionalContentPresent, "array", ""},
		{"malformed integer", "/AS 42", nil, false, OptionalContentPresent, "integer", ""},
		{"malformed dict", "/AS << >>", nil, false, OptionalContentPresent, "dictionary", ""},
		{"duplicate key", "/AS [] /AS []", nil, false, OptionalContentUnknown, "", WhyDuplicateKey},
		{"cycle", "/AS 4 0 R", []string{"4 0 R"}, false, OptionalContentUnknown, "", WhyUnreadable},
	}
	for _, tc := range asCases {
		t.Run("AS/"+tc.name, func(t *testing.T) {
			catalog := fmt.Sprintf("/OCProperties << /OCGs [] /D << %s >> >>", tc.entry)
			var doc *Document
			if tc.damaged {
				doc = openDamagedOptionalContentDoc(t, catalog, tc.extra...)
			} else {
				doc = openOptionalContentDoc(t, catalog, tc.extra...)
			}
			oc, err := doc.OptionalContent(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got := oc.Default.Config.AS
			if got.State != tc.wantState || got.ValueKind != tc.wantKind || got.Why != tc.wantWhy {
				t.Fatalf("got %+v, want state=%v kind=%q why=%q", got, tc.wantState, tc.wantKind, tc.wantWhy)
			}
		})
	}
}

func TestOptionalContentBoundedTraversal(t *testing.T) {
	t.Run("configs array limit", func(t *testing.T) {
		doc := openOptionalContentDoc(t, "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name (A) >> << /Name (B) >> << /Name (C) >> << /Name (D2) >>] >>")
		oc, err := readOptionalContent(t.Context(), doc, 2, maxOptionalContentNameBytes)
		if err != nil {
			t.Fatal(err)
		}
		if !oc.ConfigsTruncated || oc.ConfigsTotal != 4 || len(oc.Configs) != 2 || !oc.HasAlternateConfig {
			t.Fatalf("unexpected truncated result: %+v", oc)
		}
		if !oc.Configs[0].Config.Name.NonEmpty || !oc.Configs[1].Config.Name.NonEmpty {
			t.Fatalf("prefix entries lost: %+v", oc.Configs)
		}
	})

	t.Run("cumulative name byte budget charges repeated indirect names", func(t *testing.T) {
		// Object 4 is a 12-byte indirect Name shared across distinct config dicts.
		// Budget of 25 bytes allows D (12) + Configs[0] (12) = 24 bytes (1 left);
		// Configs[1] (12 > 1) hits name-read-limit while still judging AS,
		// Configs[2] (missing Name + AS) still reports Absent/Present,
		// Configs[3] (empty Name, 0 bytes) still reports empty,
		// Configs[4] (1-byte Name) fits in the remaining 1 byte.
		doc := openOptionalContentDoc(t,
			"/OCProperties << /OCGs [] /D << /Name 4 0 R >> /Configs [<< /Name 4 0 R >> << /Name 4 0 R /AS [] >> << /AS [] >> << /Name () >> << /Name (X) >>] >>",
			"(SharedName12)",
		)
		oc, err := readOptionalContent(t.Context(), doc, maxOptionalContentConfigs, 25)
		if err != nil {
			t.Fatal(err)
		}
		if oc.Default.Config.Name.State != OptionalContentPresent || !oc.Default.Config.Name.NonEmpty {
			t.Fatalf("D Name = %+v, want present non-empty", oc.Default.Config.Name)
		}
		if oc.Configs[0].Config.Name.State != OptionalContentPresent || !oc.Configs[0].Config.Name.NonEmpty {
			t.Fatalf("Configs[0] Name = %+v, want present non-empty", oc.Configs[0].Config.Name)
		}
		c1 := oc.Configs[1].Config
		if c1.Name.State != OptionalContentUnknown || c1.Name.Why != WhyOptionalContentNameLimit {
			t.Fatalf("Configs[1] Name = %+v, want Unknown %s", c1.Name, WhyOptionalContentNameLimit)
		}
		if c1.AS.State != OptionalContentPresent || c1.AS.ValueKind != "array" {
			t.Fatalf("Configs[1] AS = %+v, want Present array", c1.AS)
		}
		// Unusable name uses compact fallback identity with MayMove=true.
		_, id1, err := c1.Locate(t.Context())
		if err != nil || id1.Content != "config" || !id1.MayMove {
			t.Fatalf("Configs[1] Locate id = %+v, err=%v, want fallback config MayMove=true", id1, err)
		}
		if oc.Configs[2].Config.Name.State != OptionalContentAbsent || oc.Configs[2].Config.AS.State != OptionalContentPresent {
			t.Fatalf("Configs[2] = %+v, want Absent Name and Present AS", oc.Configs[2].Config)
		}
		if oc.Configs[3].Config.Name.State != OptionalContentPresent || oc.Configs[3].Config.Name.NonEmpty {
			t.Fatalf("Configs[3] Name = %+v, want Present empty", oc.Configs[3].Config.Name)
		}
		if oc.Configs[4].Config.Name.State != OptionalContentPresent || !oc.Configs[4].Config.Name.NonEmpty {
			t.Fatalf("Configs[4] Name = %+v, want Present non-empty", oc.Configs[4].Config.Name)
		}
	})

	t.Run("cumulative name byte budget applies to efbbbf-prefixed pdfdoc names", func(t *testing.T) {
		// <EFBBBF414243> is 6 raw bytes: fits in budget 6 for D, exceeds remaining 0 for Configs[0].
		doc := openOptionalContentDoc(t,
			"/OCProperties << /OCGs [] /D << /Name <EFBBBF414243> >> /Configs [<< /Name <EFBBBF414243> /AS [] >> << /Name <EFBBBF> >>] >>",
		)
		oc, err := readOptionalContent(t.Context(), doc, maxOptionalContentConfigs, 6)
		if err != nil {
			t.Fatal(err)
		}
		if oc.Default.Config.Name.State != OptionalContentPresent || !oc.Default.Config.Name.NonEmpty {
			t.Fatalf("D Name = %+v, want present non-empty", oc.Default.Config.Name)
		}
		if got := oc.Configs[0].Config.Name; got.State != OptionalContentUnknown || got.Why != WhyOptionalContentNameLimit {
			t.Fatalf("Configs[0] Name = %+v, want Unknown %s", got, WhyOptionalContentNameLimit)
		}
		if got := oc.Configs[0].Config.AS; got.State != OptionalContentPresent || got.ValueKind != "array" {
			t.Fatalf("Configs[0] AS = %+v, want Present array", got)
		}
		if got := oc.Configs[1].Config.Name; got.State != OptionalContentUnknown || got.Why != WhyOptionalContentNameLimit {
			t.Fatalf("Configs[1] Name = %+v, want Unknown %s", got, WhyOptionalContentNameLimit)
		}
	})
}

func TestOptionalContentPDFDocEncodingIdentities(t *testing.T) {
	t.Run("efbbbf matches its utf16be spelling and is not empty fallback", func(t *testing.T) {
		doc := openOptionalContentDoc(t,
			"/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBF> >> << /Name <FEFF00EF00BB00BF> >>] >>",
		)
		oc, err := doc.OptionalContent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, id0, err := oc.Configs[0].Config.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, id1, err := oc.Configs[1].Config.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(id0.Content, "config:") || id0.Content != id1.Content {
			t.Fatalf("equivalent names produced distinct contents: %+v vs %+v", id0, id1)
		}
		if id0.N != 1 || id1.N != 2 || !id0.MayMove || !id1.MayMove {
			t.Fatalf("duplicate equivalent names got ids %+v and %+v, want N=1/2 MayMove=true", id0, id1)
		}
	})

	t.Run("efbbbf51 is distinct from Q and matches its utf16be spelling", func(t *testing.T) {
		doc := openOptionalContentDoc(t,
			"/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBF51> >> << /Name (Q) >>] >>",
		)
		oc, err := doc.OptionalContent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, idPrefixed, err := oc.Configs[0].Config.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, idQ, err := oc.Configs[1].Config.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(idPrefixed.Content, "config:") || idPrefixed.Content == idQ.Content {
			t.Fatalf("<EFBBBF51> conflated with (Q): %+v vs %+v", idPrefixed, idQ)
		}
		if idPrefixed.N != 1 || idPrefixed.MayMove || idQ.N != 1 || idQ.MayMove {
			t.Fatalf("unique names should stay fixed: %+v vs %+v", idPrefixed, idQ)
		}

		docUTF16 := openOptionalContentDoc(t,
			"/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <FEFF00EF00BB00BF0051> >>] >>",
		)
		ocUTF16, err := docUTF16.OptionalContent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, idUTF16, err := ocUTF16.Configs[0].Config.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if idUTF16.Content != idPrefixed.Content {
			t.Fatalf("UTF-16BE spelling %+v != PDFDocEncoding %+v", idUTF16, idPrefixed)
		}
	})
}

func TestOptionalContentIdentitiesAndTargets(t *testing.T) {
	doc := openOptionalContentDoc(t,
		"/OCProperties 4 0 R",
		"<< /OCGs [] /D 5 0 R /Configs [6 0 R 7 0 R << /Name (Same) >> << >> << >>] >>",
		"<< /Name (default) >>",
		"<< /Name (Unique) >>",
		"<< /Name (Same) >>",
	)
	oc, err := doc.OptionalContent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	configs := append([]*OptionalContentConfig{oc.Default.Config},
		oc.Configs[0].Config, oc.Configs[1].Config, oc.Configs[2].Config, oc.Configs[3].Config, oc.Configs[4].Config)

	want := []struct {
		obj       string
		hasPrefix string
		exact     string
		n         int
		mayMove   bool
	}{
		{"5 0 R", "", "default", 1, false},
		{"6 0 R", "config:", "", 1, false},
		{"7 0 R", "config:", "", 1, true},
		{"", "config:", "", 2, true},
		{"", "", "config", 1, true},
		{"", "", "config", 2, true},
	}
	var ids []rule.Identity
	for i, w := range want {
		loc, id, err := configs[i].Locate(t.Context())
		if err != nil {
			t.Fatalf("config %d Locate: %v", i, err)
		}
		ids = append(ids, id)
		if loc.On != rule.OnDocument || loc.Object != w.obj {
			t.Errorf("config %d loc = %+v, want OnDocument object=%q", i, loc, w.obj)
		}
		if id.Type != "optional-content-configuration" || id.N != w.n || id.MayMove != w.mayMove {
			t.Errorf("config %d id = %+v, want n=%d mayMove=%v", i, id, w.n, w.mayMove)
		}
		if w.exact != "" && id.Content != w.exact {
			t.Errorf("config %d content = %q, want %q", i, id.Content, w.exact)
		}
		if w.hasPrefix != "" && (!strings.HasPrefix(id.Content, w.hasPrefix) || len(id.Content) > 48) {
			t.Errorf("config %d content = %q, want compact %q digest", i, id.Content, w.hasPrefix)
		}
	}
	// Equal names share the same compact digest and differ only in N.
	if ids[2].Content != ids[3].Content || ids[1].Content == ids[2].Content {
		t.Errorf("digest grouping mismatch: unique=%q same1=%q same2=%q", ids[1].Content, ids[2].Content, ids[3].Content)
	}
}

func TestOptionalContentIdentityMayMoveWithHiddenAlternates(t *testing.T) {
	t.Run("truncation marks alternate movable while keeping default fixed and ID content unchanged", func(t *testing.T) {
		doc := openOptionalContentDoc(t,
			"/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [<< /Name (Print) /AS [] >> << /Name (Print) >>] >>",
		)
		full, err := readOptionalContent(t.Context(), doc, maxOptionalContentConfigs, maxOptionalContentNameBytes)
		if err != nil {
			t.Fatal(err)
		}
		_, fullDefID, err := full.Default.Config.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, fullAltID, err := full.Configs[0].Config.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if fullDefID.MayMove {
			t.Fatalf("full default MayMove = true, want false")
		}
		if !fullAltID.MayMove || fullAltID.N != 1 {
			t.Fatalf("full duplicate alternate id = %+v, want MayMove=true N=1", fullAltID)
		}

		// With maxConfigs=1, the second "Print" lies beyond the cap; the first
		// alternate must still set MayMove=true without changing Content or N.
		cut, err := readOptionalContent(t.Context(), doc, 1, maxOptionalContentNameBytes)
		if err != nil {
			t.Fatal(err)
		}
		if !cut.ConfigsTruncated || len(cut.Configs) != 1 || cut.Configs[0].Config.AS.State != OptionalContentPresent {
			t.Fatalf("unexpected truncated facts: %+v", cut)
		}
		_, cutDefID, err := cut.Default.Config.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, cutAltID, err := cut.Configs[0].Config.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if cutDefID != fullDefID {
			t.Fatalf("truncated default id = %+v, want %+v", cutDefID, fullDefID)
		}
		if cutAltID.Content != fullAltID.Content || cutAltID.N != 1 || !cutAltID.MayMove {
			t.Fatalf("truncated alternate id = %+v, want same Content=%q N=1 MayMove=true", cutAltID, fullAltID.Content)
		}
	})

	t.Run("unresolvable slot marks alternate movable while known null or wrong type leaves unique alternate fixed", func(t *testing.T) {
		cases := []struct {
			name        string
			catalog     string
			extra       []string
			damaged     bool
			wantMayMove bool
		}{
			{
				name:        "completely read unique alternate stays fixed",
				catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [<< /Name (Print) /AS [] >>] >>",
				wantMayMove: false,
			},
			{
				name:        "known null and wrong-type slots cannot hide a dictionary",
				catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [null 42 << /Name (Print) /AS [] >>] >>",
				wantMayMove: false,
			},
			{
				name:        "known duplicate alternate is movable",
				catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [<< /Name (Print) /AS [] >> << /Name (Print) >>] >>",
				wantMayMove: true,
			},
			{
				name:        "unreadable cyclic slot may hide another alternate",
				catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [4 0 R << /Name (Print) /AS [] >>] >>",
				extra:       []string{"4 0 R"},
				wantMayMove: true,
			},
			{
				name:        "unresolved missing slot in damaged file may hide another alternate",
				catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [99 0 R << /Name (Print) /AS [] >>] >>",
				damaged:     true,
				wantMayMove: true,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var doc *Document
				if tc.damaged {
					doc = openDamagedOptionalContentDoc(t, tc.catalog, tc.extra...)
				} else {
					doc = openOptionalContentDoc(t, tc.catalog, tc.extra...)
				}
				oc, err := doc.OptionalContent(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				_, defID, err := oc.Default.Config.Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if defID.MayMove {
					t.Fatalf("default MayMove = true, want false")
				}
				var alt *OptionalContentConfig
				for _, s := range oc.Configs {
					if s.State == OptionalContentPresent && s.Config.AS.State == OptionalContentPresent {
						alt = s.Config
						break
					}
				}
				if alt == nil {
					t.Fatal("alternate with AS not found")
				}
				_, altID, err := alt.Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if altID.N != 1 || altID.MayMove != tc.wantMayMove {
					t.Fatalf("alternate id = %+v, want N=1 MayMove=%v", altID, tc.wantMayMove)
				}
			})
		}
	})
}

func TestOptionalContentCancellationAndRetry(t *testing.T) {
	doc := openOptionalContentDoc(t, "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [<< /Name (Alt) >>] >>")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	if oc, err := doc.OptionalContent(canceled); !errors.Is(err, context.Canceled) || oc != nil {
		t.Fatalf("canceled OptionalContent = (%+v, %v), want (nil, context.Canceled)", oc, err)
	}
	if err := assignOptionalContentIdentities(canceled, []*OptionalContentConfig{{}}, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled assignOptionalContentIdentities = %v, want context.Canceled", err)
	}

	oc, err := doc.OptionalContent(t.Context())
	if err != nil {
		t.Fatalf("retry after cancel failed: %v", err)
	}
	if oc.State != OptionalContentPresent || len(oc.Configs) != 1 {
		t.Fatalf("retry got %+v", oc)
	}
	if _, _, err := oc.Default.Config.Locate(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Locate = %v, want context.Canceled", err)
	}
	if _, _, err := oc.Default.Locate(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled slot Locate = %v, want context.Canceled", err)
	}
	if _, _, err := oc.PropertiesTarget().Locate(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled PropertiesTarget Locate = %v, want context.Canceled", err)
	}
}

func TestOptionalContentDoesNotWalkStructureTree(t *testing.T) {
	// Include a malformed StructTreeRoot; reading OptionalContent must not touch it.
	doc := openOptionalContentDoc(t, "/StructTreeRoot 99 0 R /OCProperties << /OCGs [] /D << /Name (D) >> >>")
	oc, err := doc.OptionalContent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if oc.State != OptionalContentPresent || oc.Default.Config == nil || !oc.Default.Config.Name.NonEmpty {
		t.Fatalf("got %+v", oc)
	}
	if doc.tree != nil {
		t.Fatal("OptionalContent forced a structure tree walk")
	}
	if loc, _, err := oc.PropertiesTarget().Locate(t.Context()); err != nil || loc.On != rule.OnDocument || strings.Contains(loc.Object, "99") {
		t.Fatalf("unexpected location %+v, err=%v", loc, err)
	}
}
