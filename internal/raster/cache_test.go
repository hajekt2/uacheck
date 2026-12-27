package raster

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/klippa-app/go-pdfium"
	"github.com/tetratelabs/wazero"
)

// These tests pin the cache's safety rules, which are performance plumbing: a
// cache must never delete a file it did not write, must not be used through a
// directory other users can write, must survive a damaged entry and a panic in
// the binding, and must fall back to an in-memory pool instead of failing a
// check.

// rcCacheTestEntry is one entry name in wazero's format.
const rcCacheTestEntry = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestClearCompilationCacheRemovesOnlyItsOwnEntries proves the clear touches only
// the files wazero names, inside real wazero-* directories, and reports what it
// removed.
func TestClearCompilationCacheRemovesOnlyItsOwnEntries(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "wazero-v1.2.3-amd64-linux")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatalf("create the version directory: %v", err)
	}
	written := map[string]string{
		filepath.Join(sub, rcCacheTestEntry):          "entry",
		filepath.Join(sub, rcCacheTestEntry+".7.tmp"): "temporary entry",
		filepath.Join(sub, "notes.txt"):               "foreign file in the version directory",
		filepath.Join(sub, "0123456789abcdef"):        "a short hex name is not an entry",
	}
	for path, content := range written {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	kept := []string{
		filepath.Join(sub, "notes.txt"),
		filepath.Join(sub, "0123456789abcdef"),
	}
	// A foreign directory and a file outside the version directory stay.
	mydata := filepath.Join(dir, "mydata")
	if err := os.MkdirAll(mydata, 0o700); err != nil {
		t.Fatalf("create a foreign directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mydata, "notes.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatalf("write a foreign file: %v", err)
	}
	kept = append(kept, filepath.Join(mydata, "notes.txt"), filepath.Join(dir, "mydata"))
	// A symlinked wazero directory is not a real directory, so the entry behind
	// it stays even though its name is an entry name.
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, rcCacheTestEntry), []byte("kept"), 0o600); err != nil {
		t.Fatalf("write the symlink target: %v", err)
	}
	link := filepath.Join(dir, "wazero-v0.0.1-amd64-linux")
	if err := os.Symlink(elsewhere, link); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatalf("link a version directory: %v", err)
		}
	} else {
		kept = append(kept, filepath.Join(elsewhere, rcCacheTestEntry), link)
	}

	if removed := clearCompilationCache(dir); removed != 2 {
		t.Fatalf("cleared %d entries, want the entry and its temporary file (2)", removed)
	}
	if _, err := os.Stat(filepath.Join(sub, rcCacheTestEntry)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the entry survived the clear")
	}
	if _, err := os.Stat(filepath.Join(sub, rcCacheTestEntry+".7.tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the temporary entry survived the clear")
	}
	for _, path := range kept {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s was removed by the clear: %v", path, err)
		}
	}
}

// TestCacheDirectoryPrivacy proves the cache is used only through a real
// directory owned by this user that no group or other user can write: a
// world-writable directory, a symlink and a file are all rejected.
func TestCacheDirectoryPrivacy(t *testing.T) {
	private := filepath.Join(t.TempDir(), "cache")
	if runtime.GOOS == "windows" {
		// On Windows Go reports 0777 for normal directories (without the
		// read-only attribute) and uacheck cannot verify who may write the
		// directory, so the persistent cache is disabled.
		if cacheDirUsable(private) {
			t.Fatalf("a cache directory should not be usable on Windows")
		}
		return
	}
	if !cacheDirUsable(private) {
		t.Fatalf("a new cache directory is not usable")
	}
	info, err := os.Stat(private)
	if err != nil {
		t.Fatalf("stat a new cache directory: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o700 {
		t.Fatalf("a new cache directory is %04o, want 0700", mode)
	}
	worldWritable := filepath.Join(t.TempDir(), "cache")
	if err := os.MkdirAll(worldWritable, 0o777); err != nil {
		t.Fatalf("create a world-writable directory: %v", err)
	}
	if err := os.Chmod(worldWritable, 0o777); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if cacheDirUsable(worldWritable) {
		t.Fatalf("a world-writable cache directory is used")
	}
	// A wazero-* subdirectory that another user could write rejects the whole
	// cache, because entries in it run as native code.
	groupWritable := filepath.Join(t.TempDir(), "cache")
	if !cacheDirUsable(groupWritable) {
		t.Fatalf("a new cache directory is not usable")
	}
	version := filepath.Join(groupWritable, "wazero-v1.2.3-amd64-linux")
	if err := os.MkdirAll(version, 0o770); err != nil {
		t.Fatalf("create a group-writable version directory: %v", err)
	}
	if err := os.Chmod(version, 0o770); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if cacheDirUsable(groupWritable) {
		t.Fatalf("a group-writable version directory is used")
	}
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "cache")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("link the cache directory: %v", err)
	}
	if cacheDirUsable(link) {
		t.Fatalf("a symlinked cache directory is used")
	}
	file := filepath.Join(t.TempDir(), "cache")
	if err := os.WriteFile(file, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("write a file: %v", err)
	}
	if cacheDirUsable(file) {
		t.Fatalf("a file is used as the cache directory")
	}
	if cacheDirUsable(filepath.Join(file, "below")) {
		t.Fatalf("a path below a file is used as the cache directory")
	}
}

// TestUnwritableCacheDirectoryStartsOnce proves an unusable cache directory costs
// no wasted compile: the pool starts in memory on the first attempt and the check
// still renders.
func TestUnwritableCacheDirectoryStartsOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not enforce read-only directory mode for file creation")
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only directory")
	}
	dir := filepath.Join(t.TempDir(), "cache")
	if err := os.MkdirAll(dir, 0o500); err != nil {
		t.Fatalf("create a read-only cache directory: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Setenv(CompilationCacheEnv, dir)
	if err := Close(); err != nil {
		t.Fatalf("release the pool: %v", err)
	}
	fixtures := loadRasterFixtures(t)
	before := PoolStarts()
	if _, err := renderTextOff(fixtures[0].PDF, 0, 1); err != nil {
		t.Fatalf("render with an unwritable cache: %v", err)
	}
	if got := PoolStarts() - before; got != 1 {
		t.Fatalf("an unwritable cache cost %d pool start attempts, want 1", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read an unwritable cache directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("an unwritable cache directory holds %d entries, want none", len(entries))
	}
	if err := Close(); err != nil {
		t.Fatalf("release the pool: %v", err)
	}
}

// TestStartPoolFallbackRetriesAndFallsBack proves each branch of the fallback:
// a first start that removed nothing goes straight to memory, a damaged entry is
// cleared and started again, and a start that still fails ends in memory.
func TestStartPoolFallbackRetriesAndFallsBack(t *testing.T) {
	noPool := func(dir string) (pdfium.Pool, wazero.CompilationCache, error) {
		return nil, nil, errors.New("start " + dir)
	}
	t.Run("no cache directory", func(t *testing.T) {
		var dirs []string
		_, _, err := startPoolFallbackWith("", func(dir string) (pdfium.Pool, wazero.CompilationCache, error) {
			dirs = append(dirs, dir)
			return noPool(dir)
		})
		if err == nil || len(dirs) != 1 || dirs[0] != "" {
			t.Fatalf("no-cache start: dirs %v, err %v; want one in-memory attempt", dirs, err)
		}
	})
	t.Run("removed nothing", func(t *testing.T) {
		dir := t.TempDir()
		var dirs []string
		_, _, err := startPoolFallbackWith(dir, func(got string) (pdfium.Pool, wazero.CompilationCache, error) {
			dirs = append(dirs, got)
			return noPool(got)
		})
		if err == nil || len(dirs) != 2 || dirs[0] != dir || dirs[1] != "" {
			t.Fatalf("removed-nothing start: dirs %v, err %v; want the cache then memory", dirs, err)
		}
	})
	t.Run("damaged entry is retried", func(t *testing.T) {
		dir := t.TempDir()
		version := filepath.Join(dir, "wazero-v1.2.3-amd64-linux")
		if err := os.MkdirAll(version, 0o700); err != nil {
			t.Fatalf("create the version directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(version, rcCacheTestEntry), []byte("damaged"), 0o600); err != nil {
			t.Fatalf("write a damaged entry: %v", err)
		}
		var dirs []string
		_, _, err := startPoolFallbackWith(dir, func(got string) (pdfium.Pool, wazero.CompilationCache, error) {
			dirs = append(dirs, got)
			if len(dirs) == 1 {
				return noPool(got)
			}
			return nil, nil, nil
		})
		if err != nil || len(dirs) != 2 || dirs[0] != dir || dirs[1] != dir {
			t.Fatalf("damaged-entry start: dirs %v, err %v; want two cache attempts", dirs, err)
		}
	})
	t.Run("retry fails, memory last", func(t *testing.T) {
		dir := t.TempDir()
		version := filepath.Join(dir, "wazero-v1.2.3-amd64-linux")
		if err := os.MkdirAll(version, 0o700); err != nil {
			t.Fatalf("create the version directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(version, rcCacheTestEntry), []byte("damaged"), 0o600); err != nil {
			t.Fatalf("write a damaged entry: %v", err)
		}
		var dirs []string
		_, _, err := startPoolFallbackWith(dir, func(got string) (pdfium.Pool, wazero.CompilationCache, error) {
			dirs = append(dirs, got)
			return noPool(got)
		})
		if err == nil || len(dirs) != 3 || dirs[2] != "" {
			t.Fatalf("last-resort start: dirs %v, err %v; want cache, cache, memory", dirs, err)
		}
	})
}

// TestStartPoolGuardedTurnsAPanicIntoAnError proves a panic inside the binding
// does not kill the check.
func TestStartPoolGuardedTurnsAPanicIntoAnError(t *testing.T) {
	_, _, err := startPoolGuarded("", func(string) (pdfium.Pool, wazero.CompilationCache, error) {
		panic("index out of range")
	})
	if err == nil || !strings.Contains(err.Error(), "index out of range") {
		t.Fatalf("a panicking start returned %v, want an error naming the panic", err)
	}
}

// TestRefusedConfiguredCacheDirIsReportedOnce proves the refusal line: a
// configured directory the cache refuses is named once on stderr, and the
// directory the cache picks itself is reported for nobody.
func TestRefusedConfiguredCacheDirIsReportedOnce(t *testing.T) {
	var reported strings.Builder
	cacheNoticeOutput, cacheNoticeOnce = &reported, sync.Once{}
	t.Cleanup(func() {
		cacheNoticeOutput, cacheNoticeOnce = os.Stderr, sync.Once{}
	})

	refused := t.TempDir()
	if err := os.Chmod(refused, 0o777); err != nil {
		t.Fatalf("make the cache directory group- and world-writable: %v", err)
	}
	t.Setenv(CompilationCacheEnv, refused)
	if got := compilationCacheDir(); got != "" {
		t.Fatalf("a world-writable cache directory is used: %q", got)
	}
	// A second refusal of the configured directory says nothing more.
	second := filepath.Join(refused, "second")
	if err := os.MkdirAll(second, 0o777); err != nil {
		t.Fatalf("create a second world-writable cache directory: %v", err)
	}
	if err := os.Chmod(second, 0o777); err != nil {
		t.Fatalf("make the second cache directory world-writable: %v", err)
	}
	t.Setenv(CompilationCacheEnv, second)
	if got := compilationCacheDir(); got != "" {
		t.Fatalf("a world-writable cache directory is used: %q", got)
	}
	want := fmt.Sprintf("uacheck: %s=%s is not a private writable directory, so compiled PDFium code is not cached there\n", CompilationCacheEnv, refused)
	if got := reported.String(); got != want {
		t.Fatalf("refusal line = %q, want %q", got, want)
	}

	// The directory the cache picks itself is refused for nobody: the user cache
	// directory cannot hold the cache because a file stands where it belongs. The
	// line and the once are fresh here, so a line written for this refusal shows.
	var defaultRefusal strings.Builder
	cacheNoticeOutput, cacheNoticeOnce = &defaultRefusal, sync.Once{}
	base := t.TempDir()
	cacheRoot := base
	switch runtime.GOOS {
	case "darwin":
		t.Setenv("HOME", base)
		cacheRoot = filepath.Join(base, "Library", "Caches")
		if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
			t.Fatalf("create macOS user cache directory: %v", err)
		}
	case "windows":
		t.Setenv("LocalAppData", base)
	default:
		t.Setenv("XDG_CACHE_HOME", base)
	}
	t.Setenv(CompilationCacheEnv, "")
	if err := os.WriteFile(filepath.Join(cacheRoot, "uacheck"), []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("write a file where the cache directory belongs: %v", err)
	}
	if got := compilationCacheDir(); got != "" {
		t.Fatalf("an unusable user cache directory is used: %q", got)
	}
	if got := defaultRefusal.String(); got != "" {
		t.Fatalf("refusal line for the directory the cache picked itself = %q, want none", got)
	}
}
