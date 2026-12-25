// Command supporterkey makes supporter keys (docs/SUPPORTER-KEY.md). It
// works offline and is not part of any image.
//
//	supporterkey new-key FILE
//	    makes a signing key in FILE (mode 0600) and prints its public half
//	supporterkey issue FILE NAME [DATE]
//	    prints a supporter key for NAME
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"wemanageit/internal/supporter"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "supporterkey:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	switch {
	case len(args) == 2 && args[0] == "new-key":
		return newKey(args[1], out)
	case (len(args) == 3 || len(args) == 4) && args[0] == "issue":
		since := time.Now().UTC().Format(time.DateOnly)
		if len(args) == 4 {
			since = args[3]
		}
		return issue(args[1], args[2], since, out)
	}
	return errors.New("usage: supporterkey new-key FILE | issue FILE NAME [DATE]")
}

func newKey(file string, out io.Writer) error {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return err
	}
	// Never replaces a key: the badges it signed would stop working.
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	if der, err = x509.MarshalPKIXPublicKey(public); err != nil {
		return err
	}
	return pem.Encode(out, &pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func issue(file, name, since string, out io.Writer) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return errors.New("the signing key is not a PEM file")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return errors.New("the signing key cannot be read")
	}
	private, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return errors.New("the signing key is not an Ed25519 key")
	}
	id := make([]byte, 8)
	if _, err = rand.Read(id); err != nil {
		return err
	}
	text, err := supporter.Sign(private, supporter.Key{ID: hex.EncodeToString(id), Name: name, Since: since})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, text)
	return err
}
