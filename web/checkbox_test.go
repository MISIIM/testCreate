package web

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"
)

func TestSharedCheckboxStyleIsLastInEveryBundle(t *testing.T) {
	css, err := fs.ReadFile(assets, "static/css/checkbox.css")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(CSSBundle(), css) {
		t.Fatal("shared checkbox stylesheet must be last in the shared CSS bundle")
	}
	for _, s := range []string{`input[type="checkbox"]:checked`, `input[type="checkbox"]:indeterminate`, `input[type="checkbox"]:focus-visible`, `input[type="checkbox"]:disabled`, `forced-colors: active`, `appearance: auto`} {
		if !strings.Contains(string(css), s) {
			t.Errorf("missing checkbox state %q", s)
		}
	}
	exam, err := fs.ReadFile(assets, "static/css/exam.css")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(exam), `.tk-opt input {`) || !strings.Contains(string(exam), `.tk-opt input[type="radio"]`) || !strings.Contains(string(exam), `.tk-opt input[type="checkbox"]`) {
		t.Fatal("exam choices must preserve native radio styling without overriding checkbox appearance")
	}
}
