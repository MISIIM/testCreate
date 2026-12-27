package updatezip

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"strings"
	"testing"
)

type member struct {
	name, body string
	mode       fs.FileMode
}

func archive(t *testing.T, entries []member) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func valid(root string) []member {
	return []member{{root + "VERSION", "0.4.52\n", 0}, {root + "go.mod", "module github.com/misiim/omegaform\n\ngo 1.22\n", 0}, {root + "cmd/server/main.go", "package main\n", 0}, {root + "vendor/modules.txt", "# vendor\n", 0}}
}
func inspect(b []byte) (Source, error) { return InspectSource(bytes.NewReader(b), int64(len(b))) }

func TestSourceArchiveRecognitionAndDigest(t *testing.T) {
	for _, root := range []string{"", "testCreate-main/"} {
		b := archive(t, valid(root))
		got, err := inspect(b)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(b)
		if got.Version != "0.4.52" || got.Root != root || got.SHA256 != hex.EncodeToString(digest[:]) || got.Entries != 4 {
			t.Fatalf("unexpected metadata: %#v", got)
		}
	}
}
func TestUnsafeOrInvalidArchives(t *testing.T) {
	cases := []struct {
		name    string
		entries []member
	}{
		{"parent traversal", append(valid("repo/"), member{"repo/../../etc/passwd", "x", 0})},
		{"absolute path", append(valid("repo/"), member{"/tmp/file", "x", 0})},
		{"backslash", append(valid("repo/"), member{"repo/a\\b", "x", 0})},
		{"drive", append(valid("repo/"), member{"repo/C:/file", "x", 0})},
		{"dot component", append(valid("repo/"), member{"repo/a/../b", "x", 0})},
		{"duplicate", append(valid("repo/"), member{"repo/VERSION", "different", 0})},
		{"symlink", append(valid("repo/"), member{"repo/link", "/etc/passwd", fs.ModeSymlink | 0777})},
		{"special file", append(valid("repo/"), member{"repo/device", "", fs.ModeDevice | 0600})},
		{"file directory conflict", append(valid("repo/"), member{"repo/cmd", "file", 0})},
		{"multiple roots", append(valid("repo/"), member{"other/file", "x", 0})},
		{"missing modules", valid("repo/")[:3]},
		{"wrong module", []member{{"VERSION", "0.4.52", 0}, {"go.mod", "module attacker\n", 0}, {"cmd/server/main.go", "x", 0}, {"vendor/modules.txt", "x", 0}}},
		{"bad version", []member{{"VERSION", "0.4.52\ncommand", 0}, {"go.mod", "module github.com/misiim/omegaform\n", 0}, {"cmd/server/main.go", "x", 0}, {"vendor/modules.txt", "x", 0}}},
		{"version too long", []member{{"VERSION", strings.Repeat("1", maxVersionSize+1), 0}, {"go.mod", "module github.com/misiim/omegaform\n", 0}, {"cmd/server/main.go", "x", 0}, {"vendor/modules.txt", "x", 0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := inspect(archive(t, tc.entries)); err == nil {
				t.Fatal("accepted unsafe archive")
			}
		})
	}
}
func TestRejectsMalformedAndOversized(t *testing.T) {
	if _, err := inspect([]byte("not zip")); err == nil {
		t.Fatal("accepted invalid zip")
	}
	if _, err := InspectSource(bytes.NewReader(nil), MaxArchiveSize+1); err == nil {
		t.Fatal("accepted oversized upload")
	}
	b := archive(t, valid(""))
	b[len(b)/3] ^= 0xff
	if _, err := inspect(b); err == nil {
		t.Fatal("accepted corrupt zip")
	}
	entries := valid("")
	for i := 0; i < MaxEntries; i++ {
		entries = append(entries, member{name: "extra/" + strings.Repeat("x", i%40) + string(rune(65+i/40))})
	}
	if _, err := inspect(archive(t, entries)); err == nil {
		t.Fatal("accepted too many entries")
	}
}
