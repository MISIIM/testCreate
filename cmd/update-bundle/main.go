// update-bundle creates signing keys and signed update packages offline.
// The private key is for the release operator only; never install it on a server.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/misiim/omegaform/internal/updatezip"
)

func create(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(path)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}
func readLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() < 1 || stat.Size() > max {
		return nil, errors.New("invalid input file size or type")
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("input file too large")
	}
	return b, nil
}
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("expected keygen or sign")
	}
	switch args[0] {
	case "keygen":
		f := flag.NewFlagSet("keygen", flag.ContinueOnError)
		private := f.String("private", "", "new private key file (keep offline)")
		public := f.String("public", "", "new public key file")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *private == "" || *public == "" || f.NArg() != 0 || *private == *public {
			return errors.New("provide distinct --private and --public paths")
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err = create(*private, []byte(hex.EncodeToString(priv)+"\n"), 0600); err != nil {
			return err
		}
		if err = create(*public, []byte(hex.EncodeToString(pub)+"\n"), 0644); err != nil {
			os.Remove(*private)
			return err
		}
		return nil
	case "sign":
		f := flag.NewFlagSet("sign", flag.ContinueOnError)
		private := f.String("private", "", "private key file")
		binary := f.String("binary", "", "prebuilt binary")
		output := f.String("output", "", "new ZIP file")
		version := f.String("version", "", "release version")
		arch := f.String("arch", "", "amd64 or arm64")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *private == "" || *binary == "" || *output == "" || *version == "" || *arch == "" || f.NArg() != 0 {
			return errors.New("provide --private, --binary, --output, --version and --arch")
		}
		keyRaw, err := readLimited(*private, 1024)
		if err != nil {
			return err
		}
		key, err := hex.DecodeString(strings.TrimSpace(string(keyRaw)))
		if err != nil || len(key) != ed25519.PrivateKeySize {
			return errors.New("invalid private key")
		}
		bin, err := readLimited(*binary, updatezip.MaxArchiveSize)
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		if err = updatezip.WriteBundle(&buf, bin, *version, "linux", *arch, ed25519.PrivateKey(key)); err != nil {
			return err
		}
		if buf.Len() > updatezip.MaxArchiveSize {
			return errors.New("resulting ZIP is too large")
		}
		return create(*output, buf.Bytes(), 0644)
	default:
		return errors.New("expected keygen or sign")
	}
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
