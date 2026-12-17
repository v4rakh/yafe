package engine

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

// ToolDeclaration defines a tool requirement in the flow.
type ToolDeclaration struct {
	Name    string `yaml:"name"`
	URL     string `yaml:"url"`
	Path    string `yaml:"path"`
	SHA256  string `yaml:"sha256"`
	Retries int    `yaml:"retries"`
}

// ToolManager handles tool resolution and caching.
type ToolManager struct {
	toolsDir string        // where yafe writes the tools
	pathDir  string        // toolsDir as steps see it
	cacheDir string        // downloads shared between runs, "" = none
	timeout  time.Duration // limits each download attempt, 0 = none
}

var errToolTimeout = errors.New("download timed out")

// toolClient gives up on servers which take a download but never answer, also without a tool timeout.
var toolClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert
	transport.ResponseHeaderTimeout = time.Minute
	return &http.Client{Transport: transport}
}()

// NewToolManager creates a new tool manager.
func NewToolManager(toolsDir string) *ToolManager {
	return &ToolManager{toolsDir: toolsDir, pathDir: toolsDir}
}

// Initialize creates the tools' directory.
func (m *ToolManager) Initialize(ctx context.Context) error {
	if err := os.MkdirAll(m.toolsDir, dirMode); err != nil {
		return fmt.Errorf("creating tools directory %s: %w", m.pathDir, err)
	}
	if m.cacheDir != "" {
		if err := os.MkdirAll(m.cacheDir, dirMode); err != nil {
			return fmt.Errorf("creating tool cache directory %s: %w", m.cacheDir, err)
		}
	}
	log.Debug().Ctx(ctx).Msgf("Initialized tools directory at %s", m.pathDir)
	return nil
}

// ToolsDir returns the path to the tools' directory.
func (m *ToolManager) ToolsDir() string {
	return m.pathDir
}

// Resolve resolves all tool declarations.
func (m *ToolManager) Resolve(ctx context.Context, declarations []ToolDeclaration) error {
	for _, decl := range declarations {
		if decl.URL == "" {
			if err := m.resolvePathTool(ctx, decl); err != nil {
				return err
			}
		} else {
			if err := m.resolveDownloadedTool(ctx, decl); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolvePathTool verifies a tool exists in PATH.
func (m *ToolManager) resolvePathTool(ctx context.Context, decl ToolDeclaration) error {
	path, err := exec.LookPath(decl.Name)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrToolNotFound, decl.Name)
	}
	log.Debug().Ctx(ctx).Msgf("Tool %s found in PATH at %s", decl.Name, path)
	return nil
}

// resolveDownloadedTool downloads or uses cached tool.
func (m *ToolManager) resolveDownloadedTool(ctx context.Context, decl ToolDeclaration) error {
	toolPath := filepath.Join(m.toolsDir, decl.Name)

	retries := decl.Retries
	if retries < 1 {
		retries = defaultRetries
	}

	src, cleanup, err := m.fetch(ctx, decl, retries)
	if err != nil {
		return err
	}
	defer cleanup()

	if isArchiveURL(decl.URL) {
		if err := extractArchive(ctx, src, decl.URL, m.toolsDir, decl.Name, decl.Path); err != nil {
			return err
		}
	} else {
		// A copy, as steps can write to their state directory and must not change the cache
		if err := copyFile(src, toolPath); err != nil {
			return fmt.Errorf("copying tool %s: %w", decl.Name, err)
		}

		//gosec:disable G302 -- tools must be executable
		if err := os.Chmod(toolPath, toolFileMode); err != nil {
			return fmt.Errorf("making tool %s executable: %w", decl.Name, err)
		}
	}

	log.Debug().Ctx(ctx).Msgf("Tool %s installed at %s", decl.Name, toolPath)
	return nil
}

// fetch returns a file with the verified download of decl, and a function which removes it if it is temporary.
// With a cache directory, downloads with a checksum are kept there under their checksum, so other runs reuse them.
func (m *ToolManager) fetch(ctx context.Context, decl ToolDeclaration, retries int) (string, func(), error) {
	cached := m.cacheDir != "" && decl.SHA256 != ""
	if cached {
		path := filepath.Join(m.cacheDir, decl.SHA256)
		if m.verifyChecksum(ctx, path, decl.SHA256) == nil {
			log.Debug().Ctx(ctx).Msgf("Tool %s found in cache at %s", decl.Name, path)
			// The modification time tells PruneToolCache when the entry was last used
			now := time.Now()
			if err := os.Chtimes(path, now, now); err != nil {
				log.Warn().Ctx(ctx).Err(err).Msgf("Failed to mark tool %s as used in the cache", decl.Name)
			}
			return path, func() {}, nil
		}
	}

	dir := ""
	if cached {
		// Same directory as the cache entry, so the rename below is atomic
		dir = m.cacheDir
	}
	tmpFile, err := os.CreateTemp(dir, ".yafe-tool-*")
	if err != nil {
		return "", nil, fmt.Errorf("creating temp file for tool %s: %w", decl.Name, err)
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()                         //nolint:errcheck,gosec
	remove := func() { os.Remove(tmpPath) } //nolint:errcheck,gosec

	log.Debug().Ctx(ctx).Msgf("Downloading tool %s from %s", decl.Name, decl.URL)
	if err := m.download(ctx, decl.URL, tmpPath, retries); err != nil {
		remove()
		return "", nil, err
	}
	if decl.SHA256 != "" {
		if err := m.verifyChecksum(ctx, tmpPath, decl.SHA256); err != nil {
			remove()
			return "", nil, err
		}
	}
	if !cached {
		return tmpPath, remove, nil
	}

	// Parallel jobs may download the same tool, the last rename wins with the same content
	path := filepath.Join(m.cacheDir, decl.SHA256)
	if err := os.Rename(tmpPath, path); err != nil {
		remove()
		return "", nil, fmt.Errorf("caching tool %s: %w", decl.Name, err)
	}
	return path, func() {}, nil
}

// PruneToolCache removes the files in ToolCacheDir which no run used for maxAge, and returns how many and their size
// in bytes. It skips the round while a run of this engine resolves tools, and runs wait while it prunes.
func (e *Engine) PruneToolCache(maxAge time.Duration) (int, int64, error) {
	// Waiting would block all runs behind one stuck download
	if !e.toolCache.TryLock() {
		return 0, 0, nil
	}
	defer e.toolCache.Unlock()

	entries, err := os.ReadDir(e.ToolCacheDir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("reading tool cache: %w", err)
	}

	var removed int
	var freed int64
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		info, err := entry.Info()
		// Leftovers of interrupted downloads are removed alike, other files are not the cache's
		name := entry.Name()
		if !sha256Pattern.MatchString(name) && !strings.HasPrefix(name, ".yafe-tool-") {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(e.ToolCacheDir, entry.Name())); err != nil {
			return removed, freed, fmt.Errorf("pruning tool cache: %w", err)
		}
		removed++
		freed += info.Size()
	}
	return removed, freed, nil
}

// copyFile copies the file src to dst.
func copyFile(src, dst string) error {
	//gosec:disable G304 -- src is a tool download
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close() //nolint:errcheck

	//gosec:disable G304 -- Path is constructed from state dir + tool name
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close() //nolint:errcheck,gosec
		return err
	}
	return out.Close()
}

// download fetches URL to destination with retry support. It waits longer before each retry, so a server which fails
// briefly doesn't use up all attempts.
func (m *ToolManager) download(ctx context.Context, url, dest string, retries int) error {
	var lastErr error

	for attempt := 1; attempt <= retries; attempt++ {
		if attempt > 1 {
			log.Debug().Ctx(ctx).Msgf("Download retry %d/%d for %s", attempt, retries, url)
			select {
			case <-ctx.Done():
				return fmt.Errorf("%w: %s: %w", ErrToolDownload, url, lastErr)
			case <-time.After(time.Duration(attempt-1) * time.Second):
			}
		}

		attemptCtx, cancel := ctx, context.CancelFunc(func() {})
		if m.timeout > 0 {
			attemptCtx, cancel = context.WithTimeoutCause(ctx, m.timeout, errToolTimeout)
		}
		err := m.doDownload(attemptCtx, url, dest)
		if err != nil && errors.Is(context.Cause(attemptCtx), errToolTimeout) {
			err = fmt.Errorf("%w after %s", errToolTimeout, m.timeout)
		}
		cancel()
		if err == nil {
			return nil
		}

		lastErr = err
		log.Debug().Ctx(ctx).Msgf("Download attempt %d failed: %v", attempt, err)
		if ctx.Err() != nil {
			break
		}
	}

	return fmt.Errorf("%w: %s: %w", ErrToolDownload, url, lastErr)
}

// doDownload performs a single download attempt.
func (m *ToolManager) doDownload(ctx context.Context, url, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil) //nolint:gosec
	if err != nil {
		return err
	}
	resp, err := toolClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	//gosec:disable G304 -- Path is constructed from state dir + tool name
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close() //nolint:errcheck

	_, err = io.Copy(out, resp.Body)
	return err
}

// verifyChecksum validates file against expected SHA256.
func (m *ToolManager) verifyChecksum(ctx context.Context, path, expected string) error {
	//gosec:disable G304 -- Path is constructed from state dir + tool name
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening file for checksum: %w", err)
	}
	defer file.Close() //nolint:errcheck

	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return fmt.Errorf("computing checksum: %w", err)
	}

	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expected {
		return fmt.Errorf("%w: expected %s, got %s", ErrToolChecksum, expected, actual)
	}

	log.Debug().Ctx(ctx).Msgf("Checksum verified for %s", path)
	return nil
}

// extractArchive writes the file binaryPath of the archive, downloaded from url, to destDir/toolName.
func extractArchive(ctx context.Context, archive, url, destDir, toolName, binaryPath string) error {
	destPath := filepath.Join(destDir, toolName)
	var err error
	if format := archiveFormat(url); format == ".zip" {
		err = extractZip(archive, binaryPath, destPath)
	} else {
		err = extractTar(archive, format, binaryPath, destPath)
	}
	if err != nil {
		return err
	}

	//gosec:disable G302 -- tools must be executable
	if err := os.Chmod(destPath, toolFileMode); err != nil {
		return fmt.Errorf("making extracted tool %s executable: %w", toolName, err)
	}
	log.Debug().Ctx(ctx).Msgf("Extracted %s from archive to %s", binaryPath, destPath)
	return nil
}

// extractTar extracts the regular file binaryPath from a tar archive, compressed according to format. Links and
// directories would give an empty tool.
func extractTar(archive, format, binaryPath, destPath string) error {
	//gosec:disable G304 -- archive is temp file path
	file, err := os.Open(archive)
	if err != nil {
		return fmt.Errorf("%w: opening archive: %w", ErrToolExtract, err)
	}
	defer file.Close() //nolint:errcheck

	var r io.Reader = file
	switch format {
	case ".tar.gz", ".tgz":
		gzr, err := gzip.NewReader(file)
		if err != nil {
			return fmt.Errorf("%w: creating gzip reader: %w", ErrToolExtract, err)
		}
		defer gzr.Close() //nolint:errcheck
		r = gzr
	case ".tar.bz2":
		r = bzip2.NewReader(file)
	}

	tr := tar.NewReader(r)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("%w: %s", ErrToolBinaryNotFound, binaryPath)
		}
		if err != nil {
			return fmt.Errorf("%w: reading tar: %w", ErrToolExtract, err)
		}
		if header.Typeflag == tar.TypeReg && matchesBinaryPath(header.Name, binaryPath) {
			return writeTool(destPath, tr)
		}
	}
}

// extractZip extracts the regular file binaryPath from a zip archive, see extractTar.
func extractZip(archive, binaryPath, destPath string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("%w: opening zip: %w", ErrToolExtract, err)
	}
	defer r.Close() //nolint:errcheck

	for _, f := range r.File {
		if !f.Mode().IsRegular() || !matchesBinaryPath(f.Name, binaryPath) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("%w: opening file in zip: %w", ErrToolExtract, err)
		}
		defer rc.Close() //nolint:errcheck
		return writeTool(destPath, rc)
	}
	return fmt.Errorf("%w: %s", ErrToolBinaryNotFound, binaryPath)
}

// matchesBinaryPath reports whether the archive entry name is binaryPath, or ends with it.
func matchesBinaryPath(name, binaryPath string) bool {
	name = filepath.Clean(name)
	return name == binaryPath || strings.HasSuffix(name, "/"+binaryPath)
}

// writeTool writes the extracted tool r to path. It fails for tools larger than maxToolSize, against zip bombs.
func writeTool(path string, r io.Reader) error {
	//gosec:disable G304 -- path is the tools directory and the checked tool name
	out, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("%w: creating output file: %w", ErrToolExtract, err)
	}
	n, err := io.Copy(out, io.LimitReader(r, maxToolSize+1))
	if err == nil && n > maxToolSize {
		err = fmt.Errorf("larger than %d bytes", int64(maxToolSize))
	}
	if closeErr := out.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("%w: extracting file: %w", ErrToolExtract, err)
	}
	return nil
}

// archiveFormat returns the file extension of the archive at rawURL, or "" if it is none. It ignores query strings,
// such as tokens, which come after the file name.
func archiveFormat(rawURL string) string {
	if parsed, err := url.Parse(rawURL); err == nil {
		rawURL = parsed.Path
	}
	lower := strings.ToLower(rawURL)
	for _, format := range []string{".tar.gz", ".tgz", ".tar.bz2", ".tar", ".zip"} {
		if strings.HasSuffix(lower, format) {
			return format
		}
	}
	return ""
}

// isArchiveURL checks if URL points to an archive file.
func isArchiveURL(url string) bool {
	return archiveFormat(url) != ""
}
