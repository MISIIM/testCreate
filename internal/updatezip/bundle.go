package updatezip

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"runtime"
)

// BundleManifest is signed as exact JSON bytes. The public key must be supplied
// independently by the operator; a key contained in the bundle is never trusted.
type BundleManifest struct {
	Format       int    `json:"format"`
	Product      string `json:"product"`
	Version      string `json:"version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	BinarySize   int64  `json:"binary_size"`
	BinarySHA256 string `json:"binary_sha256"`
}

const (
	BundleManifestName  = "manifest.json"
	BundleSignatureName = "manifest.ed25519"
	BundleBinaryName    = "omegaform"
	maxManifestSize     = 4096
	maxBundleBinarySize = MaxArchiveSize - (64 << 10)
)

var lowerHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Bundle describes a verified bundle. Binary content is not returned or
// installed; the caller must use immutable input when inspecting and consuming.
type Bundle struct {
	Manifest BundleManifest
	SHA256   string
}

// InspectBundle verifies the signature before accepting manifest metadata and
// checks every binary byte against the signed digest. It rejects unexpected ZIP
// members and file types, rather than extracting them.
func InspectBundle(r io.ReaderAt, size int64, trusted []ed25519.PublicKey, osName, arch string) (Bundle, error) {
	var out Bundle
	if size <= 0 || size > MaxArchiveSize {
		return out, errors.New("invalid bundle size")
	}
	if len(trusted) == 0 {
		return out, errors.New("no trusted signing keys configured")
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return out, fmt.Errorf("invalid zip: %w", err)
	}
	if len(zr.File) != 3 {
		return out, errors.New("bundle must contain exactly three files")
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		if f.Name != BundleManifestName && f.Name != BundleSignatureName && f.Name != BundleBinaryName {
			return out, errors.New("unexpected bundle member")
		}
		if files[f.Name] != nil {
			return out, errors.New("duplicate bundle member")
		}
		if f.Mode().Type() != 0 || f.Mode()&fs.ModeSymlink != 0 {
			return out, errors.New("invalid bundle file type")
		}
		files[f.Name] = f
	}
	read := func(name string, max uint64) ([]byte, error) {
		f := files[name]
		if f == nil || f.UncompressedSize64 > max {
			return nil, errors.New("missing or oversized bundle member")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, int64(max)+1))
		if err != nil || uint64(len(data)) != f.UncompressedSize64 {
			return nil, errors.New("corrupt bundle member")
		}
		return data, nil
	}
	manifest, err := read(BundleManifestName, maxManifestSize)
	if err != nil {
		return out, err
	}
	sig, err := read(BundleSignatureName, ed25519.SignatureSize)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return out, errors.New("invalid bundle signature")
	}
	verified := false
	for _, key := range trusted {
		if len(key) == ed25519.PublicKeySize && ed25519.Verify(key, manifest, sig) {
			verified = true
			break
		}
	}
	if !verified {
		return out, errors.New("untrusted bundle signature")
	}
	var m BundleManifest
	dec := json.NewDecoder(bytes.NewReader(manifest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return out, errors.New("invalid bundle manifest")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return out, errors.New("invalid bundle manifest suffix")
	}
	if m.Format != 1 || m.Product != "omegaform" || !versionPattern.MatchString(m.Version) || m.OS != osName || m.Arch != arch || m.BinarySize <= 0 || m.BinarySize > maxBundleBinarySize || !lowerHash.MatchString(m.BinarySHA256) {
		return out, errors.New("incompatible or invalid bundle metadata")
	}
	if files[BundleBinaryName] == nil || files[BundleBinaryName].UncompressedSize64 != uint64(m.BinarySize) {
		return out, errors.New("bundle binary size mismatch")
	}
	f, err := files[BundleBinaryName].Open()
	if err != nil {
		return out, err
	}
	h := sha256.New()
	n, copyErr := io.Copy(h, io.LimitReader(f, m.BinarySize+1))
	closeErr := f.Close()
	expected, err := hex.DecodeString(m.BinarySHA256)
	if copyErr != nil || closeErr != nil || n != m.BinarySize || err != nil || subtle.ConstantTimeCompare(h.Sum(nil), expected) != 1 {
		return out, errors.New("bundle binary digest mismatch")
	}
	all := sha256.New()
	if _, err := io.Copy(all, io.NewSectionReader(r, 0, size)); err != nil {
		return out, err
	}
	return Bundle{Manifest: m, SHA256: hex.EncodeToString(all.Sum(nil))}, nil
}

// InspectLocalBundle checks compatibility with the runtime's OS and architecture.
func InspectLocalBundle(r io.ReaderAt, size int64, trusted []ed25519.PublicKey) (Bundle, error) {
	return InspectBundle(r, size, trusted, runtime.GOOS, runtime.GOARCH)
}

// WriteBundle signs metadata and packages a prebuilt binary. The private key is
// provided by the trusted release process and must never be uploaded to a server.
func WriteBundle(w io.Writer, binary []byte, version, osName, arch string, key ed25519.PrivateKey) error {
	if len(key) != ed25519.PrivateKeySize || len(binary) == 0 || len(binary) > maxBundleBinarySize || !versionPattern.MatchString(version) || (osName != "linux") || (arch != "amd64" && arch != "arm64") {
		return errors.New("invalid bundle input")
	}
	// Private keys have an embedded public half; reject malformed keys to avoid
	// producing packages that cannot be verified by the intended public key.
	if !bytes.Equal(key, ed25519.NewKeyFromSeed(key.Seed())) {
		return errors.New("invalid signing key")
	}
	digest := sha256.Sum256(binary)
	m := BundleManifest{Format: 1, Product: "omegaform", Version: version, OS: osName, Arch: arch, BinarySize: int64(len(binary)), BinarySHA256: hex.EncodeToString(digest[:])}
	manifest, err := json.Marshal(m)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	for _, entry := range []struct {
		name string
		data []byte
	}{{BundleManifestName, manifest}, {BundleSignatureName, ed25519.Sign(key, manifest)}, {BundleBinaryName, binary}} {
		h := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		h.SetMode(0600)
		dst, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if _, err = dst.Write(entry.data); err != nil {
			return err
		}
	}
	return zw.Close()
}
