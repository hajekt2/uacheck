// Command gen-standard-fonts writes the metric tables of the standard 14 Type 1
// fonts from Adobe's Core 14 AFM files. This is development tooling, never a
// product command or part of make build.
//
//	go run ./scripts/gen-standard-fonts
//
// The AFM files are read from the pdfcpu module in the Go module cache, or from
// the directory that -afm names. Their digests are pinned, so another copy of the
// files gives the same output or an error.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	defaultOutput = "internal/rules/contrast/standard_fonts.go"
	afmModule     = "github.com/pdfcpu/pdfcpu"
	afmFolder     = "internal/corefont/Core14_AFMs"
	noticeFile    = "MustRead.html"
	noticeSHA256  = "be71e055bb2551a6fc8b60dcf094bf40357858980abde86f76cc9a3c144d5403"
)

// source is one AFM file. Fonts that name the same table must have the same
// advance widths.
type source struct {
	font, table, sha256 string
}

var sources = []source{
	{"Helvetica", "widthsHelvetica", "db772f2830fb6d000907791d8d26a12524d96943a9a739e520ee855c6b25c96f"},
	{"Helvetica-Oblique", "widthsHelvetica", "8556038366f9da4aad6d5782ce68afdb96d6d7261da64652f8b5e519110dd91b"},
	{"Helvetica-Bold", "widthsHelveticaBold", "8b697881c8ee617a177f6f2e2bbc88570b9fd2b9f0e89ecfc0f5507878f988fc"},
	{"Helvetica-BoldOblique", "widthsHelveticaBold", "526e4eeaa2b5d435cbb7cba3ff42285a473ce132aa1caddb39b48a52cc10aaf6"},
	{"Courier", "widthsCourier", "31d72adad79910126b22a5579ec9e179eee86674ecebe3fcff6f76916193af0e"},
	{"Courier-Bold", "widthsCourier", "b080c323e07cd956770b4988fe61c5213099ecf567dfb00860cbf50ab1d7e2c1"},
	{"Courier-BoldOblique", "widthsCourier", "ce0eb54286c3dd853d5017c25e6be684135a14a9e8fb18fcb18d1bd91a607cbc"},
	{"Courier-Oblique", "widthsCourier", "bd1426e63d6c4d4378862713d4f71567d3fd0d34d41e11337cf5ea514cd56611"},
	{"Times-Roman", "widthsTimesRoman", "86136b527a5acee0c3283d56a6b68fc6a3d60982eb3bb0fb6cc54e83ecc8d77a"},
	{"Times-Italic", "widthsTimesItalic", "6cae69b92329193fd85082f0c89ad7a318df8fb5c939d7efe5343f88ab09473c"},
	{"Times-Bold", "widthsTimesBold", "7104e6af62c53f029013fb0641a81e31c98589c8f27b5ea6289b25b092c74321"},
	{"Times-BoldItalic", "widthsTimesBoldItalic", "a7358e772726e91aa87015a001563926ad33dc5a7b2eea9680b34cc78aba385c"},
	{"Symbol", "widthsSymbol", "3f951aa17af8cb4aa1e1288c6b9baa8a30d3e990ebdbe8cf9a3d5acabcb9f771"},
	{"ZapfDingbats", "widthsZapfDingbats", "66e3a6b7d19c2a87e374eabc92a84f86d00884ec242f6ad3253999c408c56a40"},
}

// metrics is what the tables take from one AFM file. The advances are those of
// the font's built-in encoding, in thousandths of the font size.
type metrics struct {
	name, notice string
	advances     [256]uint16
	bottom, top  int
}

func main() {
	dir := flag.String("afm", "", "directory of the Core 14 AFM files (default: the pdfcpu module)")
	out := flag.String("out", defaultOutput, "output file")
	flag.Parse()
	if err := run(*dir, *out); err != nil {
		fmt.Fprintln(os.Stderr, "gen-standard-fonts:", err)
		os.Exit(1)
	}
}

func run(dir, out string) error {
	if dir == "" {
		var err error
		if dir, err = moduleDir(); err != nil {
			return err
		}
	}
	code, err := generate(dir)
	if err != nil {
		return err
	}
	return os.WriteFile(out, code, 0o644)
}

func moduleDir() (string, error) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", afmModule).Output()
	if err != nil {
		return "", fmt.Errorf("find module %s: %w", afmModule, err)
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", fmt.Errorf("module %s is not in the module cache; run go mod download", afmModule)
	}
	return filepath.Join(root, filepath.FromSlash(afmFolder)), nil
}

func readPinned(dir, name, want string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("%s has SHA-256 %s, want %s", name, got, want)
	}
	return data, nil
}

var noticeText = regexp.MustCompile(`This file and the 14 PostScript[^<]*AFM files\.`)

// permission returns the paragraph that has to stay with the AFM data.
func permission(dir string) (string, error) {
	data, err := readPinned(dir, noticeFile, noticeSHA256)
	if err != nil {
		return "", err
	}
	text := noticeText.Find(data)
	if text == nil {
		return "", fmt.Errorf("%s has no permission paragraph", noticeFile)
	}
	return string(text), nil
}

func parse(data []byte) (metrics, error) {
	var m metrics
	var box, count bool
	glyphs, want := 0, 0
	for line := range strings.Lines(string(data)) {
		key, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		fields := strings.Fields(rest)
		var err error
		switch key {
		case "FontName":
			m.name = rest
		case "Notice":
			m.notice = rest
		case "FontBBox":
			if len(fields) != 4 {
				return m, fmt.Errorf("bad line %q", line)
			}
			var low, high error
			m.bottom, low = strconv.Atoi(fields[1])
			m.top, high = strconv.Atoi(fields[3])
			err, box = errors.Join(low, high), true
		case "StartCharMetrics":
			want, err = strconv.Atoi(rest)
			count = true
		case "C":
			err = m.addGlyph(rest)
			glyphs++
		}
		if err != nil {
			return m, fmt.Errorf("bad line %q: %w", line, err)
		}
	}
	if m.name == "" || m.notice == "" || !box || !count || glyphs != want {
		return m, fmt.Errorf("incomplete AFM file for %q: %d of %d glyphs", m.name, glyphs, want)
	}
	return m, nil
}

// addGlyph reads the rest of a line such as "C 32 ; WX 278 ; N space ; B 0 0 0 0 ;".
// A glyph that the built-in encoding does not use has the code -1.
func (m *metrics) addGlyph(rest string) error {
	parts := strings.Split(rest, ";")
	if len(parts) < 2 {
		return errors.New("no width")
	}
	code, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return err
	}
	width, ok := strings.CutPrefix(strings.TrimSpace(parts[1]), "WX ")
	if !ok {
		return errors.New("no width")
	}
	advance, err := strconv.ParseUint(width, 10, 16)
	if err != nil {
		return err
	}
	switch {
	case code == -1:
		return nil
	case code < 0 || code > 255:
		return fmt.Errorf("code %d is out of range", code)
	case m.advances[code] != 0:
		return fmt.Errorf("code %d is listed twice", code)
	}
	m.advances[code] = uint16(advance)
	return nil
}

const header = `// Code generated by scripts/gen-standard-fonts; DO NOT EDIT.

package contrast

// Metrics of the standard 14 Type 1 fonts, used when an unembedded standard font
// omits FontDescriptor. Each width table is indexed by the codes of the font's
// built-in encoding; 0 marks a code without a glyph. bottom and top are the lower
// and upper edge of FontBBox as fractions of the font size.
//
// The values are taken from Adobe's Core 14 AFM files, with modifications: only
// the advance widths of encoded glyphs and the vertical extent of FontBBox are
// kept, as Go tables. The notice that accompanies those files (MustRead.html) and
// their copyright notices follow; docs/adobe-core14-afm-license.md has them too.
//
`

func generate(dir string) ([]byte, error) {
	notice, err := permission(dir)
	if err != nil {
		return nil, err
	}
	var fonts []metrics
	var copyrights []string
	for _, s := range sources {
		data, err := readPinned(dir, s.font+".afm", s.sha256)
		if err != nil {
			return nil, err
		}
		m, err := parse(data)
		if err != nil {
			return nil, err
		}
		if m.name != s.font {
			return nil, fmt.Errorf("%s.afm describes %s", s.font, m.name)
		}
		fonts = append(fonts, m)
		if !slices.Contains(copyrights, m.notice) {
			copyrights = append(copyrights, m.notice)
		}
	}

	var out bytes.Buffer
	out.WriteString(header)
	fmt.Fprintf(&out, "// %s\n", notice)
	for _, line := range copyrights {
		fmt.Fprintf(&out, "//\n// %s\n", line)
	}
	tables := map[string][256]uint16{}
	for i, s := range sources {
		advances := fonts[i].advances
		if written, ok := tables[s.table]; ok {
			if written != advances {
				return nil, fmt.Errorf("%s differs from the other fonts of %s", s.font, s.table)
			}
			continue
		}
		tables[s.table] = advances
		fmt.Fprintf(&out, "\nvar %s = [256]uint16{\n", s.table)
		for row := range slices.Chunk(advances[:], 16) {
			for _, advance := range row {
				fmt.Fprintf(&out, "%d, ", advance)
			}
			out.WriteByte('\n')
		}
		out.WriteString("}\n")
	}
	out.WriteString("\nvar standardFonts = map[string]standardFont{\n")
	for i, s := range sources {
		fmt.Fprintf(&out, "%q: {advances: &%s, bottom: %s, top: %s},\n",
			s.font, s.table, fraction(fonts[i].bottom), fraction(fonts[i].top))
	}
	out.WriteString("}\n")
	return format.Source(out.Bytes())
}

func fraction(thousandths int) string {
	return strconv.FormatFloat(float64(thousandths)/1000, 'f', -1, 64)
}
