package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/updatezip"
)

func TestKeygenAndSign(t *testing.T) {
	d := t.TempDir()
	priv := filepath.Join(d, "private")
	pub := filepath.Join(d, "public")
	bin := filepath.Join(d, "binary")
	out := filepath.Join(d, "release.zip")
	if err := run([]string{"keygen", "--private", priv, "--public", pub}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(priv)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0600 {
		t.Fatalf("private key mode: %v", st.Mode())
	}
	if err := run([]string{"keygen", "--private", priv, "--public", pub}); err == nil {
		t.Fatal("keygen overwrote existing key")
	}
	if err := os.WriteFile(bin, []byte("fake binary"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"sign", "--private", priv, "--binary", bin, "--output", out, "--version", "0.4.53", "--arch", "amd64"}
	if err := run(args); err != nil {
		t.Fatal(err)
	}
	if err := run(args); err == nil {
		t.Fatal("sign overwrote existing output")
	}
	encoded, err := os.ReadFile(pub)
	if err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updatezip.InspectBundle(strings.NewReader(string(b)), int64(len(b)), []ed25519.PublicKey{key}, "linux", "amd64"); err != nil {
		t.Fatal(err)
	}
}
func TestKeygenPublicFailureRemovesPrivate(t *testing.T) {
	d := t.TempDir()
	priv := filepath.Join(d, "private")
	pub := filepath.Join(d, "exists")
	if err := os.WriteFile(pub, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"keygen", "--private", priv, "--public", pub}); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(priv); !os.IsNotExist(err) {
		t.Fatalf("private key was left behind: %v", err)
	}
}
