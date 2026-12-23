package supplychain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/signing"
)

// States of a check.
const (
	Verified   = "verified"   // a trusted signature
	Unverified = "unverified" // signatures, but none that is trusted
	Unsigned   = "unsigned"
	Unknown    = "unknown" // not checked, or it could not be
)

// Check is what was found for one image by its digest.
type Check struct {
	Repository   string                `json:"repository"`
	Digest       string                `json:"digest"`
	State        string                `json:"state"`
	Signers      []signing.Signer      `json:"signers"`
	Attestations []signing.Attestation `json:"attestations"`
	// Problems say why signatures were not accepted.
	Problems  []string  `json:"problems"`
	CheckedAt time.Time `json:"checkedAt"`
}

// Limits on what one check reads from a registry.
const (
	maxManifest  = 1 << 20
	maxSignature = 256 << 10
	maxStatement = 8 << 20
	maxLayers    = 20
	checkLimit   = 90 * time.Second
)

type layer struct {
	MediaType    string            `json:"mediaType"`
	Digest       string            `json:"digest"`
	Size         int64             `json:"size"`
	ArtifactType string            `json:"artifactType"`
	Annotations  map[string]string `json:"annotations"`
}

type manifest struct {
	Layers    []layer `json:"layers"`
	Manifests []layer `json:"manifests"`
}

// check asks an image's registry for its signatures and attestations and
// checks them. An error means that the registry could not be read, which
// is not the same as unsigned.
func (m *Module) check(ctx context.Context, env, repository, digest string, trust signing.Trust) (Check, error) {
	c := Check{Repository: repository, Digest: digest, State: Unsigned, Signers: []signing.Signer{}, Attestations: []signing.Attestation{}, Problems: []string{}, CheckedAt: m.now()}
	ctx, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	found := 0
	problem := func(err error) {
		if s := sentence(err); !slices.Contains(c.Problems, s) && len(c.Problems) < 10 {
			c.Problems = append(c.Problems, s)
		}
	}
	signer := func(s signing.Signer) {
		if !slices.ContainsFunc(c.Signers, func(o signing.Signer) bool {
			return o.Root == s.Root && o.Subject == s.Subject && o.Issuer == s.Issuer
		}) {
			c.Signers = append(c.Signers, s)
		}
	}
	read := func(kind, ref string, limit int64) ([]byte, error) {
		b, err := m.Content(ctx, env, repository, kind, ref, limit)
		if err != nil && errors.Is(err, m.Missing) {
			return nil, nil
		}
		return b, err
	}
	list := func(kind, ref string) (manifest, error) {
		var x manifest
		b, err := read(kind, ref, maxManifest)
		if err != nil || b == nil {
			return x, err
		}
		if json.Unmarshal(b, &x) != nil {
			return x, errors.New("the registry returned an unexpected response")
		}
		x.Layers, x.Manifests = x.Layers[:min(len(x.Layers), maxLayers)], x.Manifests[:min(len(x.Manifests), 5*maxLayers)]
		return x, nil
	}
	// blob reads a layer that is not too large; its digest is checked where
	// it is read.
	blob := func(l layer, limit int64) ([]byte, error) {
		if l.Size > limit {
			return nil, errors.New("a signature is too large")
		}
		return read("blobs", l.Digest, limit)
	}
	base := strings.Replace(digest, ":", "-", 1)

	signatures, err := list("manifests", base+".sig")
	if err != nil {
		return c, err
	}
	for _, l := range signatures.Layers {
		b, err := blob(l, maxSignature)
		if err != nil {
			return c, err
		}
		found++
		if who, err := trust.Signature(digest, b, l.Annotations); err != nil {
			problem(err)
		} else {
			signer(who)
		}
	}
	statements, err := list("manifests", base+".att")
	if err != nil {
		return c, err
	}
	for _, l := range statements.Layers {
		b, err := blob(l, maxStatement)
		if err != nil {
			return c, err
		}
		if a, err := trust.Envelope(digest, b, l.Annotations); err != nil {
			problem(err)
		} else {
			c.Attestations = append(c.Attestations, a)
		}
	}
	referrers, err := list("referrers", digest)
	if err == nil && len(referrers.Manifests) == 0 {
		// Registries without the referrers API keep the same list as a tag.
		referrers, err = list("manifests", base)
	}
	if err != nil {
		return c, err
	}
	bundles := 0
	for _, r := range referrers.Manifests {
		if !strings.HasPrefix(r.ArtifactType, "application/vnd.dev.sigstore.bundle") || bundles == maxLayers {
			continue
		}
		bundles++
		x, err := list("manifests", r.Digest)
		if err != nil {
			return c, err
		}
		if len(x.Layers) != 1 {
			problem(errors.New("a signature bundle could not be read"))
			continue
		}
		b, err := blob(x.Layers[0], maxStatement)
		if err != nil {
			return c, err
		}
		a, err := trust.Bundle(digest, b)
		switch {
		case err != nil:
			found++
			problem(err)
		case a.Type == "":
			found++
			signer(a.Signer)
		default:
			c.Attestations = append(c.Attestations, a)
		}
	}
	switch {
	case len(c.Signers) > 0:
		c.State = Verified
	case found > 0:
		c.State = Unverified
	}
	return c, nil
}

// asks reports whether a registry may be asked about an image: it is saved
// under Registries, or on the list of public ones.
func (m *Module) asks(ctx context.Context, env, repository string, public []string) error {
	host := imageref.Host(repository)
	if slices.Contains(public, host) {
		return nil
	}
	ok, err := m.Configured(ctx, env, repository)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New(host + " is neither saved under Registries nor a public registry in the settings")
	}
	return nil
}

// checked returns an image's check: the kept one while it is fresh and the
// trust has not changed, unless again.
func (m *Module) checked(ctx context.Context, env, repository, digest string, again bool) (Check, error) {
	settings, err := m.settings(ctx)
	if err != nil {
		return Check{}, err
	}
	trust, name, err := m.trust(ctx)
	if err != nil {
		return Check{}, err
	}
	var c Check
	if !again {
		err = m.DB.QueryRow(ctx, `SELECT result FROM supply_checks WHERE repository=$1 AND digest=$2 AND trust=$3 AND checked_at>$4`, repository, digest, name, m.now().Add(-time.Duration(settings.RecheckHours)*time.Hour)).Scan(&c)
		if err == nil || !errors.Is(err, pgx.ErrNoRows) {
			return c, err
		}
	}
	if err = m.asks(ctx, env, repository, settings.PublicHosts); err != nil {
		return c, err
	}
	if c, err = m.check(ctx, env, repository, digest, trust); err != nil {
		return c, err
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO supply_checks(repository,digest,trust,result,checked_at) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(repository,digest) DO UPDATE SET trust=EXCLUDED.trust,result=EXCLUDED.result,checked_at=EXCLUDED.checked_at`, repository, digest, name, jsonOf(c), c.CheckedAt)
	return c, err
}

// ---- rules --------------------------------------------------------------------

// Signer is who a rule accepts: a trusted key, or an identity a trusted
// authority vouches for. Subject may hold * for anything; Issuer is exact.
type Signer struct {
	Root    string `json:"root"`
	Subject string `json:"subject"`
	Issuer  string `json:"issuer"`
}

// Rule says who must have signed an image, and from which repositories it
// must be built, before it is deployed.
type Rule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	// Mode is warn (say so and go on) or block.
	Mode string `json:"mode"`
	// Images are patterns of names; EnvironmentIDs the Servers it is for,
	// every one when empty.
	Images         []string `json:"images"`
	EnvironmentIDs []string `json:"environmentIds"`
	// Signers are accepted; anyone trusted when empty.
	Signers []Signer `json:"signers"`
	// Repositories are patterns of source repositories. The build
	// provenance, or the signer's certificate, must name one.
	Repositories []string `json:"repositories"`
}

func (r *Rule) validate(roots []Root) error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len(r.Name) > 100 {
		return errors.New("Name the rule, in at most 100 characters")
	}
	if r.Mode != "warn" && r.Mode != "block" {
		return errors.New("A rule warns or blocks")
	}
	var err error
	if r.Images, err = patterns(r.Images, 50); err != nil {
		return err
	}
	if len(r.Images) == 0 {
		return errors.New("Name the images the rule is for; * is every image")
	}
	if r.Repositories, err = patterns(r.Repositories, 50); err != nil {
		return err
	}
	for _, p := range r.Repositories {
		if !strings.HasPrefix(p, "https://") || strings.Contains(strings.SplitN(strings.TrimPrefix(p, "https://"), "/", 2)[0], "*") {
			return errors.New("A source repository is an address such as https://git.example.com/team/*")
		}
	}
	if len(r.Signers) > 50 || len(r.EnvironmentIDs) > 500 {
		return errors.New("The rule lists too much")
	}
	for i := range r.Signers {
		s := &r.Signers[i]
		s.Subject, s.Issuer = strings.TrimSpace(s.Subject), strings.TrimSpace(s.Issuer)
		at := slices.IndexFunc(roots, func(x Root) bool { return x.ID == s.Root })
		if at < 0 {
			return errors.New("A signer uses a key or authority that is not trusted any more")
		}
		if roots[at].Kind == "key" {
			s.Subject, s.Issuer = "", ""
			continue
		}
		// An authority vouches for anyone, so an open pattern allows anyone.
		if len(strings.Trim(s.Subject, "*")) < 4 || len(s.Subject) > 500 || s.Issuer == "" || strings.Contains(s.Issuer, "*") || len(s.Issuer) > 300 {
			return errors.New("An identity needs its subject, such as https://git.example.com/team/*, and its exact issuer")
		}
	}
	if r.Signers == nil {
		r.Signers = []Signer{}
	}
	if r.EnvironmentIDs == nil {
		r.EnvironmentIDs = []string{}
	}
	return nil
}

func (s Signer) is(who signing.Signer) bool {
	return s.Root == who.Root && (who.Kind == "key" || (s.Issuer == who.Issuer && imageref.Glob(s.Subject, who.Subject)))
}

func (r Rule) accepts(who signing.Signer) bool {
	return len(r.Signers) == 0 || slices.ContainsFunc(r.Signers, func(s Signer) bool { return s.is(who) })
}

func (r Rule) covers(env, repository string) bool {
	return r.Enabled && (len(r.EnvironmentIDs) == 0 || slices.Contains(r.EnvironmentIDs, env)) &&
		slices.ContainsFunc(r.Images, func(p string) bool { return imageref.Match(p, repository) })
}

// refuses says why an image does not meet a rule, or returns an empty
// string.
func (r Rule) refuses(c Check) string {
	signed := false
	from := []string{}
	for _, s := range c.Signers {
		if r.accepts(s) {
			signed = true
			from = append(from, signing.Repository(s.Repository))
		}
	}
	if !signed {
		switch {
		case c.State == Unsigned:
			return "it is not signed"
		case len(c.Signers) > 0:
			return "it is not signed by anyone the rule accepts"
		}
		return "none of its signatures is trusted (" + strings.TrimSuffix(strings.Join(c.Problems, " "), ".") + ")"
	}
	if len(r.Repositories) == 0 {
		return ""
	}
	for _, a := range c.Attestations {
		if a.Provenance() && r.accepts(a.Signer) {
			from = append(from, a.Repository)
		}
	}
	for _, repository := range from {
		if repository != "" && slices.ContainsFunc(r.Repositories, func(p string) bool { return imageref.Glob(p, repository) }) {
			return ""
		}
	}
	for _, repository := range from {
		if repository != "" {
			return "it was built from " + repository
		}
	}
	return "nothing trusted says which repository it was built from"
}

func (m *Module) rules(ctx context.Context) ([]Rule, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,enabled,mode,images,environment_ids,signers,repositories FROM supply_rules ORDER BY position,id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Rule, error) {
		var x Rule
		err := r.Scan(&x.ID, &x.Name, &x.Enabled, &x.Mode, &x.Images, &x.EnvironmentIDs, &x.Signers, &x.Repositories)
		return x, err
	})
}

// Gate checks the images a deployment is about to run, which are on the
// Server by now, against the rules. What cannot be checked does not meet a
// rule.
func (m *Module) Gate(ctx context.Context, env environments.Environment, subject string, refs func() ([]string, error), out io.Writer) error {
	rules, err := m.rules(ctx)
	if err != nil {
		return errors.New("the supply chain rules could not be read")
	}
	rules = slices.DeleteFunc(rules, func(r Rule) bool {
		return !r.Enabled || (len(r.EnvironmentIDs) > 0 && !slices.Contains(r.EnvironmentIDs, env.ID))
	})
	if len(rules) == 0 {
		return nil
	}
	if m.Bypassed != nil && m.Bypassed(ctx) {
		fmt.Fprintln(out, "Supply chain rules: skipped for a rollback to the images that ran before.")
		return nil
	}
	reasons := []string{}
	blocked, asked := false, false
	refuse := func(r Rule, image, why string) {
		reasons = append(reasons, image+": "+why+" (rule "+r.Name+")")
		blocked = blocked || r.Mode == "block"
	}
	images, err := refs()
	if err != nil {
		asked = true
		for _, r := range rules {
			refuse(r, "the images", "they could not be listed: "+err.Error())
		}
	}
	for _, ref := range images {
		repository := repositoryOf(ref)
		covering := []Rule{}
		for _, r := range rules {
			if r.covers(env.ID, repository) {
				covering = append(covering, r)
			}
		}
		if len(covering) == 0 {
			continue
		}
		asked = true
		c, err := m.deployed(ctx, env, ref, repository, false)
		if err == nil && slices.ContainsFunc(covering, func(r Rule) bool { return r.refuses(c) != "" }) && c.CheckedAt.Before(m.now().Add(-time.Minute)) {
			// It may have been signed since the check that was kept.
			c, err = m.deployed(ctx, env, ref, repository, true)
		}
		for _, r := range covering {
			if err != nil {
				refuse(r, ref, "it could not be checked: "+err.Error())
			} else if why := r.refuses(c); why != "" {
				refuse(r, ref, why)
			}
		}
	}
	if !asked {
		return nil
	}
	outcome := "passed"
	switch {
	case blocked:
		outcome = "blocked"
	case len(reasons) > 0:
		outcome = "warned"
	}
	keep := context.WithoutCancel(ctx)
	if _, err = m.DB.Exec(keep, `INSERT INTO supply_decisions(id,at,environment_id,environment,subject,outcome,reasons) VALUES($1,$2,$3::uuid,$4,$5,$6,$7)`, platform.ID(), m.now(), env.ID, env.Name, subject, outcome, reasons); err != nil {
		return errors.New("the supply chain decision could not be recorded")
	}
	if m.Audit != nil {
		if err = m.Audit(keep, platform.AuditEntry{Actor: "system", Action: "supply-chain.gate", Resource: env.Name + " " + subject, Outcome: outcome, Category: "change", Details: map[string]any{"reasons": reasons}}); err != nil {
			return errors.New("the supply chain decision could not be recorded")
		}
	}
	for _, r := range reasons {
		fmt.Fprintf(out, "  %s\n", r)
	}
	switch outcome {
	case "blocked":
		return errors.New("Blocked by the supply chain rules: " + strings.Join(reasons[:min(3, len(reasons))], "; "))
	case "warned":
		fmt.Fprintln(out, "Supply chain rules: warnings only; continuing.")
	default:
		fmt.Fprintln(out, "Supply chain rules: passed.")
	}
	return nil
}

// deployed checks exactly the content a Server is about to run: the digest
// it pulled under this name.
func (m *Module) deployed(ctx context.Context, env environments.Environment, ref, repository string, again bool) (Check, error) {
	image, err := m.Inspect(ctx, env, ref)
	if err != nil {
		return Check{}, errors.New("it is not on the Server")
	}
	digest := digestIn(image.Digests, repository)
	if digest == "" {
		return Check{}, errors.New("it was not pulled from a registry, so nothing shows who made it")
	}
	return m.checked(ctx, env.ID, repository, digest, again)
}

// digestIn finds the digest a Server pulled for a repository.
func digestIn(digests []string, repository string) string {
	for _, d := range digests {
		if _, _, digest := imageref.Split(d); repositoryOf(d) == repository && imageref.ValidDigest(digest) {
			return digest
		}
	}
	return ""
}
