// Package updatezip validates update archives without executing or extracting them.
// Inspection establishes archive structure and integrity, NOT publisher authenticity.
package updatezip

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

const (
	MaxArchiveSize  = 42 << 20
	MaxExpandedSize = 256 << 20
	MaxFileSize     = 128 << 20
	MaxEntries      = 8000
	maxVersionSize  = 64
	maxModuleSize   = 64 << 10
)

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.-]+)?$`)

// Source represents a GitHub-style source archive; the digest identifies the
// exact uploaded bytes but does not prove who supplied them.
type Source struct {
	Version       string
	SHA256        string
	Root          string
	Entries       int
	ExpandedBytes uint64
}

// InspectSource reads all members to completion (including CRC checks), checks
// paths and expansion bounds, and recognizes the expected OmegaForm source tree.
// It intentionally does not extract files or run anything from the archive.
func InspectSource(r io.ReaderAt, size int64) (Source, error) {
	var result Source
	if size <= 0 || size > MaxArchiveSize {
		return result, errors.New("archive size is invalid")
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return result, fmt.Errorf("invalid zip: %w", err)
	}
	if len(zr.File) == 0 || len(zr.File) > MaxEntries {
		return result, errors.New("invalid number of entries")
	}
	files := make(map[string]*zip.File, len(zr.File))
	names := map[string]bool{}
	roots := map[string]bool{}
	var expanded uint64
	for _, f := range zr.File {
		name := f.Name
		if len(name) > 1024 || name == "" || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") {
			return result, errors.New("unsafe archive path")
		}
		isDir := strings.HasSuffix(name, "/")
		trimmed := strings.TrimSuffix(name, "/")
		if trimmed == "" || path.Clean(trimmed) != trimmed {
			return result, errors.New("non-canonical archive path")
		}
		for _, part := range strings.Split(trimmed, "/") {
			if part == "" || part == "." || part == ".." || strings.Contains(part, ":") {
				return result, errors.New("unsafe archive path")
			}
		}
		if names[trimmed] {
			return result, errors.New("duplicate archive path")
		}
		names[trimmed] = true
		mode := f.Mode()
		if mode&fs.ModeSymlink != 0 || (mode.Type() != 0 && !mode.IsDir()) || isDir != mode.IsDir() {
			return result, errors.New("unsupported archive file type")
		}
		if f.UncompressedSize64 > MaxFileSize || expanded > MaxExpandedSize-f.UncompressedSize64 {
			return result, errors.New("expanded archive is too large")
		}
		expanded += f.UncompressedSize64
		if !isDir {
			files[trimmed] = f
		}
		roots[strings.Split(trimmed, "/")[0]] = true
	}
	// Reject a file that is also the parent of another member, regardless of order.
	for name := range names {
		for p := path.Dir(name); p != "."; p = path.Dir(p) {
			if _, ok := files[p]; ok {
				return result, errors.New("file conflicts with directory")
			}
		}
	}
	root := ""
	if _, ok := files["go.mod"]; !ok {
		if len(roots) != 1 {
			return result, errors.New("source root not found")
		}
		for p := range roots {
			root = p + "/"
		}
	}
	for _, required := range []string{"go.mod", "VERSION", "cmd/server/main.go", "vendor/modules.txt"} {
		if files[root+required] == nil {
			return result, fmt.Errorf("missing required source file: %s", required)
		}
	}
	var version, module []byte
	for name, f := range files {
		rc, err := f.Open()
		if err != nil {
			return result, fmt.Errorf("open zip member: %w", err)
		}
		var dst io.Writer = io.Discard
		var buf bytes.Buffer
		if name == root+"VERSION" {
			if f.UncompressedSize64 > maxVersionSize {
				rc.Close()
				return result, errors.New("invalid version size")
			}
			dst = &buf
		}
		if name == root+"go.mod" {
			if f.UncompressedSize64 > maxModuleSize {
				rc.Close()
				return result, errors.New("invalid module size")
			}
			dst = &buf
		}
		n, copyErr := io.Copy(dst, io.LimitReader(rc, int64(f.UncompressedSize64)+1))
		closeErr := rc.Close()
		if copyErr != nil || closeErr != nil || n != int64(f.UncompressedSize64) {
			return result, errors.New("corrupt zip member")
		}
		if name == root+"VERSION" {
			version = buf.Bytes()
		}
		if name == root+"go.mod" {
			module = buf.Bytes()
		}
	}
	v := strings.TrimSpace(string(version))
	if !versionPattern.MatchString(v) {
		return result, errors.New("invalid source version")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(module), []byte("module github.com/misiim/omegaform\n")) {
		return result, errors.New("unexpected module")
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(r, 0, size)); err != nil {
		return result, err
	}
	return Source{Version: v, SHA256: hex.EncodeToString(h.Sum(nil)), Root: root, Entries: len(zr.File), ExpandedBytes: expanded}, nil
}
