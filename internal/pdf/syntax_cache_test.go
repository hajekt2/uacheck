package pdf

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
)

type syntaxResult struct {
	value SyntaxValue
	err   string
}

func syntaxResults(t *testing.T, data []byte, cache bool) ([]syntaxResult, *Document) {
	t.Helper()
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if !cache {
		doc.syntaxCache = nil
		doc.objectStreamPrologCache = nil
	}
	results := make([]syntaxResult, 0, len(doc.Objects))
	for _, object := range doc.Objects {
		if object.Free || object.Generation == nil {
			continue
		}
		if !cache {
			doc.syntaxCache = nil
		}
		value, err := doc.SyntaxObject(t.Context(), Ref{Object: object.Object, Generation: *object.Generation})
		if !cache {
			doc.syntaxCache = nil
		}
		result := syntaxResult{value: value}
		if err != nil {
			result.err = err.Error()
		}
		results = append(results, result)
	}
	return results, doc
}

func TestSyntaxCacheOnOffEquivalence(t *testing.T) {
	objectStream, err := pdftest.ObjectStreamTitle(true, "(Title)")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{name: "classic", data: pdftest.Form(false)},
		{name: "object stream", data: objectStream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cached, doc := syntaxResults(t, tc.data, true)
			uncached, _ := syntaxResults(t, tc.data, false)
			if !reflect.DeepEqual(cached, uncached) {
				t.Fatal("cache changed SyntaxObject values or errors")
			}
			copy := *doc
			if copy.syntaxCache != doc.syntaxCache || copy.objectStreamPrologCache != doc.objectStreamPrologCache {
				t.Fatal("Document value copy does not share reader caches")
			}
			if tc.name == "object stream" && len(doc.objectStreamPrologCache.values) != 1 {
				t.Fatalf("decoded prologs cached for %d streams, want one", len(doc.objectStreamPrologCache.values))
			}
		})
	}
}

func TestSyntaxCacheKeepsNodeLimitErrors(t *testing.T) {
	data := pdftest.Form(false)
	cached, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	uncached, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	ref := *cached.CatalogRef
	cached.reader.limits.Nodes = 1
	uncached.reader.limits.Nodes = 1
	cachedValue, cachedErr := cached.SyntaxObject(t.Context(), ref)
	uncached.syntaxCache = nil
	uncachedValue, uncachedErr := uncached.SyntaxObject(t.Context(), ref)
	if cachedErr == nil || uncachedErr == nil || !strings.Contains(cachedErr.Error(), "PDF traversal node limit exceeded") || !strings.Contains(uncachedErr.Error(), "PDF traversal node limit exceeded") {
		t.Fatalf("node-limit errors: cached=%v uncached=%v", cachedErr, uncachedErr)
	}
	if !reflect.DeepEqual(cachedValue, uncachedValue) || cachedErr.Error() != uncachedErr.Error() {
		t.Fatal("cache changed node-limit failure")
	}

	cached.reader.limits.Nodes = DefaultLimits().Nodes
	value, err := cached.SyntaxObject(t.Context(), ref)
	if err == nil || !strings.Contains(err.Error(), "PDF traversal node limit exceeded") || !reflect.DeepEqual(value, cachedValue) {
		t.Fatal("deterministic node-limit error was not reused", err)
	}
	if entry, ok := cached.syntaxCache.values[ref]; !ok || entry.err == nil || !strings.Contains(entry.err.Error(), "PDF traversal node limit exceeded") {
		t.Fatal("node-limit failure missing from syntax cache")
	}
}

func TestSyntaxCacheDoesNotKeepContextErrors(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Form(false))
	if err != nil {
		t.Fatal(err)
	}
	ref := *doc.CatalogRef
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.SyntaxObject(ctx, ref); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller returned %v", err)
	}
	if _, ok := doc.syntaxCache.values[ref]; ok {
		t.Fatal("caller cancellation entered syntax cache")
	}

	doc.reader.limits.Timeout = -time.Second
	if _, err := doc.SyntaxObject(t.Context(), ref); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("per-call timeout returned %v", err)
	}
	if _, ok := doc.syntaxCache.values[ref]; ok {
		t.Fatal("per-call deadline entered syntax cache")
	}
	doc.reader.limits.Timeout = DefaultLimits().Timeout
	if value, err := doc.SyntaxObject(t.Context(), ref); err != nil || value.Kind != "dictionary" {
		t.Fatalf("retry after timeout failed: value=%+v err=%v", value, err)
	}
}

func TestObjectStreamPrologCacheCopyAndNoCache(t *testing.T) {
	data, err := pdftest.ObjectStreamTitle(true, "(Title)")
	if err != nil {
		t.Fatal(err)
	}
	cached, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	uncached, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	uncached.objectStreamPrologCache = nil
	refs := []Ref{{Object: 1}, {Object: 5}, {Object: 6}, {Object: 7}}
	for _, ref := range refs {
		wCached := *cached.reader
		wCached.ctx, wCached.nodes = t.Context(), 0
		wUncached := *uncached.reader
		wUncached.ctx, wUncached.nodes = t.Context(), 0
		cachedProof := objectRawProof{w: &wCached}
		uncachedProof := objectRawProof{w: &wUncached}
		cachedOK, cachedErr := cachedProof.physicalIdentity(ref)
		uncachedOK, uncachedErr := uncachedProof.physicalIdentity(ref)
		if cachedOK != uncachedOK || errorString(cachedErr) != errorString(uncachedErr) {
			t.Fatalf("physical identity differs for %+v: cached=%t/%v uncached=%t/%v", ref, cachedOK, cachedErr, uncachedOK, uncachedErr)
		}
	}
	copy := *cached
	if copy.objectStreamPrologCache != cached.objectStreamPrologCache || len(cached.objectStreamPrologCache.values) != 1 {
		t.Fatal("object-stream prolog cache was not shared and reused")
	}
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
