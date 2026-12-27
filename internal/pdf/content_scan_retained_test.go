package pdf

import (
	"strings"
	"testing"
)

// The checks path reads content through ContentScanner, so its own bound on the
// values held for one operator needs its own test.
func TestContentScannerRetainedValuesAreBounded(t *testing.T) {
	data := []byte("[" + strings.Repeat("0 ", 1<<20) + "] TJ")
	budget := 10 * 100000
	s := NewContentScanner(data, &budget)
	if _, _, ok, err := s.Next(); ok || err == nil {
		t.Fatalf("one array of %d members was held for one operator: ok=%v err=%v", 1<<20, ok, err)
	}
}

// The scanner resets the retained count for every operator, so a long stream of
// small operators is not mistaken for one oversized operand list.
func TestContentScannerResetsRetainedPerOperator(t *testing.T) {
	data := []byte(strings.Repeat("0 0 m ", 60000) + "0 0 m")
	s := NewContentScanner(data, nil)
	operators := 0
	for {
		_, _, ok, err := s.Next()
		if err != nil {
			t.Fatalf("operator %d: %v", operators, err)
		}
		if !ok {
			break
		}
		operators++
	}
	if operators != 60001 {
		t.Fatalf("operators = %d, want 60001", operators)
	}
}
