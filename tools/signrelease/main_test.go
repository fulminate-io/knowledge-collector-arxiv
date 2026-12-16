// SPDX-License-Identifier: Apache-2.0

//go:build go1.27

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// checksums is a document of the shape the release workflow signs.
const checksums = `# release knowledge-collector-arxiv/v0.1.0
00  knowledge-collector-papers-darwin-arm64.tar.gz
`

// runCmd runs one signrelease command and returns its exit status and what it
// wrote to stderr.
func runCmd(args ...string) (int, string) {
	var stderr bytes.Buffer
	code := run(args, &stderr)
	return code, stderr.String()
}

// writeFile writes body to name under dir and returns the file's path.
func writeFile(t *testing.T, dir, name string, body []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// newKeyPair makes a key pair in dir with the keygen command and returns the
// private and public key files.
func newKeyPair(t *testing.T, dir, prefix string) (string, string) {
	t.Helper()
	key, pub := filepath.Join(dir, prefix+".key"), filepath.Join(dir, prefix+".pub.pem")
	if code, stderr := runCmd("keygen", "-key", key, "-pub", pub); code != 0 {
		t.Fatalf("keygen = %d %q, want 0", code, stderr)
	}
	return key, pub
}

// signWith signs doc with the sign command, writing the signature to out.
func signWith(t *testing.T, key, doc, out string) {
	t.Helper()
	if code, stderr := runCmd("sign", "-key", key, "-in", doc, "-out", out); code != 0 {
		t.Fatalf("sign = %d %q, want 0", code, stderr)
	}
}

// notRefusal returns nil when code is exit status 1 and stderr is one line
// about the file at path, and an error saying what the command did otherwise.
func notRefusal(code int, stderr, path string) error {
	if code != 1 || !strings.HasPrefix(stderr, "signrelease: "+path+": ") || strings.Count(stderr, "\n") != 1 {
		return fmt.Errorf("run exited %d with stderr %q, want exit 1 and one line about %s", code, stderr, path)
	}
	return nil
}

// A signature made with a key verifies under that key's public half, as one
// line of standard base64 of an ML-DSA-87 signature, through the functions,
// through the commands the release workflow runs, and through OpenSSL.
func TestSignAndVerify(t *testing.T) {
	priv, pub, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := sign(priv, []byte(checksums))
	if err != nil {
		t.Fatal(err)
	}
	if err := verify(pub, []byte(checksums), sig); err != nil {
		t.Errorf("verify of a signature by the key: %v", err)
	}
	n := base64.StdEncoding.EncodedLen(mldsa.MLDSA87SignatureSize)
	if len(sig) != n+1 || sig[n] != '\n' || bytes.ContainsAny(sig[:n], "\r\n") {
		t.Errorf("the signature is %d bytes ending %q, want one line of %d base64 characters and a newline", len(sig), sig[max(len(sig)-2, 0):], n)
	}

	dir := t.TempDir()
	key, pubPath := newKeyPair(t, dir, "release")
	info, err := os.Stat(key)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("keygen wrote the private key with mode %v, want 0600", info.Mode().Perm())
	}
	doc := writeFile(t, dir, "checksums.txt", []byte(checksums))
	sigPath := filepath.Join(dir, "checksums.txt.sig")
	signWith(t, key, doc, sigPath)
	if code, stderr := runCmd("verify", "-pub", pubPath, "-in", doc, "-sig", sigPath); code != 0 || stderr != "" {
		t.Errorf("verify = %d %q, want 0 and nothing on stderr", code, stderr)
	}

	t.Run("OpenSSLVerifies", func(t *testing.T) {
		if _, err := exec.LookPath("openssl"); err != nil {
			t.Skip("no openssl on PATH")
		}
		list, err := exec.Command("openssl", "list", "-signature-algorithms").Output()
		if err != nil {
			t.Fatalf("openssl list -signature-algorithms: %v", err)
		}
		if !bytes.Contains(list, []byte("ML-DSA-87")) {
			t.Skip("the openssl on PATH does not list ML-DSA-87")
		}
		line, err := os.ReadFile(sigPath)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(string(line), "\n"))
		if err != nil {
			t.Fatal(err)
		}
		bin := writeFile(t, dir, "checksums.txt.sig.bin", raw)
		openssl := func(in string) ([]byte, error) {
			return exec.Command("openssl", "pkeyutl", "-verify", "-pubin", "-inkey", pubPath, "-rawin", "-in", in, "-sigfile", bin).CombinedOutput()
		}
		if out, err := openssl(doc); err != nil {
			t.Fatalf("openssl does not verify the signature: %v\n%s", err, out)
		}
		changed := writeFile(t, dir, "changed.txt", []byte(strings.Replace(checksums, "00", "01", 1)))
		if out, err := openssl(changed); err == nil {
			t.Fatalf("openssl verifies the signature over a changed document:\n%s", out)
		}
	})
}

// Every input that is not what its flag asks for is refused with exit status
// 1 and one line naming its file, a signature by any other key or over any
// other document does not verify, and no command writes over a file.
func TestRefusals(t *testing.T) {
	dir := t.TempDir()
	key, pub := newKeyPair(t, dir, "release")
	otherKey, _ := newKeyPair(t, dir, "other")
	doc := writeFile(t, dir, "checksums.txt", []byte(checksums))
	sig := filepath.Join(dir, "checksums.txt.sig")
	signWith(t, key, doc, sig)
	line, err := os.ReadFile(sig)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("ChangedDocument", func(t *testing.T) {
		changed := writeFile(t, dir, "changed.txt", []byte(strings.Replace(checksums, "00", "01", 1)))
		code, stderr := runCmd("verify", "-pub", pub, "-in", changed, "-sig", sig)
		if err := notRefusal(code, stderr, changed); err != nil {
			t.Error(err)
		}
	})
	t.Run("SignatureByAnotherKey", func(t *testing.T) {
		other := filepath.Join(dir, "other.sig")
		signWith(t, otherKey, doc, other)
		code, stderr := runCmd("verify", "-pub", pub, "-in", doc, "-sig", other)
		if err := notRefusal(code, stderr, doc); err != nil {
			t.Error(err)
		}
	})
	t.Run("SignatureOfTwoLines", func(t *testing.T) {
		split := writeFile(t, dir, "split.sig", []byte(string(line[:3000])+"\n"+string(line[3000:])))
		code, stderr := runCmd("verify", "-pub", pub, "-in", doc, "-sig", split)
		if err := notRefusal(code, stderr, split); err != nil {
			t.Error(err)
		}
	})
	t.Run("SignatureOf64Bytes", func(t *testing.T) {
		short := writeFile(t, dir, "short.sig", []byte(base64.StdEncoding.EncodeToString(make([]byte, 64))+"\n"))
		code, stderr := runCmd("verify", "-pub", pub, "-in", doc, "-sig", short)
		if err := notRefusal(code, stderr, short); err != nil {
			t.Error(err)
		}
	})
	t.Run("Ed25519PublicKey", func(t *testing.T) {
		edPub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKIXPublicKey(edPub)
		if err != nil {
			t.Fatal(err)
		}
		ed := writeFile(t, dir, "ed25519.pub.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
		code, stderr := runCmd("verify", "-pub", ed, "-in", doc, "-sig", sig)
		if err := notRefusal(code, stderr, ed); err != nil {
			t.Error(err)
		}
	})
	t.Run("MLDSA65PublicKey", func(t *testing.T) {
		k, err := mldsa.GenerateKey(mldsa.MLDSA65())
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKIXPublicKey(k.PublicKey())
		if err != nil {
			t.Fatal(err)
		}
		middle := writeFile(t, dir, "mldsa65.pub.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
		code, stderr := runCmd("verify", "-pub", middle, "-in", doc, "-sig", sig)
		if err := notRefusal(code, stderr, middle); err != nil {
			t.Error(err)
		}
	})
	t.Run("MLDSA65PrivateKey", func(t *testing.T) {
		k, err := mldsa.GenerateKey(mldsa.MLDSA65())
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		middle := writeFile(t, dir, "mldsa65.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
		code, stderr := runCmd("sign", "-key", middle, "-in", doc, "-out", filepath.Join(dir, "mldsa65.sig"))
		if err := notRefusal(code, stderr, middle); err != nil {
			t.Error(err)
		}
	})
	t.Run("PrivateKeyNotPEM", func(t *testing.T) {
		notPEM := writeFile(t, dir, "not-pem.key", []byte("not a key\n"))
		code, stderr := runCmd("sign", "-key", notPEM, "-in", doc, "-out", filepath.Join(dir, "not-pem.sig"))
		if err := notRefusal(code, stderr, notPEM); err != nil {
			t.Error(err)
		}
	})
	t.Run("KeygenOntoExistingKey", func(t *testing.T) {
		kept := writeFile(t, dir, "kept.key", []byte("kept\n"))
		newPub := filepath.Join(dir, "new.pub.pem")
		code, stderr := runCmd("keygen", "-key", kept, "-pub", newPub)
		if err := notRefusal(code, stderr, kept); err != nil {
			t.Error(err)
		}
		if got, _ := os.ReadFile(kept); string(got) != "kept\n" {
			t.Errorf("keygen changed an existing file to %q", got)
		}
		if _, err := os.Stat(newPub); !os.IsNotExist(err) {
			t.Errorf("a refused keygen left %s behind (%v)", newPub, err)
		}
	})
	t.Run("KeygenOntoExistingPub", func(t *testing.T) {
		kept := writeFile(t, dir, "kept.pub.pem", []byte("kept\n"))
		newKey := filepath.Join(dir, "new.key")
		code, stderr := runCmd("keygen", "-key", newKey, "-pub", kept)
		if err := notRefusal(code, stderr, kept); err != nil {
			t.Error(err)
		}
		if got, _ := os.ReadFile(kept); string(got) != "kept\n" {
			t.Errorf("keygen changed an existing file to %q", got)
		}
		if _, err := os.Stat(newKey); !os.IsNotExist(err) {
			t.Errorf("a refused keygen left %s behind (%v)", newKey, err)
		}
	})
	t.Run("SignOntoExistingSig", func(t *testing.T) {
		kept := writeFile(t, dir, "kept.sig", []byte("kept\n"))
		code, stderr := runCmd("sign", "-key", key, "-in", doc, "-out", kept)
		if err := notRefusal(code, stderr, kept); err != nil {
			t.Error(err)
		}
		if got, _ := os.ReadFile(kept); string(got) != "kept\n" {
			t.Errorf("sign changed an existing file to %q", got)
		}
	})
	t.Run("UsageErrors", func(t *testing.T) {
		for _, args := range [][]string{
			{"nope"},
			{},
			{"sign", "-key", key, "-in", doc},
			{"verify", "-pub", pub, "-in", doc, "-sig", sig, "extra"},
		} {
			if code, stderr := runCmd(args...); code != 2 || stderr == "" {
				t.Errorf("run(%q) = %d %q, want 2 and usage on stderr", args, code, stderr)
			}
		}
	})
}
