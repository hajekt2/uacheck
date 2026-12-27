package main

import (
	"fmt"
	"testing"
)

// These two launchers start a helper through "go run" with a path. Neither imports the
// helper nor names a validator.
func TestBoundaryGuardRejectsIndirectLaunchers(t *testing.T) {
	for _, helper := range []string{"validator", "provision"} {
		t.Run(helper, func(t *testing.T) {
			path := "./scripts/corpus/" + helper
			source := fmt.Sprintf(`case "__corpus-helper":
    cmd := exec.Command("go", append([]string{"run", %q}, args[1:]...)...)
    cmd.Stdout, cmd.Stderr = stdout, stderr
    if cmd.Run() != nil {
        return ExitInternal
    }
    return ExitOK`, path)
			for label, data := range map[string][]byte{
				"product source": []byte(source),
				"binary path":    []byte("\x00" + path + "\x00"),
			} {
				if marker := forbiddenProductReference(data); marker != "scripts/corpus" {
					t.Fatalf("%s launcher escaped %s guard: marker=%q", helper, label, marker)
				}
			}
		})
	}
}

func TestBoundaryGuardReferenceSpellings(t *testing.T) {
	for _, text := range []string{
		"VERAPDF", "validation-1", "./scripts/corpus",
		"../corpus/validator", "../corpus/provision",
		`exec.Command("corpus-validator", args...)`,
		`exec.Command("corpus-provision", args...)`,
		`exec.Command("go", "run", ".\\scripts\\corpus\\validator")`,
		"\x00CORPUS/PROVISION\x00",
	} {
		if forbiddenProductReference([]byte(text)) == "" {
			t.Errorf("forbidden reference accepted: %q", text)
		}
	}
	for _, text := range []string{
		"ua1.dev/uacheck/internal/report",
		`exec.CommandContext(ctx, program, workerArgs...)`,
		"native-core-1", "\x00native-worker\x00",
	} {
		if marker := forbiddenProductReference([]byte(text)); marker != "" {
			t.Errorf("native reference rejected: %q (%s)", text, marker)
		}
	}
}
