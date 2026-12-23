package signing

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Annotations of a signature's layer in a registry.
const (
	annotationSignature   = "dev.cosignproject.cosign/signature"
	annotationCertificate = "dev.sigstore.cosign/certificate"
	annotationChain       = "dev.sigstore.cosign/chain"
	annotationBundle      = "dev.sigstore.cosign/bundle"
)

// signStatement is the statement type that only says "this image is signed".
const signStatement = "https://sigstore.dev/cosign/sign/"

// Attestation is a signed statement about an image that checked out.
type Attestation struct {
	Type   string `json:"type"`
	Signer Signer `json:"signer"`
	// Builder, Repository and Commit are set for build provenance.
	Builder    string `json:"builder,omitempty"`
	Repository string `json:"repository,omitempty"`
	Commit     string `json:"commit,omitempty"`
}

// Provenance reports whether an attestation says how the image was built.
func (a Attestation) Provenance() bool {
	return strings.HasPrefix(a.Type, "https://slsa.dev/provenance/")
}

// annotated reads the certificate and log entry beside a signature.
func (s *signed) annotated(annotations map[string]string) error {
	if text := annotations[annotationCertificate]; text != "" {
		list, err := parseCertificates([]byte(text))
		if err != nil || len(list) != 1 {
			return errors.New("its certificate could not be read")
		}
		s.leaf = list[0].Raw
	}
	if text := annotations[annotationChain]; text != "" {
		chain, err := parseCertificates([]byte(text))
		if err != nil {
			return errors.New("its certificate chain could not be read")
		}
		s.chain = chain
	}
	if text := annotations[annotationBundle]; text != "" {
		var bundle struct {
			SignedEntryTimestamp []byte
			Payload              Entry
		}
		if json.Unmarshal([]byte(text), &bundle) != nil {
			return errors.New("its transparency log entry could not be read")
		}
		bundle.Payload.Promise = bundle.SignedEntryTimestamp
		s.entries = append(s.entries, bundle.Payload)
	}
	return nil
}

// Signature checks one signature of the image with digest: payload is the
// signed document and annotations are its layer's.
func (t Trust) Signature(digest string, payload []byte, annotations map[string]string) (Signer, error) {
	signature, err := base64.StdEncoding.DecodeString(annotations[annotationSignature])
	if err != nil {
		return Signer{}, errors.New("a signature could not be read")
	}
	s := signed{message: payload, content: [][]byte{payload}, signature: signature}
	if err = s.annotated(annotations); err != nil {
		return Signer{}, err
	}
	who, err := t.verify(s)
	if err != nil {
		return who, err
	}
	// Only now is the payload worth reading: it must name this image.
	var doc struct {
		Critical struct {
			Type  string `json:"type"`
			Image struct {
				Digest string `json:"docker-manifest-digest"`
			} `json:"image"`
		} `json:"critical"`
	}
	if json.Unmarshal(payload, &doc) != nil || doc.Critical.Image.Digest != digest || digest == "" {
		return Signer{}, errors.New("the signature is for another image")
	}
	return who, nil
}

type envelope struct {
	PayloadType string `json:"payloadType"`
	Payload     []byte `json:"payload"`
	Signatures  []struct {
		Sig []byte `json:"sig"`
	} `json:"signatures"`
}

// Envelope checks a signed statement about the image with digest, whose
// certificate and log entry are in annotations.
func (t Trust) Envelope(digest string, raw []byte, annotations map[string]string) (Attestation, error) {
	var s signed
	if err := s.annotated(annotations); err != nil {
		return Attestation{}, err
	}
	return t.statement(digest, raw, s)
}

func (t Trust) statement(digest string, raw []byte, s signed) (Attestation, error) {
	var e envelope
	if json.Unmarshal(raw, &e) != nil || len(e.Signatures) == 0 || len(e.Signatures) > 10 {
		return Attestation{}, errors.New("the attestation could not be read")
	}
	if e.PayloadType != "application/vnd.in-toto+json" {
		return Attestation{}, errors.New("the attestation has an unknown type")
	}
	s.message = fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(e.PayloadType), e.PayloadType, len(e.Payload), e.Payload)
	s.content = [][]byte{raw, e.Payload}
	var who Signer
	var err error
	for _, sig := range e.Signatures {
		s.signature = sig.Sig
		if who, err = t.verify(s); err == nil {
			break
		}
	}
	if err != nil {
		return Attestation{}, err
	}
	return describe(digest, e.Payload, who)
}

// describe reads a verified statement, which must be about digest.
func describe(digest string, payload []byte, who Signer) (Attestation, error) {
	var doc struct {
		Type    string `json:"_type"`
		Subject []struct {
			Digest map[string]string `json:"digest"`
		} `json:"subject"`
		PredicateType string          `json:"predicateType"`
		Predicate     json.RawMessage `json:"predicate"`
	}
	if json.Unmarshal(payload, &doc) != nil || !strings.HasPrefix(doc.Type, "https://in-toto.io/Statement/") {
		return Attestation{}, errors.New("the attestation is not a statement")
	}
	about := false
	for _, s := range doc.Subject {
		about = about || (digest != "" && "sha256:"+strings.ToLower(s.Digest["sha256"]) == digest)
	}
	if !about {
		return Attestation{}, errors.New("the attestation is about another image")
	}
	if len(doc.PredicateType) > 300 {
		return Attestation{}, errors.New("the attestation has an unknown type")
	}
	a := Attestation{Type: doc.PredicateType, Signer: who}
	if !a.Provenance() {
		return a, nil
	}
	type dependency struct {
		URI    string            `json:"uri"`
		Digest map[string]string `json:"digest"`
	}
	var p struct {
		// Version 0.2.
		Builder struct {
			ID string `json:"id"`
		} `json:"builder"`
		Invocation struct {
			ConfigSource dependency `json:"configSource"`
		} `json:"invocation"`
		// Version 1.
		BuildDefinition struct {
			ExternalParameters struct {
				Workflow struct {
					Repository string `json:"repository"`
				} `json:"workflow"`
				Source json.RawMessage `json:"source"`
			} `json:"externalParameters"`
			ResolvedDependencies []dependency `json:"resolvedDependencies"`
		} `json:"buildDefinition"`
		RunDetails struct {
			Builder struct {
				ID string `json:"id"`
			} `json:"builder"`
		} `json:"runDetails"`
	}
	if len(doc.Predicate) == 0 || json.Unmarshal(doc.Predicate, &p) != nil {
		return a, errors.New("the build provenance could not be read")
	}
	from := p.Invocation.ConfigSource
	a.Builder = clean(p.Builder.ID)
	if strings.HasPrefix(doc.PredicateType, "https://slsa.dev/provenance/v1") {
		a.Builder = clean(p.RunDetails.Builder.ID)
		from = dependency{URI: p.BuildDefinition.ExternalParameters.Workflow.Repository}
		if from.URI == "" {
			var source string
			if json.Unmarshal(p.BuildDefinition.ExternalParameters.Source, &source) == nil {
				from.URI = source
			}
		}
		for _, d := range p.BuildDefinition.ResolvedDependencies {
			if from.URI == "" || Repository(d.URI) == Repository(from.URI) {
				from.URI, from.Digest = d.URI, d.Digest
				break
			}
		}
	}
	a.Repository = Repository(clean(from.URI))
	for _, k := range []string{"sha1", "gitCommit", "sha256"} {
		if v := from.Digest[k]; a.Commit == "" && len(v) <= 64 && isHex(v) {
			a.Commit = v
		}
	}
	return a, nil
}

func isHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}

// clean drops a value that is too long or holds control characters.
func clean(s string) string {
	if len(s) > 500 || strings.ContainsFunc(s, func(r rune) bool { return r < 32 || r == 127 }) {
		return ""
	}
	return s
}

// Repository writes a source repository's address one way: https, without a
// user, a version, .git or a trailing slash, its host in lower case.
func Repository(uri string) string {
	uri = strings.TrimPrefix(strings.TrimSpace(uri), "git+")
	scheme, rest, ok := strings.Cut(uri, "://")
	if !ok || (scheme != "https" && scheme != "http" && scheme != "git" && scheme != "ssh") {
		return ""
	}
	rest, _, _ = strings.Cut(rest, "#")
	rest, _, _ = strings.Cut(rest, "?")
	host, path, _ := strings.Cut(rest, "/")
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	path, _, _ = strings.Cut(path, "@")
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" {
		return ""
	}
	return "https://" + strings.ToLower(host) + "/" + path
}

// Bundle checks a signature or attestation of the image with digest kept as
// one bundle document. For a plain signature the attestation's Type is
// empty.
func (t Trust) Bundle(digest string, raw []byte) (Attestation, error) {
	var b struct {
		MediaType string `json:"mediaType"`
		Material  struct {
			Certificate struct {
				Raw []byte `json:"rawBytes"`
			} `json:"certificate"`
			Chain struct {
				Certificates []struct {
					Raw []byte `json:"rawBytes"`
				} `json:"certificates"`
			} `json:"x509CertificateChain"`
			Entries []struct {
				LogIndex json.RawMessage `json:"logIndex"`
				LogID    struct {
					KeyID []byte `json:"keyId"`
				} `json:"logId"`
				IntegratedTime json.RawMessage `json:"integratedTime"`
				Promise        struct {
					Timestamp []byte `json:"signedEntryTimestamp"`
				} `json:"inclusionPromise"`
				Body string `json:"canonicalizedBody"`
			} `json:"tlogEntries"`
		} `json:"verificationMaterial"`
		Envelope json.RawMessage `json:"dsseEnvelope"`
	}
	if json.Unmarshal(raw, &b) != nil || !strings.HasPrefix(b.MediaType, "application/vnd.dev.sigstore.bundle") {
		return Attestation{}, errors.New("a signature bundle could not be read")
	}
	if len(b.Envelope) == 0 {
		return Attestation{}, errors.New("a signature bundle holds no statement about the image")
	}
	s := signed{leaf: b.Material.Certificate.Raw}
	for i, c := range b.Material.Chain.Certificates {
		if i == 0 && len(s.leaf) == 0 {
			s.leaf = c.Raw
			continue
		}
		if list, err := parseCertificates(toPEM(c.Raw)); err == nil {
			s.chain = append(s.chain, list...)
		}
	}
	number := func(v json.RawMessage) int64 {
		n, _ := strconv.ParseInt(strings.Trim(string(v), `"`), 10, 64)
		return n
	}
	for _, e := range b.Material.Entries {
		s.entries = append(s.entries, Entry{Body: e.Body, IntegratedTime: number(e.IntegratedTime), LogID: hex.EncodeToString(e.LogID.KeyID), LogIndex: number(e.LogIndex), Promise: e.Promise.Timestamp})
	}
	a, err := t.statement(digest, b.Envelope, s)
	if err == nil && strings.HasPrefix(a.Type, signStatement) {
		a.Type = ""
	}
	return a, err
}

func toPEM(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// Digest is the content digest of b.
func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}
