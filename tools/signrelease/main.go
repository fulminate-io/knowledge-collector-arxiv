// SPDX-License-Identifier: Apache-2.0

//go:build go1.27

// Command signrelease makes the release signing key and makes and checks
// release signatures:
//
//	signrelease keygen -key PATH -pub PATH
//	signrelease sign -key PATH -in FILE -out FILE
//	signrelease verify -pub PATH -in FILE -sig FILE
//
// keygen writes a new ML-DSA-87 private key to -key (mode 0600) as a PKCS #8
// PEM, and its public key to -pub as an SPKI PEM. sign writes to -out the
// ML-DSA-87 signature of -in's bytes, with an empty context, as one line of
// standard base64. verify checks that the signature in -sig is one such line
// and verifies over -in under the public key in -pub. No command writes to a
// path that exists. Exit status: 0 done; 1 a refused or unreadable input, one
// line on stderr naming its file; 2 a usage error.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
)

const usage = `usage:
  signrelease keygen -key PATH -pub PATH
  signrelease sign -key PATH -in FILE -out FILE
  signrelease verify -pub PATH -in FILE -sig FILE
`

// inputError refuses one input of a command: flag is the flag that names
// its file, and msg says what is wrong with that file.
type inputError struct {
	flag, msg string
}

func (e *inputError) Error() string { return e.msg }

// refuse returns an inputError for the file flag names.
func refuse(flag, format string, args ...any) error {
	return &inputError{flag: flag, msg: fmt.Sprintf(format, args...)}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

// commandFlags are the flags each command requires, in usage order.
var commandFlags = map[string][]string{
	"keygen": {"key", "pub"},
	"sign":   {"key", "in", "out"},
	"verify": {"pub", "in", "sig"},
}

// run executes one command and returns its exit status.
func run(args []string, stderr io.Writer) int {
	if len(args) == 0 || commandFlags[args[0]] == nil {
		_, _ = io.WriteString(stderr, usage)
		return 2
	}
	set := flag.NewFlagSet("signrelease "+args[0], flag.ContinueOnError)
	set.SetOutput(stderr)
	paths := map[string]*string{}
	for _, name := range commandFlags[args[0]] {
		paths[name] = set.String(name, "", "file path")
	}
	if err := set.Parse(args[1:]); err != nil {
		return 2
	}
	if set.NArg() != 0 {
		_, _ = io.WriteString(stderr, usage)
		return 2
	}
	for _, name := range commandFlags[args[0]] {
		if *paths[name] == "" {
			_, _ = fmt.Fprintf(stderr, "signrelease %s: -%s is required\n%s", args[0], name, usage)
			return 2
		}
	}
	var err error
	switch args[0] {
	case "keygen":
		err = keygen(*paths["key"], *paths["pub"])
	case "sign":
		err = signFile(*paths["key"], *paths["in"], *paths["out"])
	case "verify":
		err = verifyFile(*paths["pub"], *paths["in"], *paths["sig"])
	}
	if err == nil {
		return 0
	}
	if ie, ok := errors.AsType[*inputError](err); ok {
		_, _ = fmt.Fprintf(stderr, "signrelease: %s: %s\n", *paths[ie.flag], ie.msg)
	} else {
		_, _ = fmt.Fprintf(stderr, "signrelease: %v\n", err)
	}
	return 1
}

// keygen writes a new key pair: the public key to pubPath, then the private
// key to keyPath, removing the public key file when the private key cannot be
// written.
func keygen(keyPath, pubPath string) error {
	privatePEM, publicPEM, err := generate()
	if err != nil {
		return err
	}
	if err := writeNew(pubPath, "pub", publicPEM, 0o644); err != nil {
		return err
	}
	if err := writeNew(keyPath, "key", privatePEM, 0o600); err != nil {
		return errors.Join(err, os.Remove(pubPath))
	}
	return nil
}

// signFile writes to outPath the signature line of inPath's bytes by the
// private key in keyPath.
func signFile(keyPath, inPath, outPath string) error {
	privatePEM, err := os.ReadFile(keyPath)
	if err != nil {
		return err
	}
	doc, err := os.ReadFile(inPath)
	if err != nil {
		return err
	}
	line, err := sign(privatePEM, doc)
	if err != nil {
		return err
	}
	return writeNew(outPath, "out", line, 0o644)
}

// verifyFile verifies the signature line in sigPath over inPath's bytes
// under the public key in pubPath.
func verifyFile(pubPath, inPath, sigPath string) error {
	publicPEM, err := os.ReadFile(pubPath)
	if err != nil {
		return err
	}
	doc, err := os.ReadFile(inPath)
	if err != nil {
		return err
	}
	line, err := os.ReadFile(sigPath)
	if err != nil {
		return err
	}
	return verify(publicPEM, doc, line)
}

// writeNew creates path with perm, refusing a path that exists, and writes
// data to it, removing the file when the write fails.
func writeNew(path, flag string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if errors.Is(err, fs.ErrExist) {
		return refuse(flag, "exists")
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close(), os.Remove(path))
	}
	if err := f.Close(); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// generate makes a new ML-DSA-87 key and returns it as a PKCS #8 PEM and its
// public key as an SPKI PEM.
func generate() (privatePEM, publicPEM []byte, err error) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(key.PublicKey())
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}), nil
}

// sign returns the signature of doc by the ML-DSA-87 private key in
// privatePEM: standard base64 of the signature and one newline.
func sign(privatePEM, doc []byte) ([]byte, error) {
	der, err := pemBlock(privatePEM, "PRIVATE KEY", "key")
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, refuse("key", "is not a PKCS #8 private key: %v", err)
	}
	key, ok := parsed.(*mldsa.PrivateKey)
	if !ok || key.PublicKey().Parameters() != mldsa.MLDSA87() {
		return nil, refuse("key", "holds %s, not an ML-DSA-87 private key", kind(parsed))
	}
	sig, err := key.Sign(nil, doc, nil)
	if err != nil {
		return nil, err
	}
	return []byte(base64.StdEncoding.EncodeToString(sig) + "\n"), nil
}

// verify returns nil when sigLine is one line of standard base64 of an
// ML-DSA-87 signature that verifies over doc under the public key in
// publicPEM.
func verify(publicPEM, doc, sigLine []byte) error {
	der, err := pemBlock(publicPEM, "PUBLIC KEY", "pub")
	if err != nil {
		return err
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return refuse("pub", "is not an SPKI public key: %v", err)
	}
	pub, ok := parsed.(*mldsa.PublicKey)
	if !ok || pub.Parameters() != mldsa.MLDSA87() {
		return refuse("pub", "holds %s, not an ML-DSA-87 public key", kind(parsed))
	}
	line := bytes.TrimSuffix(sigLine, []byte("\n"))
	if bytes.ContainsAny(line, "\r\n") {
		return refuse("sig", "is not one line")
	}
	sig, err := base64.StdEncoding.DecodeString(string(line))
	if err != nil {
		return refuse("sig", "is not standard base64: %v", err)
	}
	if len(sig) != mldsa.MLDSA87SignatureSize {
		return refuse("sig", "decodes to %d bytes, not the %d of an ML-DSA-87 signature", len(sig), mldsa.MLDSA87SignatureSize)
	}
	if err := mldsa.Verify(pub, doc, sig, nil); err != nil {
		return refuse("in", "does not verify under the -pub key with the -sig signature")
	}
	return nil
}

// pemBlock returns the bytes of the first PEM block of data, which must be of
// type typ; flag names the file data was read from.
func pemBlock(data []byte, typ, flag string) ([]byte, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, refuse(flag, "holds no PEM block")
	}
	if block.Type != typ {
		return nil, refuse(flag, "holds a PEM block of type %q, not %q", block.Type, typ)
	}
	return block.Bytes, nil
}

// kind names a parsed key for a refusal.
func kind(key any) string {
	switch k := key.(type) {
	case *mldsa.PrivateKey:
		return "an " + k.PublicKey().Parameters().String() + " private key"
	case *mldsa.PublicKey:
		return "an " + k.Parameters().String() + " public key"
	case ed25519.PrivateKey:
		return "an Ed25519 private key"
	case ed25519.PublicKey:
		return "an Ed25519 public key"
	}
	return fmt.Sprintf("a key of type %T", key)
}
