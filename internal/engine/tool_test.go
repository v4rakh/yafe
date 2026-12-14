package engine

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseFlow_Tools_PathOnly(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: bash
steps:
  - kind: shell
    cmd: echo "hello"
`
	flow, err := ParseFlow([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(flow.Tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(flow.Tools))
	}

	if flow.Tools[0].Name != "bash" {
		t.Errorf("expected name 'bash', got %q", flow.Tools[0].Name)
	}

	if flow.Tools[0].URL != "" {
		t.Errorf("expected empty URL, got %q", flow.Tools[0].URL)
	}

	if flow.Tools[0].Retries != defaultRetries {
		t.Errorf("expected retries %d, got %d", defaultRetries, flow.Tools[0].Retries)
	}
}

func TestParseFlow_Tools_WithURL(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: mytool
    url: https://example.com/mytool
    sha256: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
steps:
  - kind: shell
    cmd: mytool --version
`
	flow, err := ParseFlow([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(flow.Tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(flow.Tools))
	}

	tool := flow.Tools[0]
	if tool.Name != "mytool" {
		t.Errorf("expected name 'mytool', got %q", tool.Name)
	}
	if tool.URL != "https://example.com/mytool" {
		t.Errorf("expected URL 'https://example.com/mytool', got %q", tool.URL)
	}
	if tool.SHA256 != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Errorf("expected sha256 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', got %q", tool.SHA256)
	}
}

func TestParseFlow_Tools_Archive(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: kubectl
    url: https://example.com/kubectl.tar.gz
    path: bin/kubectl
    sha256: dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd
    retries: 3
steps:
  - kind: shell
    cmd: kubectl version
`
	flow, err := ParseFlow([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(flow.Tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(flow.Tools))
	}

	tool := flow.Tools[0]
	if tool.Path != "bin/kubectl" {
		t.Errorf("expected path 'bin/kubectl', got %q", tool.Path)
	}
	if tool.Retries != 3 {
		t.Errorf("expected retries 3, got %d", tool.Retries)
	}
}

func TestParseFlow_Tools_MultipleTools(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: jq
  - name: yq
    url: https://example.com/yq
steps:
  - kind: shell
    cmd: jq --version
`
	flow, err := ParseFlow([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(flow.Tools) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(flow.Tools))
	}

	if flow.Tools[0].Name != "jq" {
		t.Errorf("expected first tool 'jq', got %q", flow.Tools[0].Name)
	}
	if flow.Tools[1].Name != "yq" {
		t.Errorf("expected second tool 'yq', got %q", flow.Tools[1].Name)
	}
}

func TestParseFlow_Tools_MissingName(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - url: https://example.com/tool
steps:
  - kind: shell
    cmd: echo "hello"
`
	_, err := ParseFlow([]byte(yaml))
	if err == nil {
		t.Fatal("expected error for missing tool name")
	}
}

func TestParseFlow_Tools_DuplicateName(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: mytool
  - name: mytool
steps:
  - kind: shell
    cmd: echo "hello"
`
	_, err := ParseFlow([]byte(yaml))
	if err == nil {
		t.Fatal("expected error for duplicate tool name")
	}
}

func TestParseFlow_Tools_InvalidRetries(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: mytool
    url: https://example.com/tool
    retries: 0
steps:
  - kind: shell
    cmd: echo "hello"
`
	_, err := ParseFlow([]byte(yaml))
	if err == nil {
		t.Fatal("expected error for invalid retries")
	}
}

func TestParseFlow_Tools_InvalidSHA256(t *testing.T) {
	for _, sum := range []string{"../../etc/passwd", strings.Repeat("A", 64), "abc"} {
		yaml := `
runs-on: host
tools:
  - name: mytool
    url: https://example.com/tool
    sha256: "` + sum + `"
steps:
  - kind: shell
    cmd: echo "hello"
`
		if _, err := ParseFlow([]byte(yaml)); !errors.Is(err, ErrToolInvalidSHA256) {
			t.Errorf("sha256 %q: expected ErrToolInvalidSHA256, got %v", sum, err)
		}
	}
}

func TestParseFlow_Tools_ArchiveWithoutPath(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: mytool
    url: https://example.com/tool.tar.gz
steps:
  - kind: shell
    cmd: echo "hello"
`
	_, err := ParseFlow([]byte(yaml))
	if err == nil {
		t.Fatal("expected error for archive without path")
	}
}

func TestParseFlow_Tools_NonArchiveWithPath(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: mytool
    url: https://example.com/tool
    path: bin/tool
steps:
  - kind: shell
    cmd: echo "hello"
`
	_, err := ParseFlow([]byte(yaml))
	if err == nil {
		t.Fatal("expected error for non-archive with path")
	}
}

func TestToolManager_Initialize(t *testing.T) {
	tmpDir := t.TempDir()
	toolsDir := filepath.Join(tmpDir, "_tools")

	tm := NewToolManager(toolsDir)
	if err := tm.Initialize(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(toolsDir); os.IsNotExist(err) {
		t.Fatal("tools directory was not created")
	}

	if tm.ToolsDir() != toolsDir {
		t.Errorf("expected toolsDir %q, got %q", toolsDir, tm.ToolsDir())
	}
}

func TestToolManager_ResolvePathTool(t *testing.T) {
	tmpDir := t.TempDir()
	tm := NewToolManager(filepath.Join(tmpDir, "_tools"))
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	// bash should exist on most systems
	err := tm.Resolve(t.Context(), []ToolDeclaration{{Name: "bash"}})
	if err != nil {
		t.Fatalf("unexpected error resolving bash: %v", err)
	}
}

func TestToolManager_ResolvePathTool_NotFound(t *testing.T) {
	tmpDir := t.TempDir()
	tm := NewToolManager(filepath.Join(tmpDir, "_tools"))
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	err := tm.Resolve(t.Context(), []ToolDeclaration{{Name: "nonexistent-tool-xyz-123"}})
	if err == nil {
		t.Fatal("expected error for nonexistent tool")
	}
}

func TestToolManager_DownloadBinary(t *testing.T) {
	// Create test server
	binaryContent := "#!/bin/bash\necho 'hello'"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(binaryContent))
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	tm := NewToolManager(filepath.Join(tmpDir, "_tools"))
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	err := tm.Resolve(t.Context(), []ToolDeclaration{
		{Name: "mytool", URL: server.URL + "/mytool", Retries: 1},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify binary exists and is executable
	toolPath := filepath.Join(tm.ToolsDir(), "mytool")
	info, err := os.Stat(toolPath)
	if err != nil {
		t.Fatalf("tool not found: %v", err)
	}

	if info.Mode()&0111 == 0 {
		t.Error("tool is not executable")
	}

	// Verify meta file exists
	metaPath := filepath.Join(tm.ToolsDir(), "mytool.meta.json")
	if _, err := os.Stat(metaPath); os.IsNotExist(err) {
		t.Error("meta file not created")
	}
}

func TestToolManager_DownloadBinary_WithChecksum(t *testing.T) {
	binaryContent := "#!/bin/bash\necho 'hello'"
	h := sha256.Sum256([]byte(binaryContent))
	checksum := hex.EncodeToString(h[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(binaryContent))
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	tm := NewToolManager(filepath.Join(tmpDir, "_tools"))
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	err := tm.Resolve(t.Context(), []ToolDeclaration{
		{Name: "mytool", URL: server.URL + "/mytool", SHA256: checksum, Retries: 1},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestToolManager_DownloadBinary_ChecksumMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("binary content"))
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	tm := NewToolManager(filepath.Join(tmpDir, "_tools"))
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	err := tm.Resolve(t.Context(), []ToolDeclaration{
		{Name: "mytool", URL: server.URL + "/mytool", SHA256: "wrong-checksum", Retries: 1},
	})
	if err == nil {
		t.Fatal("expected error for checksum mismatch")
	}
}

func TestToolManager_DownloadBinary_Cached(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.Write([]byte("binary content"))
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	tm := NewToolManager(filepath.Join(tmpDir, "_tools"))
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	decl := ToolDeclaration{Name: "mytool", URL: server.URL + "/mytool", Retries: 1}

	// First resolve
	if err := tm.Resolve(t.Context(), []ToolDeclaration{decl}); err != nil {
		t.Fatalf("first resolve failed: %v", err)
	}

	// Second resolve should use cache
	if err := tm.Resolve(t.Context(), []ToolDeclaration{decl}); err != nil {
		t.Fatalf("second resolve failed: %v", err)
	}

	if callCount != 1 {
		t.Errorf("expected 1 download, got %d", callCount)
	}
}

func TestToolManager_SharedCache(t *testing.T) {
	content := "binary content"
	h := sha256.Sum256([]byte(content))
	checksum := hex.EncodeToString(h[:])
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.Write([]byte(content))
	}))
	defer server.Close()

	cacheDir := filepath.Join(t.TempDir(), "cache")
	resolve := func(decl ToolDeclaration) string {
		t.Helper()
		tm := NewToolManager(filepath.Join(t.TempDir(), "_tools"))
		tm.cacheDir = cacheDir
		if err := tm.Initialize(); err != nil {
			t.Fatalf("failed to initialize: %v", err)
		}
		if err := tm.Resolve(t.Context(), []ToolDeclaration{decl}); err != nil {
			t.Fatalf("resolve failed: %v", err)
		}
		return filepath.Join(tm.ToolsDir(), decl.Name)
	}
	decl := ToolDeclaration{Name: "mytool", URL: server.URL + "/mytool", SHA256: checksum, Retries: 1}

	// A step changing its copy must not change the cache
	toolPath := resolve(decl)
	if err := os.WriteFile(toolPath, []byte("changed"), 0o700); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(resolve(decl)); string(data) != content {
		t.Errorf("expected %q from cache, got %q", content, data)
	}
	if callCount != 1 {
		t.Errorf("expected 1 download for two runs, got %d", callCount)
	}

	// A broken cache entry is downloaded again
	if err := os.WriteFile(filepath.Join(cacheDir, checksum), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolve(decl)
	if callCount != 2 {
		t.Errorf("expected a download for the broken entry, got %d downloads", callCount)
	}

	// Without checksum, nothing is cached
	resolve(ToolDeclaration{Name: "other", URL: server.URL + "/other", Retries: 1})
	resolve(ToolDeclaration{Name: "other", URL: server.URL + "/other", Retries: 1})
	if callCount != 4 {
		t.Errorf("expected a download per run without checksum, got %d downloads", callCount)
	}
	if entries, _ := os.ReadDir(cacheDir); len(entries) != 1 {
		t.Errorf("expected only the checksum entry in the cache, got %d entries", len(entries))
	}
}

func TestEngine_PruneToolCache(t *testing.T) {
	content := "binary content"
	h := sha256.Sum256([]byte(content))
	checksum := hex.EncodeToString(h[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(content))
	}))
	defer server.Close()

	e := NewEngine()
	e.ToolCacheDir = t.TempDir()
	unused, fresh := strings.Repeat("b", 64), strings.Repeat("c", 64)
	old := time.Now().Add(-48 * time.Hour)
	// "keys.json" stands for other files in a misconfigured directory
	for _, name := range []string{checksum, unused, ".yafe-tool-leftover", "keys.json"} {
		path := filepath.Join(e.ToolCacheDir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(e.ToolCacheDir, fresh), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Using the old entry marks it as used
	flow, err := e.LoadBytes(fmt.Appendf(nil, `
runs-on: host
tools:
  - name: mytool
    url: %s/mytool
    sha256: %s
steps:
  - kind: shell
    cmd: "true"
`, server.URL, checksum))
	if err != nil {
		t.Fatalf("failed to load flow: %v", err)
	}
	if err := e.Run(t.Context(), flow); err != nil {
		t.Fatalf("run failed: %v", err)
	}

	// A run resolving tools makes pruning skip the round instead of waiting
	e.toolCache.RLock()
	removed, _, err := e.PruneToolCache(24 * time.Hour)
	e.toolCache.RUnlock()
	if err != nil || removed != 0 {
		t.Fatalf("expected the round to be skipped, got %d removed, error %v", removed, err)
	}

	removed, freed, err := e.PruneToolCache(24 * time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 || freed != int64(2*len(content)) {
		t.Errorf("expected 2 files with %d bytes removed, got %d with %d bytes", 2*len(content), removed, freed)
	}
	entries, _ := os.ReadDir(e.ToolCacheDir)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	want := []string{checksum, fresh, "keys.json"}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("expected %v to stay, got %v", want, names)
	}
}

func TestToolManager_DownloadBinary_CacheInvalidation(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.Write([]byte("binary content"))
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	tm := NewToolManager(filepath.Join(tmpDir, "_tools"))
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	// First resolve
	decl1 := ToolDeclaration{Name: "mytool", URL: server.URL + "/v1/mytool", Retries: 1}
	if err := tm.Resolve(t.Context(), []ToolDeclaration{decl1}); err != nil {
		t.Fatalf("first resolve failed: %v", err)
	}

	// Second resolve with different URL should redownload
	decl2 := ToolDeclaration{Name: "mytool", URL: server.URL + "/v2/mytool", Retries: 1}
	if err := tm.Resolve(t.Context(), []ToolDeclaration{decl2}); err != nil {
		t.Fatalf("second resolve failed: %v", err)
	}

	if callCount != 2 {
		t.Errorf("expected 2 downloads due to cache invalidation, got %d", callCount)
	}
}

func TestToolManager_DownloadTimeout(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		<-r.Context().Done()
	}))
	defer server.Close()

	tm := NewToolManager(filepath.Join(t.TempDir(), "_tools"))
	tm.timeout = 50 * time.Millisecond
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	// Every attempt gets its own timeout, so retries still help
	err := tm.Resolve(t.Context(), []ToolDeclaration{{Name: "mytool", URL: server.URL + "/mytool", Retries: 2}})
	if !errors.Is(err, errToolTimeout) {
		t.Fatalf("expected errToolTimeout, got %v", err)
	}
	if n := requests.Load(); n != 2 {
		t.Errorf("expected 2 attempts, got %d", n)
	}
}

func TestToolManager_DownloadCanceled(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		<-r.Context().Done()
	}))
	defer server.Close()

	tm := NewToolManager(filepath.Join(t.TempDir(), "_tools"))
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	// A canceled job stops the download and does not retry it
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := tm.Resolve(ctx, []ToolDeclaration{{Name: "mytool", URL: server.URL + "/mytool", Retries: 5}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected the download to stop with the context, got %v", err)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("expected 1 attempt, got %d", n)
	}
}

func TestToolManager_DownloadWithRetries(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Write([]byte("binary content"))
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	tm := NewToolManager(filepath.Join(tmpDir, "_tools"))
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	err := tm.Resolve(t.Context(), []ToolDeclaration{
		{Name: "mytool", URL: server.URL + "/mytool", Retries: 3},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if callCount != 3 {
		t.Errorf("expected 3 attempts, got %d", callCount)
	}
}

func TestToolManager_ExtractTarGz(t *testing.T) {
	// Create a tar.gz archive in memory
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "test.tar.gz")

	// Create archive
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("failed to create archive file: %v", err)
	}

	gzw := gzip.NewWriter(f)
	tw := tar.NewWriter(gzw)

	binaryContent := "#!/bin/bash\necho 'extracted'"
	hdr := &tar.Header{
		Name: "bin/mytool",
		Mode: 0755,
		Size: int64(len(binaryContent)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("failed to write tar header: %v", err)
	}
	if _, err := tw.Write([]byte(binaryContent)); err != nil {
		t.Fatalf("failed to write tar content: %v", err)
	}
	tw.Close()
	gzw.Close()
	f.Close()

	// Create checksum
	archiveData, _ := os.ReadFile(archivePath)
	h := sha256.Sum256(archiveData)
	checksum := hex.EncodeToString(h[:])

	// Serve the archive
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, archivePath)
	}))
	defer server.Close()

	toolsDir := filepath.Join(tmpDir, "_tools")
	tm := NewToolManager(toolsDir)
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	err = tm.Resolve(t.Context(), []ToolDeclaration{
		{
			Name:    "mytool",
			URL:     server.URL + "/test.tar.gz",
			Path:    "bin/mytool",
			SHA256:  checksum,
			Retries: 1,
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify extracted binary
	toolPath := filepath.Join(toolsDir, "mytool")
	content, err := os.ReadFile(toolPath)
	if err != nil {
		t.Fatalf("failed to read extracted tool: %v", err)
	}
	if string(content) != binaryContent {
		t.Errorf("expected content %q, got %q", binaryContent, string(content))
	}

	// Verify executable
	info, err := os.Stat(toolPath)
	if err != nil {
		t.Fatalf("failed to stat tool: %v", err)
	}
	if info.Mode()&0111 == 0 {
		t.Error("extracted tool is not executable")
	}
}

func TestToolManager_ExtractZip(t *testing.T) {
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "test.zip")

	// Create zip archive
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("failed to create archive file: %v", err)
	}

	zw := zip.NewWriter(f)
	binaryContent := "#!/bin/bash\necho 'from zip'"

	w, err := zw.Create("bin/mytool")
	if err != nil {
		t.Fatalf("failed to create zip entry: %v", err)
	}
	if _, err := w.Write([]byte(binaryContent)); err != nil {
		t.Fatalf("failed to write zip content: %v", err)
	}
	zw.Close()
	f.Close()

	// Create checksum
	archiveData, _ := os.ReadFile(archivePath)
	h := sha256.Sum256(archiveData)
	checksum := hex.EncodeToString(h[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, archivePath)
	}))
	defer server.Close()

	toolsDir := filepath.Join(tmpDir, "_tools")
	tm := NewToolManager(toolsDir)
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	err = tm.Resolve(t.Context(), []ToolDeclaration{
		{
			Name:    "mytool",
			URL:     server.URL + "/test.zip",
			Path:    "bin/mytool",
			SHA256:  checksum,
			Retries: 1,
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify extracted binary
	toolPath := filepath.Join(toolsDir, "mytool")
	content, err := os.ReadFile(toolPath)
	if err != nil {
		t.Fatalf("failed to read extracted tool: %v", err)
	}
	if string(content) != binaryContent {
		t.Errorf("expected content %q, got %q", binaryContent, string(content))
	}
}

func TestToolManager_ExtractArchive_BinaryNotFound(t *testing.T) {
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "test.tar.gz")

	// Create empty archive
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("failed to create archive file: %v", err)
	}

	gzw := gzip.NewWriter(f)
	tw := tar.NewWriter(gzw)

	// Add a different file
	hdr := &tar.Header{
		Name: "other/file",
		Mode: 0644,
		Size: 5,
	}
	tw.WriteHeader(hdr)
	tw.Write([]byte("hello"))
	tw.Close()
	gzw.Close()
	f.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, archivePath)
	}))
	defer server.Close()

	toolsDir := filepath.Join(tmpDir, "_tools")
	tm := NewToolManager(toolsDir)
	if err := tm.Initialize(); err != nil {
		t.Fatalf("failed to initialize: %v", err)
	}

	err = tm.Resolve(t.Context(), []ToolDeclaration{
		{
			Name:    "mytool",
			URL:     server.URL + "/test.tar.gz",
			Path:    "bin/mytool",
			Retries: 1,
		},
	})
	if err == nil {
		t.Fatal("expected error for missing binary in archive")
	}
}

func TestIsArchiveURL(t *testing.T) {
	tests := []struct {
		url      string
		expected bool
	}{
		{"https://example.com/tool.tar.gz", true},
		{"https://example.com/tool.tgz", true},
		{"https://example.com/tool.tar.bz2", true},
		{"https://example.com/tool.tar", true},
		{"https://example.com/tool.zip", true},
		{"https://example.com/tool.TAR.GZ", true},
		{"https://example.com/tool", false},
		{"https://example.com/tool.exe", false},
		{"https://example.com/tool.bin", false},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			result := isArchiveURL(tt.url)
			if result != tt.expected {
				t.Errorf("isArchiveURL(%q) = %v, want %v", tt.url, result, tt.expected)
			}
		})
	}
}

func TestEngine_Run_WithTools_PATH(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: bash
steps:
  - kind: shell
    cmd: echo "tool resolved"
`
	engine := NewEngine()
	flow, err := engine.LoadBytes([]byte(yaml))
	if err != nil {
		t.Fatalf("failed to load flow: %v", err)
	}

	var output []byte
	err = engine.Run(context.Background(), flow, WithLogWriter(&testWriter{data: &output}))
	if err != nil {
		t.Fatalf("failed to run flow: %v", err)
	}
}

func TestEngine_Run_WithTools_Download(t *testing.T) {
	binaryContent := "#!/usr/bin/env bash\necho 'downloaded tool'"
	h := sha256.Sum256([]byte(binaryContent))
	checksum := hex.EncodeToString(h[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(binaryContent))
	}))
	defer server.Close()

	yaml := fmt.Sprintf(`
runs-on: host
tools:
  - name: mytool
    url: %s/mytool
    sha256: %s
steps:
  - kind: shell
    cmd: mytool
`, server.URL, checksum)

	engine := NewEngine()
	flow, err := engine.LoadBytes([]byte(yaml))
	if err != nil {
		t.Fatalf("failed to load flow: %v", err)
	}

	var output []byte
	err = engine.Run(context.Background(), flow, WithLogWriter(&testWriter{data: &output}))
	if err != nil {
		t.Fatalf("failed to run flow: %v", err)
	}

	if !strings.Contains(string(output), "downloaded tool") {
		t.Errorf("expected output to contain 'downloaded tool', got %q", string(output))
	}
}

func TestEngine_Run_WithTools_StepPath(t *testing.T) {
	binaryContent := "#!/usr/bin/env bash\necho 'downloaded tool'"
	h := sha256.Sum256([]byte(binaryContent))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(binaryContent))
	}))
	defer server.Close()

	for name, tt := range map[string]struct {
		stepEnv []string
		env     string
	}{
		"own PATH of the step": {stepEnv: DefaultStepEnv, env: "\n    env:\n      - PATH=" + os.Getenv("PATH")},
		"no PATH":              {stepEnv: []string{"HOME"}},
	} {
		t.Run(name, func(t *testing.T) {
			if tt.env == "" && !slices.ContainsFunc([]string{"/usr/bin/bash", "/bin/bash"}, func(p string) bool { return !isMissing(p) }) {
				t.Skip("bash is not in the default PATH")
			}
			e := NewEngine()
			e.StepEnv = tt.stepEnv
			flow, err := e.LoadBytes(fmt.Appendf(nil, `
runs-on: host
tools:
  - name: mytool
    url: %s/mytool
    sha256: %s
steps:
  - kind: shell
    cmd: mytool%s
`, server.URL, hex.EncodeToString(h[:]), tt.env))
			require.NoError(t, err)

			var out bytes.Buffer
			require.NoError(t, e.Run(t.Context(), flow, WithLogWriter(&out)), out.String())
			assert.Contains(t, out.String(), "downloaded tool")
		})
	}
}

func TestEngine_Run_WithTools_NotFound(t *testing.T) {
	yaml := `
runs-on: host
tools:
  - name: nonexistent-tool-xyz-123
steps:
  - kind: shell
    cmd: echo "hello"
`
	engine := NewEngine()
	flow, err := engine.LoadBytes([]byte(yaml))
	if err != nil {
		t.Fatalf("failed to load flow: %v", err)
	}

	err = engine.Run(context.Background(), flow)
	if err == nil {
		t.Fatal("expected error for missing tool")
	}
}

// testWriter is a simple io.Writer for capturing output
type testWriter struct {
	data *[]byte
}

func (w *testWriter) Write(p []byte) (n int, err error) {
	*w.data = append(*w.data, p...)
	return len(p), nil
}
