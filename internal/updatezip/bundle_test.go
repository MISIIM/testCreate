package updatezip

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"testing"
)

func testBundle(t *testing.T) ([]byte, ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteBundle(&b, []byte("prebuilt binary"), "0.4.53", "linux", "amd64", priv); err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), pub, priv
}
func inspectBundleBytes(b []byte, keys ...ed25519.PublicKey) (Bundle, error) {
	return InspectBundle(bytes.NewReader(b), int64(len(b)), keys, "linux", "amd64")
}
func repack(t *testing.T, b []byte, change func(string, []byte) []byte, addExtra bool) []byte {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		x, err := w.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = x.Write(change(f.Name, data)); err != nil {
			t.Fatal(err)
		}
	}
	if addExtra {
		if _, err := w.Create("extra"); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func TestBundleVerify(t *testing.T) {
	b, pub, _ := testBundle(t)
	got, err := inspectBundleBytes(b, pub)
	if err != nil {
		t.Fatal(err)
	}
	if got.Manifest.Version != "0.4.53" || got.Manifest.BinarySize != 15 || got.SHA256 == "" {
		t.Fatalf("unexpected bundle: %#v", got)
	}
}
func TestBundleRejectsUntrustedOrTampered(t *testing.T) {
	b, pub, _ := testBundle(t)
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	cases := []struct {
		name    string
		archive []byte
		keys    []ed25519.PublicKey
	}{
		{"no key", b, nil}, {"wrong key", b, []ed25519.PublicKey{other}}, {"malformed key", b, []ed25519.PublicKey{{1, 2}}},
		{"modified binary", repack(t, b, func(n string, d []byte) []byte {
			if n == BundleBinaryName {
				d[0] ^= 1
			}
			return d
		}, false), []ed25519.PublicKey{pub}},
		{"modified manifest", repack(t, b, func(n string, d []byte) []byte {
			if n == BundleManifestName {
				d[0] ^= 1
			}
			return d
		}, false), []ed25519.PublicKey{pub}},
		{"modified signature", repack(t, b, func(n string, d []byte) []byte {
			if n == BundleSignatureName {
				d[0] ^= 1
			}
			return d
		}, false), []ed25519.PublicKey{pub}},
		{"extra file", repack(t, b, func(_ string, d []byte) []byte { return d }, true), []ed25519.PublicKey{pub}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := inspectBundleBytes(tc.archive, tc.keys...); err == nil {
				t.Fatal("accepted invalid bundle")
			}
		})
	}
	if _, err := InspectBundle(bytes.NewReader(b), int64(len(b)), []ed25519.PublicKey{pub}, "linux", "arm64"); err == nil {
		t.Fatal("accepted wrong arch")
	}
}
func TestBundleRejectsAuthenticatedBadMetadata(t *testing.T) {
	b, pub, priv := testBundle(t)
	var raw []byte
	r, _ := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	for _, f := range r.File {
		if f.Name == BundleManifestName {
			rc, _ := f.Open()
			raw, _ = io.ReadAll(rc)
			rc.Close()
		}
	}
	var m BundleManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m.BinarySize++
	raw, _ = json.Marshal(m)
	bad := repack(t, b, func(n string, d []byte) []byte {
		if n == BundleManifestName {
			return raw
		}
		if n == BundleSignatureName {
			return ed25519.Sign(priv, raw)
		}
		return d
	}, false)
	if _, err := inspectBundleBytes(bad, pub); err == nil {
		t.Fatal("accepted signed incorrect size")
	}
}
func TestWriteBundleInput(t *testing.T) {
	_, _, priv := testBundle(t)
	var b bytes.Buffer
	if err := WriteBundle(&b, []byte("x"), "1.0.0", "linux", "arm64", priv); err != nil {
		t.Fatal(err)
	}
	if err := WriteBundle(io.Discard, []byte("x"), "bad", "linux", "amd64", priv); err == nil {
		t.Fatal("accepted bad version")
	}
	priv[63] ^= 1
	if err := WriteBundle(io.Discard, []byte("x"), "1.0.0", "linux", "amd64", priv); err == nil {
		t.Fatal("accepted bad key")
	}
}

func TestBundleSupportsKeyRotationAndRejectsIncompleteKey(t *testing.T) {
	b, trusted, _ := testBundle(t)
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inspectBundleBytes(b, other, trusted); err != nil {
		t.Fatalf("trusted rotation key: %v", err)
	}
	if _, err := inspectBundleBytes(b, ed25519.PublicKey{1}, other); err == nil {
		t.Fatal("accepted no matching valid key")
	}
}

func TestBundleRejectsDuplicateOrUnexpectedNames(t *testing.T) {
	b, pub, _ := testBundle(t)
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for i, f := range zr.File {
		name := f.Name
		if i == 2 {
			name = BundleManifestName
		}
		dst, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(dst, rc); err != nil {
			t.Fatal(err)
		}
		rc.Close()
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectBundleBytes(out.Bytes(), pub); err == nil {
		t.Fatal("accepted duplicate file")
	}
}
