package xmlsyntax

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCheckWellFormed(t *testing.T) {
	for _, data := range []string{
		`<r/>`, "\ufeff<r/>", " \r\n\t<r/> \r\n\t",
		`<?xml version="1.0"?><r/>`, `<?xml version='1.0' encoding='uTf-8' standalone='yes'?><r/>`,
		"<?xml\tversion \r=\n '1.0' standalone='no' ?><r/>",
		`<!--before--><?pi?><r><?pi data?><!--inside--><![CDATA[<&unknown; &#0;]]></r><!--after--><?pi end?>`,
		`<r a="&#9;&#10;&#13;&lt;&gt;&amp;&quot;&apos;">&#32;&#x20;&#0000000000000000000065;</r>`,
		`<r>&#xD7FF;&#xE000;&#xFFFD;&#x10000;&#x10FFFF;</r>`,
		`<r><?pi &unknown; &#0;?><a/><!--&unknown; &#0;--></r>`,
		`<r xmlns="urn:r" xmlns:p="urn:r" a="1" p:a="2"><child xmlns=""/></r>`,
		`<r xml:lang="en" xmlns:xml="http://www.w3.org/XML/1998/namespace"/>`,
		`<p:r p:a="1" xmlns:p="relative"/>`,
		`<r xmlns:p="urn:outer"><r xmlns:p="urn:inner"><p:a/></r><p:a/></r>`,
		`<r xmlns:p="urn:a" xmlns:q="urn:b" p:x="1" q:x="2"/>`,
		`<r xmlns="urn:a" xmlns:p="urn:a" x="1" p:x="2"/>`,
		`<r xmlns:p="urn:a&#x9;" xmlns:q="urn:a " p:x="1" q:x="2"/>`,
		`<r xmlns:p="urn:&#97;" xmlns:q="urn:b" p:x="1" q:x="2"/>`,
		`<é _a="1" a-b.c_9="2"></é >`, "<\u200c/>", "<\U00010000/>",
	} {
		t.Run(data, func(t *testing.T) {
			if err := Check(t.Context(), []byte(data)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCheckRejectsMalformedDocuments(t *testing.T) {
	for _, data := range []string{
		``, ` `, `<!--only-->`, `<?pi?>`, `text<r/>`, `<r/>text`, `<r/><r/>`, `<r/> <r/>`,
		`&#32;<r/>`, `<r/>&#x20;`, `<?xpacket begin=""?>&#9;<r/>`, `&amp;<r/>`,
		`<r a="1"b="2"/>`, `<r a='1'b='2'/>`, `<r a="1" a="2"/>`,
		`<r a=1/>`, `<r a="<"/>`, `<r a="&"/>`, `<r / >`, `<r /`, `< r/>`, `<r/ >`,
		`<r>`, `</r>`, `<r></ r>`, `<r></r a="1">`, `<r><a></r></a>`, `<r></R>`,
		`<r>&</r>`, `<r>&unknown;</r>`, `<r>&amp</r>`, `<r>&a:b;</r>`, `<r>]]></r>`,
		`<r>&#;</r>`, `<r>&#x;</r>`, `<r>&#X20;</r>`, `<r>&#-1;</r>`, `<r>&#x+41;</r>`,
		`<r>&#x1;</r>`, `<r>&#0;</r>`, `<r>&#xD800;</r>`, `<r>&#57343;</r>`, `<r>&#xFFFE;</r>`,
		`<r>&#65535;</r>`, `<r>&#x110000;</r>`, `<r>&#4294967296;</r>`, `<r>&#65</r>`,
		`<!--a--b--><r/>`, `<!--a---><r/>`, `<!--a><r/>`, `<r><!--a--b--></r>`,
		`<![CDATA[ ]]><r/>`, `<r/><![CDATA[ ]]>`, `<r><![CDATA[x]</r>`, `<!comment><r/>`,
		`<?pi/data?><r/>`, `<?pi:data?><r/>`, `<??><r/>`, `<?pi x><r/>`, `<?XML version="1.0"?><r/>`,
		` <?xml version="1.0"?><r/>`, `<!--x--><?xml version="1.0"?><r/>`,
		`<r><?xml version="1.0"?></r>`, `<r/><?xml version="1.0"?>`,
		`<?xml?><r/>`, `<?xml encoding="UTF-8"?><r/>`, `<?xml version="&#49;.0"?><r/>`,
		`<?xml version="1.0"encoding="UTF-8"?><r/>`, `<?xml version="1.0" standalone="yes" encoding="UTF-8"?><r/>`,
		`<?xml version="1.0" version="1.0"?><r/>`, `<?xml version="1.0" standalone="maybe"?><r/>`,
		`<?xml version="1.1"`, `<?xml version="1.1" bad="1"?><r/>`, `<?xml version="2.0"?><r/>`,
		`<?xml version="1."?><r/>`, `<?xml version="1.a"?><r/>`, `<?xml version="0.9"?><r/>`,
		` <?xml version="1.1"?><r/>`, `<!--x--><?xml version="1.1"?><r/>`,
		`<r><!DOCTYPE a></r>`, `<r/><!DOCTYPE a>`,
		`<:r/>`, `<r:/>`, `<r:a:b/>`, `<1r/>`, `<r 1a="v"/>`, `<r a:b:c="v"/>`,
		`<p:r/>`, `<r p:a="1"/>`, `<r xmlns:p=""/>`, `<r xmlns:p="a" xmlns:p="b"/>`,
		`<r xmlns:p="urn:a" xmlns:q="urn:a" p:x="1" q:x="2"/>`,
		"<r xmlns:p='urn:a\r\nb' xmlns:q='urn:a b' p:x='1' q:x='2'/>",
		`<r xmlns:p="urn:a&#32;b" xmlns:q="urn:a b" p:x="1" q:x="2"/>`,
		`<r xmlns:p="urn:a"><p:a/></r><p:a/>`, `<r><a xmlns:p="urn:a"/><p:a/></r>`,
		`<r xmlns:xml="urn:other"/>`, `<r xmlns:p="http://www.w3.org/XML/1998/namespace"/>`,
		`<r xmlns="http://www.w3.org/XML/1998/namespace"/>`, `<xmlns:r/>`,
		`<r xmlns:xmlns="urn:x"/>`, `<r xmlns="http://www.w3.org/2000/xmlns/"/>`,
		`<r xmlns:p="http://www.w3.org/2000/xmlns/"/>`,
		"<r>\x00</r>", "<r>\f</r>", "<r>\xff</r>", "<r>\xed\xa0\x80</r>",
		"<?pi \x01?><r/>", "<!--\x00--><r/>", "<r><![CDATA[\x01]]></r>",
	} {
		t.Run(data, func(t *testing.T) {
			if err := Check(t.Context(), []byte(data)); !errors.Is(err, ErrSyntax) {
				t.Fatalf("got %v, want syntax refusal", err)
			}
		})
	}
}

func TestCheckLimitsAndExcludedFeatures(t *testing.T) {
	for _, data := range []string{`<!DOCTYPE r><r/>`, `<!DOCTYPE r [<!ENTITY a 'x'>]><r>&a;</r>`, `<!DOCTYPE r SYSTEM 'unread.dtd'><r/>`} {
		if err := Check(t.Context(), []byte(data)); !errors.Is(err, ErrDoctype) {
			t.Fatal(err)
		}
	}
	if err := Check(t.Context(), []byte(`<?xml version="1.0" encoding="ISO-8859-1"?><r/>`)); !errors.Is(err, ErrEncoding) {
		t.Fatal(err)
	}
	for _, data := range []string{
		`<?xml version="1.1"?><r/>`,
		`<?xml version="1.1" encoding="UTF-8"?><r/>`,
		`<?xml version="1.1" encoding="UTF-8" standalone="yes"?><r/>`,
		`<?xml version="1.2"?><r/>`,
		`<?xml version="1.10"?><r/>`,
	} {
		if err := Check(t.Context(), []byte(data)); !errors.Is(err, ErrVersion) {
			t.Fatalf("%q: got %v, want ErrVersion", data, err)
		}
	}
	if err := Check(t.Context(), []byte(`<?xml version="1.1" encoding="ISO-8859-1"?><r/>`)); !errors.Is(err, ErrEncoding) {
		t.Fatal(err)
	}
	for _, depth := range []int{MaxDepth - 1, MaxDepth, MaxDepth + 1} {
		for _, leaf := range []string{`<r/>`, `<r></r>`} {
			data := strings.Repeat(`<r>`, depth-1) + leaf + strings.Repeat(`</r>`, depth-1)
			err := Check(t.Context(), []byte(data))
			if depth <= MaxDepth && err != nil || depth > MaxDepth && !errors.Is(err, ErrDepth) {
				t.Fatalf("depth %d: %v", depth, err)
			}
		}
	}
	data := []byte(`<r>` + strings.Repeat(" ", MaxBytes-len(`<r></r>`)) + `</r>`)
	if err := Check(t.Context(), data); err != nil {
		t.Fatal(err)
	}
	if err := Check(t.Context(), append(data, ' ')); !errors.Is(err, ErrSize) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Check(ctx, []byte(`<r/>`)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
