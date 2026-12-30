package supplychain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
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
	// Signers are accepted; any trusted key when empty, which is possible
	// only while no authority is trusted.
	Signers []Signer `json:"signers"`
	// NeedsSigners marks a rule from before signers were required next to
	// an authority. It warns and is not enforced until it names them.
	NeedsSigners bool `json:"needsSigners"`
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
	// An authority vouches for anyone who asks it, so "anyone trusted" would
	// be anyone at all.
	if len(r.Signers) == 0 && slices.ContainsFunc(roots, func(x Root) bool { return x.Kind == "authority" }) {
		return errors.New("Say who must have signed: an authority is trusted, and it vouches for anyone. Name keys, or identities with their issuer")
	}
	r.NeedsSigners = false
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
	if len(r.Signers) == 0 {
		return who.Kind == "key"
	}
	return slices.ContainsFunc(r.Signers, func(s Signer) bool { return s.is(who) })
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
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,enabled,mode,images,environment_ids,signers,repositories,needs_signers FROM supply_rules ORDER BY position,id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Rule, error) {
		var x Rule
		err := r.Scan(&x.ID, &x.Name, &x.Enabled, &x.Mode, &x.Images, &x.EnvironmentIDs, &x.Signers, &x.Repositories, &x.NeedsSigners)
		return x, err
	})
}

// Candidate is an image a deployment is about to run. ID is its content on
// the Server, when it is known already; the name is looked up otherwise.
type Candidate struct{ Reference, ID string }

// ErrBlocked is a deployment that a rule stopped.
var ErrBlocked = errors.New("Blocked by the supply chain rules")

// Contents are the images that met a blocking rule: what each name stood
// for when it was checked, as the image's ID on the Server or its digest in
// the registry. The caller must run exactly that. Names that only a warning
// or no rule was about are left out.
type Contents map[string]string

// Hold reports whether there is anything to hold a deployment to.
func (c Contents) Hold() bool { return len(c) > 0 }

// source is one place an image's content comes from.
type source struct{ repository, digest string }

// Gate checks the images a deployment is about to run, which are on the
// Server by now, against the rules. What cannot be checked does not meet a
// rule. The caller must then run exactly what was verified.
func (m *Module) Gate(ctx context.Context, env environments.Environment, subject string, refs func() ([]Candidate, error), out io.Writer) (Contents, error) {
	return m.judge(ctx, env, subject, refs, gate{resolve: m.onServer, ids: []string{env.ID}}, out)
}

// GateRemote checks images that Core does not see arrive, such as a
// cluster's: what each name's registry serves now is what is checked, and
// the caller pins it, or with pinned accepts only names that have their
// digest. A rule for one of the Servers in ids counts too.
func (m *Module) GateRemote(ctx context.Context, env environments.Environment, ids []string, subject string, refs []string, pinned bool, out io.Writer) (Contents, error) {
	g := gate{resolve: m.inRegistry, ids: append([]string{env.ID}, ids...), pinned: pinned, quiet: true}
	return m.judge(ctx, env, subject, func() ([]Candidate, error) {
		list := []Candidate{}
		for _, ref := range refs {
			list = append(list, Candidate{Reference: ref})
		}
		return list, nil
	}, g, out)
}

// gate is how a kind of deployment is checked.
type gate struct {
	resolve func(context.Context, environments.Environment, Candidate) ([]source, string, error)
	// ids are the Servers a rule may name; pinned refuses names without a
	// digest under a blocking rule.
	ids    []string
	pinned bool
	// quiet leaves out a decision that repeats the last one: a repository
	// that is applied again and again would fill the list.
	quiet bool
	// again leaves out one that was not passed either, for an hour, and soft
	// makes every refusal a warning.
	again, soft bool
}

// Enforced reports whether deployments to a Server or cluster are checked at
// all.
func (m *Module) Enforced(ctx context.Context) (bool, error) {
	rules, other, err := m.enforced(ctx)
	return len(rules) > 0 || other != "allow", err
}

func (m *Module) enforced(ctx context.Context) ([]Rule, string, error) {
	rules, err := m.rules(ctx)
	if err != nil {
		return nil, "", errors.New("the supply chain rules could not be read")
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return nil, "", errors.New("the supply chain rules could not be read")
	}
	return slices.DeleteFunc(rules, func(r Rule) bool { return !r.Enabled }), settings.OtherImages, nil
}

func (m *Module) judge(ctx context.Context, env environments.Environment, subject string, refs func() ([]Candidate, error), g gate, out io.Writer) (Contents, error) {
	rules, other, err := m.enforced(ctx)
	if err != nil {
		return nil, err
	}
	if len(rules) == 0 && other == "allow" {
		return nil, nil
	}
	if m.Bypassed != nil && m.Bypassed(ctx) {
		fmt.Fprintln(out, "Supply chain rules: skipped for a rollback to the images that ran before.")
		m.allowRestored(ctx, env, refs, g)
		return nil, nil
	}
	reasons, verified := []string{}, Contents{}
	blocked, warned := false, false
	refuse := func(mode, text string) {
		if g.soft {
			mode = "warn"
		}
		reasons = append(reasons, text)
		blocked, warned = blocked || mode == "block", true
	}
	images, err := refs()
	if err != nil {
		for _, r := range rules {
			if len(r.EnvironmentIDs) == 0 || slices.ContainsFunc(g.ids, func(id string) bool { return slices.Contains(r.EnvironmentIDs, id) }) {
				refuse(r.Mode, "the images: they could not be listed: "+err.Error()+" (rule "+r.Name+")")
			}
		}
		if other != "allow" || len(reasons) == 0 {
			refuse(other, "the images: they could not be listed: "+err.Error())
		}
	}
	for _, image := range images {
		ref := image.Reference
		sources, content, missing := g.resolve(ctx, env, image)
		covered, held := false, false
		for _, r := range rules {
			at := slices.DeleteFunc(slices.Clone(sources), func(s source) bool {
				return !slices.ContainsFunc(g.ids, func(id string) bool { return r.covers(id, s.repository) })
			})
			if len(at) == 0 {
				continue
			}
			covered, held = true, held || r.Mode == "block" && !r.NeedsSigners
			if r.NeedsSigners {
				refuse("warn", ref+": the rule "+r.Name+" is not enforced until it names its signers")
				continue
			}
			why := ""
			if missing != nil {
				why = "it could not be checked: " + missing.Error()
			}
			for _, s := range at {
				if missing != nil {
					break
				}
				if why = m.meets(ctx, env.ID, r, s); why == "" {
					break
				}
			}
			if why == "" && g.pinned && r.Mode == "block" && !strings.Contains(ref, "@") {
				why = "name it with the digest that was checked, " + ref + "@" + content + ", because a cluster pulls it again by itself"
			}
			if why != "" {
				refuse(r.Mode, ref+": "+why+" (rule "+r.Name+")")
			}
		}
		if held && content != "" {
			verified[ref] = content
		}
		if covered {
			continue
		}
		if text := ref + ": no rule covers it"; other == "allow" {
			reasons = append(reasons, text)
		} else {
			refuse(other, text)
		}
	}
	outcome := "passed"
	switch {
	case blocked:
		outcome = "blocked"
	case warned:
		outcome = "warned"
	}
	keep := context.WithoutCancel(ctx)
	if g.quiet {
		var same bool
		if err = m.DB.QueryRow(keep, `SELECT COALESCE((SELECT outcome=$3 AND reasons=$4 AND at>$5 FROM supply_decisions WHERE environment=$1 AND subject=$2 ORDER BY at DESC LIMIT 1),false)`, env.Name, subject, outcome, reasons, m.now().Add(-time.Hour)).Scan(&same); err != nil {
			return nil, errors.New("the supply chain decision could not be recorded")
		}
		if same && outcome == "blocked" && g.again {
			return nil, fmt.Errorf("%w: %s", ErrBlocked, strings.Join(reasons[:min(3, len(reasons))], "; "))
		}
		if same && (outcome == "passed" || g.again) {
			return verified, nil
		}
	}
	if _, err = m.DB.Exec(keep, `INSERT INTO supply_decisions(id,at,environment_id,environment,subject,outcome,reasons) VALUES($1,$2,(SELECT id FROM environments WHERE id::text=$3),$4,$5,$6,$7)`, platform.ID(), m.now(), env.ID, env.Name, subject, outcome, reasons); err != nil {
		return nil, errors.New("the supply chain decision could not be recorded")
	}
	if m.Audit != nil {
		if err = m.Audit(keep, platform.AuditEntry{Actor: "system", Action: "supply-chain.gate", Resource: env.Name + " " + subject, Outcome: outcome, Category: "change", Details: map[string]any{"reasons": reasons}}); err != nil {
			return nil, errors.New("the supply chain decision could not be recorded")
		}
	}
	for _, r := range reasons {
		fmt.Fprintf(out, "  %s\n", r)
	}
	switch outcome {
	case "blocked":
		return nil, fmt.Errorf("%w: %s", ErrBlocked, strings.Join(reasons[:min(3, len(reasons))], "; "))
	case "warned":
		fmt.Fprintln(out, "Supply chain rules: warnings only; continuing.")
	default:
		fmt.Fprintln(out, "Supply chain rules: passed.")
	}
	return verified, nil
}

// meets says why one place's content does not meet a rule, or returns an
// empty string.
func (m *Module) meets(ctx context.Context, env string, r Rule, s source) string {
	if s.digest == "" {
		return "it could not be checked: it was not pulled from a registry, so nothing shows who made it"
	}
	c, err := m.checked(ctx, env, s.repository, s.digest, false)
	if err == nil && r.refuses(c) != "" && c.CheckedAt.Before(m.now().Add(-time.Minute)) {
		// It may have been signed since the check that was kept.
		c, err = m.checked(ctx, env, s.repository, s.digest, true)
	}
	if err != nil {
		return "it could not be checked: " + err.Error()
	}
	return r.refuses(c)
}

// Pinned names an image on a Server by the digest of the content that was
// checked, when it was pulled under that name; otherwise by its ID.
func (m *Module) Pinned(ctx context.Context, env environments.Environment, ref, id string) (string, error) {
	image, err := m.Inspect(ctx, env, id)
	if err != nil {
		return "", err
	}
	if digest := digestIn(image.Digests, repositoryOf(ref)); digest != "" {
		name, tag, _ := imageref.Split(ref)
		return imageref.Join(name, tag, digest), nil
	}
	return id, nil
}

// imageID is an image named by its content instead of a repository.
var imageID = regexp.MustCompile(`^(?:sha256:)?[0-9a-f]{12,64}$`)

// onServer finds exactly the content a Server is about to run: the digest it
// pulled under this name. Content that has no digest under it (a name given
// on the Server, or the content's own ID) is judged by the names it was
// pulled under, so that renaming an image does not dodge a rule.
func (m *Module) onServer(ctx context.Context, env environments.Environment, c Candidate) ([]source, string, error) {
	at := c.ID
	if at == "" {
		at = c.Reference
	}
	image, err := m.Inspect(ctx, env, at)
	if err != nil {
		return []source{{repository: repositoryOf(c.Reference)}}, "", errors.New("it is not on the Server")
	}
	return sourcesOf(c.Reference, image.ID, image.Digests), image.ID, nil
}

// sourcesOf are the places an image on a Server came from, by the name it is
// run under.
func sourcesOf(reference, id string, digests []string) []source {
	own := source{repository: repositoryOf(reference)}
	if own.digest = digestIn(digests, own.repository); own.digest != "" {
		return []source{own}
	}
	list := []source{}
	if !imageID.MatchString(reference) || !strings.HasPrefix(strings.TrimPrefix(id, "sha256:"), strings.TrimPrefix(reference, "sha256:")) {
		list = append(list, own)
	}
	for _, d := range digests {
		if _, _, digest := imageref.Split(d); imageref.ValidDigest(digest) {
			list = append(list, source{repositoryOf(d), digest})
		}
	}
	return list
}

// inRegistry finds what a registry serves for an image now.
func (m *Module) inRegistry(ctx context.Context, env environments.Environment, c Candidate) ([]source, string, error) {
	own := source{repository: repositoryOf(c.Reference)}
	if !imageref.Valid(c.Reference) {
		return []source{own}, "", errors.New("it is not an image reference")
	}
	_, tag, digest := imageref.Split(c.Reference)
	if digest == "" {
		settings, err := m.settings(ctx)
		if err == nil {
			err = m.asks(ctx, env.ID, own.repository, settings.PublicHosts)
		}
		if err == nil {
			digest, err = m.Digest(ctx, env.ID, imageref.Join(own.repository, tag, ""))
		}
		if err == nil && !imageref.ValidDigest(digest) {
			err = errors.New("its registry gave no digest")
		}
		if err != nil {
			return []source{own}, "", err
		}
	}
	own.digest = digest
	return []source{own}, digest, nil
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
