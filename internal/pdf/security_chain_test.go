package pdf

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

// shadowedDictionary adds a revision to a file of revision 4 with P -4. Its
// table gives the encryption dictionary P -516. A copy with P -4 follows that no
// table lists, and damage keeps the reader from walking the tables, so it can
// take the copy it finds last.
func shadowedDictionary(t *testing.T, damage string) []byte {
	t.Helper()
	data, err := pdftest.EncryptPermissions(t.Context(), pdftest.Catalog(pdftest.CatalogXMP), 4, true, 0xfffffffc)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	number := doc.EncryptRef.Object
	text := string(data)
	start := strings.Index(text, fmt.Sprintf("\n%d 0 obj", number)) + 1
	start += strings.Index(text[start:], "obj") + len("obj")
	dictionary := strings.TrimSpace(text[start : start+strings.Index(text[start:], "endobj")])
	trailer := strings.TrimSuffix(strings.TrimSpace(text[strings.LastIndex(text, "trailer")+len("trailer"):strings.LastIndex(text, "startxref")]), ">>")
	previous, _, err := classicStartXRef(data)
	if err != nil {
		t.Fatal(err)
	}
	out := bytes.Clone(data)
	if damage == "older table" {
		out = bytes.Replace(out, []byte("\nxref\n"), []byte("\nxreF\n"), 1)
	}
	newer := len(out)
	out = fmt.Appendf(out, "%d 0 obj\n%s\nendobj\n", number, strings.Replace(dictionary, "/P -4", "/P -516", 1))
	out = fmt.Appendf(out, "%d 0 obj\n%s\nendobj\n", number, dictionary)
	if damage == "Prev" {
		previous = 17 // no table stands there
	}
	table := len(out)
	return fmt.Appendf(out, "xref\n%d 1\n%010d 00000 n \ntrailer\n%s/Prev %d >>\nstartxref\n%d\n%%%%EOF\n", number, newer, trailer, previous, table)
}

func TestSecurityOfAShadowedDictionaryIsUnverified(t *testing.T) {
	for _, damage := range []string{"Prev", "older table"} {
		t.Run(damage, func(t *testing.T) {
			doc, err := Read(t.Context(), shadowedDictionary(t, damage))
			if err != nil {
				t.Fatal(err)
			}
			security := doc.Facts.Encryption.Security
			if doc.Facts.XRefChainComplete || security.SourceVerified {
				t.Fatalf("complete %v, verified %v", doc.Facts.XRefChainComplete, security.SourceVerified)
			}
			if security.SourceReason != "security_xref_chain_unverified" || security.AuthenticationReason != "security_source_unverified" ||
				security.StandardParameters != (ParameterCertificate{Reason: "security_source_unverified"}) || security.Authentication != "unsupported" {
				t.Fatalf("reasons %+v", security)
			}
		})
	}
}

// The file and its tables are sound here. Only the entry that a table gives one
// object of the dictionary is changed, so that it is not the one the reader used.
func TestSecurityNeedsTheEntryTheReaderUsed(t *testing.T) {
	// The standard handler with an empty user password, and P as an object of its
	// own (ISO 32000-1, algorithms 2 to 4).
	id, err := hex.DecodeString("73796e74686574696331")
	if err != nil {
		t.Fatal(err)
	}
	indirect := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << >> >>",
		"<< /Filter /Standard /V 1 /R 2 /Length 40 /P 5 0 R /O <c92422687facee686e373f10b5c7d04738053152f7e2ee30e11c69ec442576ab> /U <57bfdc47da9899a662a3b82680dc05b36aac7581b29791d5f00e5cb4f1a99eb6> >>",
		"-4",
	})
	indirect = bytes.Replace(indirect, []byte("/Root 1 0 R >>\nstartxref"),
		fmt.Appendf(nil, "/Root 1 0 R /Encrypt 4 0 R /ID [<%x><%x>] >>\nstartxref", id, id), 1)
	doc := assertPhysicalProof(t, indirect)
	if security := doc.Facts.Encryption.Security; security == nil || !security.SourceVerified || security.P.Value == nil || *security.P.Value != -4 {
		t.Fatalf("sound file: %+v", security)
	}
	changes := map[string]func(map[int]physicalEntry, int){
		"another offset":     func(m map[int]physicalEntry, n int) { e := m[n]; e.field++; m[n] = e },
		"another generation": func(m map[int]physicalEntry, n int) { e := m[n]; e.tail++; m[n] = e },
		"free":               func(m map[int]physicalEntry, n int) { e := m[n]; e.kind = 0; m[n] = e },
		"in an object stream": func(m map[int]physicalEntry, n int) {
			m[n] = physicalEntry{kind: 2, field: 1}
		},
		"no entry": func(m map[int]physicalEntry, n int) { delete(m, n) },
	}
	for object, what := range map[int]string{4: "dictionary", 5: "indirect P"} {
		for name, change := range changes {
			t.Run(what+" "+name, func(t *testing.T) {
				w := *doc.reader
				w.ctx = t.Context()
				w.nodes = 0
				chain, err := w.physicalChain()
				if err != nil {
					t.Fatal(err)
				}
				change(chain[0][0].entries, object)
				in, err := w.readSecurity(chain[0])
				if err == nil || err.Error() != "security_xref_entry_mismatch" || in.facts.SourceVerified {
					t.Fatalf("verified %v, %v", in.facts.SourceVerified, err)
				}
			})
		}
	}
}

// In sound files of every layout each object in use is where its tables put it.
func TestReaderUsedInSoundLayouts(t *testing.T) {
	objectStream, err := pdftest.ObjectStream(true)
	if err != nil {
		t.Fatal(err)
	}
	title := "<< /Title (Annual report) >>"
	bodies := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Kind /Spare >>",
	}
	for name, tc := range map[string]struct {
		data       []byte
		compressed bool
	}{
		"one table":       {data: pdftest.Catalog(pdftest.CatalogXMP)},
		"two revisions":   {data: proofIncrement(t, pdftest.Catalog(pdftest.CatalogXMP), "", "")},
		"object stream":   {data: objectStream, compressed: true},
		"compressed":      {data: pdftest.CompressedDocument(bodies, 2, 4), compressed: true},
		"hybrid":          {data: pdftest.HybridDocument(bodies, 4, 0, false)},
		"hybrid override": {data: pdftest.HybridDocument(bodies, 4, 0, true)},
		"linearized":      {data: pdftest.LinearizedTitleV2(title, nil, false)},
		"linear streams":  {data: pdftest.LinearizedTitleV2(title, nil, true)},
		"linear hybrid":   {data: pdftest.LinearizedHybridTitleV2(title)},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := Read(t.Context(), tc.data)
			if err != nil {
				t.Fatal(err)
			}
			w := *doc.reader
			w.ctx = t.Context()
			w.nodes = 0
			chain, err := w.physicalChain()
			if err != nil {
				t.Fatal(err)
			}
			var flat []*physicalXRef
			for _, r := range chain {
				flat = append(flat, r...)
			}
			used, compressed := 0, 0
			for number, entry := range w.cpu.Table {
				if number == 0 || entry == nil || entry.Free || entry.Generation == nil {
					continue
				}
				if !w.readerUsed(flat, Ref{Object: number, Generation: *entry.Generation}) {
					t.Errorf("object %d is refused", number)
				}
				used++
				if entry.ObjectStream != nil {
					compressed++
				}
			}
			if used == 0 || tc.compressed && compressed == 0 {
				t.Fatalf("%d objects, %d compressed", used, compressed)
			}
		})
	}
}

// A key that locates or lays out cross-reference entries may be listed once.
func TestSecurityWithARepeatedCrossReferenceKey(t *testing.T) {
	data, err := pdftest.EncryptPermissions(t.Context(), pdftest.Catalog(pdftest.CatalogXMP), 4, true, 0xfffffffc)
	if err != nil {
		t.Fatal(err)
	}
	// The trailer follows its table, so no offset moves.
	at := bytes.LastIndex(data, []byte("/Size "))
	for _, entries := range []string{"/W[]/W[]", "/Index[]/Index[]", "/#57 []/W[]", "size",
		"/Filter[]/Filter[]", "/DecodeParms<<>>/DecodeParms<<>>", "/Length 1/Length 1",
		"/DecodeParms<</A 1/A 1>>", "/DecodeParms[<</A 1/A 1>>]"} {
		if entries == "size" {
			end := at + len("/Size ")
			for data[end] >= '0' && data[end] <= '9' {
				end++
			}
			entries = string(data[at:end])
		}
		doc, err := Read(t.Context(), slices.Concat(data[:at], []byte(entries), data[at:]))
		if err != nil {
			t.Fatalf("%s: %v", entries, err)
		}
		if security := doc.Facts.Encryption.Security; security.SourceVerified || security.SourceReason != "security_xref_key_repeated" {
			t.Errorf("%s: verified %v, %q", entries, security.SourceVerified, security.SourceReason)
		}
	}
	// A repeated key in any other value says nothing about the entries.
	for _, entries := range []string{"", "/DecodeParms<</A 1>>", "/Other<</A 1/A 1>>"} {
		doc, err := Read(t.Context(), slices.Concat(data[:at], []byte(entries), data[at:]))
		if err != nil || !doc.Facts.Encryption.Security.SourceVerified {
			t.Fatalf("sound file %q: %v", entries, err)
		}
	}
}

// In a hybrid revision an entry in use in the table comes before the stream
// that supplements it (ISO 32000-1, 7.5.8.4). The stream has the entries that
// the table lists as free or not at all.
func TestSelectedEntryOfAHybridRevision(t *testing.T) {
	inUse := func(offset int64) physicalEntry { return physicalEntry{kind: 1, field: offset} }
	free := physicalEntry{kind: 0}
	table := &physicalXRef{offset: 900, kind: "classic", trailer: types.Dict{"XRefStm": types.Integer(700), "Prev": types.Integer(100)},
		entries: map[int]physicalEntry{1: inUse(10), 2: free, 4: inUse(40)}}
	stream := &physicalXRef{offset: 700, kind: "stream", trailer: types.Dict{},
		entries: map[int]physicalEntry{1: inUse(11), 2: inUse(21), 3: inUse(31)}}
	older := &physicalXRef{offset: 100, kind: "classic", trailer: types.Dict{},
		entries: map[int]physicalEntry{1: inUse(12), 2: inUse(22), 3: inUse(32), 5: inUse(52)}}
	for number, want := range map[int]physicalEntry{1: inUse(10), 2: inUse(21), 3: inUse(31), 4: inUse(40), 5: inUse(52)} {
		if got, found := selectedEntry([]*physicalXRef{table, stream, older}, number); !found || got != want {
			t.Errorf("object %d: %+v %v, want %+v", number, got, found, want)
		}
	}
	delete(stream.entries, 2)
	if got, found := selectedEntry([]*physicalXRef{table, stream, older}, 2); !found || got != free {
		t.Errorf("free in the table only: %+v %v", got, found)
	}
}
