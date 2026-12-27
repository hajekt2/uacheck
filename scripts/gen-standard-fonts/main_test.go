package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const root = "../../"

func afmDir(t *testing.T) string {
	t.Helper()
	dir, err := moduleDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// The tables in the repository are what the generator writes, and the documents have
// the notices of the files they come from.
func TestTablesAndNoticesAreCurrent(t *testing.T) {
	dir := afmDir(t)
	want, err := generate(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(root + defaultOutput)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date; run go run ./scripts/gen-standard-fonts", defaultOutput)
	}
	page, err := os.ReadFile(root + "docs/adobe-core14-afm-license.md")
	if err != nil {
		t.Fatal(err)
	}
	notice, err := permission(dir)
	if err != nil {
		t.Fatal(err)
	}
	notices := []string{notice}
	for _, s := range sources {
		data, err := readPinned(dir, s.font+".afm", s.sha256)
		if err != nil {
			t.Fatal(err)
		}
		m, err := parse(data)
		if err != nil {
			t.Fatal(err)
		}
		notices = append(notices, m.notice)
	}
	for _, text := range notices {
		if !bytes.Contains(page, []byte("> "+text+"\n")) || !bytes.Contains(got, []byte("// "+text+"\n")) {
			t.Errorf("a notice is missing or changed: %s", text)
		}
	}
}

func TestParse(t *testing.T) {
	const good = "FontName Test\r\nFontBBox -10 -200 900 800 \r\nNotice Copyright\r\nStartCharMetrics 2\r\n" +
		"C 65 ; WX 600 ; N A ; B 0 0 1 1 ;\r\nC -1 ; WX 500 ; N Aacute ; B 0 0 1 1 ;\r\nEndCharMetrics\r\n"
	m, err := parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	want := metrics{name: "Test", notice: "Copyright", bottom: -200, top: 800}
	want.advances['A'] = 600
	if m != want {
		t.Errorf("got %+v", m)
	}
	for name, change := range map[string][2]string{
		"no box":           {"FontBBox -10 -200 900 800 \r\n", ""},
		"short box":        {"-10 -200 900 800", "-10 -200 900"},
		"box not a number": {"-200", "low"},
		"no notice":        {"Notice Copyright\r\n", ""},
		"missing glyph":    {"StartCharMetrics 2", "StartCharMetrics 3"},
		"repeated code":    {"C -1", "C 65"},
		"code too large":   {"C 65", "C 256"},
		"no width":         {"WX 600", "N A"},
		"negative width":   {"WX 600", "WX -600"},
	} {
		if _, err := parse([]byte(strings.Replace(good, change[0], change[1], 1))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestChangedSourceIsRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, noticeFile), []byte("another notice"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := generate(dir); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("got %v", err)
	}
}
