package main

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The README and the usage page state the commands, flags, formats and exit codes
// of the program.
func TestDocsMatchProgram(t *testing.T) {
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	readme, usage := read("../../README.md"), read("../../docs/usage.md")

	firstColumn := func(heading string) []string {
		_, section, found := strings.Cut(readme, "\n## "+heading+"\n")
		if !found {
			t.Fatalf("README has no section %q", heading)
		}
		section, _, _ = strings.Cut(section, "\n## ")
		var cells []string
		for _, row := range regexp.MustCompile("(?m)^\\| `?([a-z0-9]+)`?[^|]*\\|").FindAllStringSubmatch(section, -1) {
			cells = append(cells, row[1])
		}
		return cells
	}
	formats := []string{formatText, formatJSON, formatJSONL, formatSARIF}
	if got := firstColumn("Output formats"); !slices.Equal(got, formats) {
		t.Errorf("README lists the formats %q, the program has %q", got, formats)
	}
	var codes []string
	for _, code := range []int{ExitOK, ExitFindings, ExitUsage, ExitUnreadable, ExitInternal, ExitTimeout, ExitIncomplete} {
		codes = append(codes, strconv.Itoa(code))
	}
	if got := firstColumn("Exit codes"); !slices.Equal(got, codes) {
		t.Errorf("README lists the exit codes %q, the program has %q", got, codes)
	}
	var order []string
	for _, code := range bySeriousness {
		order = append(order, strconv.Itoa(code))
	}
	if want := "in the order " + strings.Join(order, ", "); !strings.Contains(usage, want) {
		t.Errorf("the usage page does not say %q", want)
	}

	var documented []string
	// Only code counts: prose can start a line with the name of the program.
	var code []string
	for _, match := range regexp.MustCompile("(?s)```[a-z]*\n(.*?)```|`([^`\n]+)`").FindAllStringSubmatch(readme+usage, -1) {
		code = append(code, match[1]+match[2])
	}
	joined := strings.ReplaceAll(strings.Join(code, "\n"), "\\\n", " ")
	command := regexp.MustCompile(`(?m)^uacheck ([a-z]+)([^#>\n]*)`)
	for _, match := range command.FindAllStringSubmatch(joined, -1) {
		name := match[1]
		documented = append(documented, name)
		var stdout, stderr bytes.Buffer
		args := []string{name}
		if !slices.Contains([]string{"schema", "version", "help"}, name) {
			args = append(args, "-h")
		}
		if code := run(args, &stdout, &stderr); code != ExitOK {
			t.Errorf("uacheck %s: exit %d, %s", name, code, stderr.String())
			continue
		}
		for _, flag := range regexp.MustCompile(`(?:^|[ \[])(-[a-z][a-z-]*)`).FindAllStringSubmatch(match[2], -1) {
			if flag[1] != "-h" && !strings.Contains(stdout.String(), "  "+flag[1]) {
				t.Errorf("uacheck %s has no flag %s", name, flag[1])
			}
		}
	}
	_, listed, _ := strings.Cut(help, "\nCOMMANDS\n")
	listed, _, _ = strings.Cut(listed, "\n\n")
	for line := range strings.Lines(listed) {
		if name := strings.Fields(line)[0]; !slices.Contains(documented, name) {
			t.Errorf("no page shows the command %q", name)
		}
	}
}
