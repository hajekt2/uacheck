package facts_test

import (
	"bytes"
	"context"
	"errors"
	"math"
	"regexp"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestInfoTitleWithoutDocument(t *testing.T) {
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	for name, doc := range map[string]*facts.Document{"nil": nil, "unread": {}} {
		got, err := doc.InfoTitle(t.Context())
		if want := (facts.InfoTitle{Why: facts.WhyMissing}); err != nil || got != want {
			t.Errorf("%s: InfoTitle = %+v, %v; want %+v", name, got, err, want)
		}
		if got, err := doc.InfoTitle(stopped); got != (facts.InfoTitle{}) || !errors.Is(err, context.Canceled) {
			t.Errorf("%s: stopped InfoTitle = %+v, %v", name, got, err)
		}
	}
}

// stoppingContext is canceled after it was asked this often.
type stoppingContext struct {
	context.Context
	after, asked int
}

func (c *stoppingContext) Err() error {
	if c.asked++; c.asked > c.after {
		return context.Canceled
	}
	return nil
}

// A stop at any point, also while the Info or Title object is read, leaves no
// answer.
func TestInfoTitleStopped(t *testing.T) {
	data := pdftest.SerializeWithInfo([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Count 0 /Kids [] >>", "<< /Title 4 0 R >>", "(Words)"}, 3)
	read := func(after int) (facts.InfoTitle, int, error) {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		ctx := &stoppingContext{Context: t.Context(), after: after}
		got, err := doc.InfoTitle(ctx)
		return got, ctx.asked, err
	}
	whole, asked, err := read(math.MaxInt)
	if want := (facts.InfoTitle{State: facts.Present, Text: "Words"}); err != nil || whole != want {
		t.Fatalf("InfoTitle = %+v, %v; want %+v", whole, err, want)
	}
	// The start, the trailers, both objects and the end ask.
	if asked < 5 {
		t.Fatalf("the context was asked %d times", asked)
	}
	for after := range asked {
		if got, _, err := read(after); got != (facts.InfoTitle{}) || !errors.Is(err, context.Canceled) {
			t.Errorf("stopped after %d: InfoTitle = %+v, %v", after, got, err)
		}
	}
}

// A repeated Encrypt entry leaves open whether the strings are ciphertext.
func TestInfoTitleRepeatedEncrypt(t *testing.T) {
	title := "<< /Title (Words) >>"
	data, err := pdftest.EncryptWithRC4Passwords(t.Context(), pdftest.TitleV2(&title, nil), "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	entry := string(regexp.MustCompile(`/Encrypt \d+ 0 R`).Find(data))
	present := facts.InfoTitle{State: facts.Present, Text: "Words"}
	repeated := facts.InfoTitle{Why: facts.WhyDuplicateKey}
	// The reader refuses a file where null comes last.
	for _, c := range []struct {
		entries string
		want    facts.InfoTitle
	}{{entry, present}, {entry + entry, repeated}, {"/Encrypt null" + entry, repeated}} {
		doc, err := facts.Open(t.Context(), bytes.Replace(data, []byte(entry), []byte(c.entries), 1))
		if err != nil {
			t.Fatalf("%s: %v", c.entries, err)
		}
		if got, err := doc.InfoTitle(t.Context()); err != nil || got != c.want {
			t.Errorf("%s: InfoTitle = %+v, %v; want %+v", c.entries, got, err, c.want)
		}
	}
}
