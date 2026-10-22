package websites

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Deployment states after the commit: waiting for CI's image, deploying
// it, live, or replaced by a later live release.
const (
	ReleaseWaiting   = "waiting"
	ReleaseDeploying = "deploying"
	ReleaseLive      = "live"
	ReleaseReplaced  = "replaced"
)

const deploySchema = `ALTER TABLE website_releases ADD COLUMN digest text NOT NULL DEFAULT '';
ALTER TABLE website_releases ADD COLUMN deployed_at timestamptz;`

// checkSchema adds the address releases are checked at over HTTP.
const checkSchema = `ALTER TABLE website_sites ADD COLUMN check_url text NOT NULL DEFAULT '';`

// Timings bound how long releases and previews wait; a zero field uses the
// default. Tests shorten them, before Start.
type Timings struct {
	// ImageWait bounds how long a release waits for CI's image, and
	// ImagePoll is how often the registry is asked for it.
	ImageWait, ImagePoll time.Duration
	// HealthWait bounds how long a new container has to become healthy.
	HealthWait time.Duration
	// PreviewStartWait bounds how long a started preview has to answer.
	PreviewStartWait time.Duration
	// PreviewSweep is how often expired previews are removed.
	PreviewSweep time.Duration
}

var defaultTimings = Timings{ImageWait: 45 * time.Minute, ImagePoll: 15 * time.Second, HealthWait: 90 * time.Second,
	PreviewStartWait: 90 * time.Second, PreviewSweep: 30 * time.Second}

// timings is m.Timings with the defaults for the fields left zero.
func (m *Module) timings() Timings {
	t, d := m.Timings, defaultTimings
	or := func(v *time.Duration, def time.Duration) {
		if *v <= 0 {
			*v = def
		}
	}
	or(&t.ImageWait, d.ImageWait)
	or(&t.ImagePoll, d.ImagePoll)
	or(&t.HealthWait, d.HealthWait)
	or(&t.PreviewStartWait, d.PreviewStartWait)
	or(&t.PreviewSweep, d.PreviewSweep)
	return t
}

// Deployer runs releases on the site's container. Each function is set by
// the server from the registries and containers modules.
type Deployer struct {
	// RemoteDigest reports the digest a registry serves for an image tag.
	RemoteDigest func(ctx context.Context, environmentID, image string) (string, error)
	// Redeploy replaces a container with its configuration and another
	// image, returning the stopped backup and the image it ran before.
	Redeploy func(ctx context.Context, environmentID, name, image string, out io.Writer) (backup, previous string, err error)
	// WaitRunning waits until a container runs and passes its health check.
	WaitRunning func(ctx context.Context, environmentID, name string, timeout time.Duration) error
	// Remove removes a stopped container, keeping its volumes.
	Remove func(ctx context.Context, environmentID, name string) error
	// Compose reports the Compose project and service a container belongs
	// to; both are empty for a standalone container.
	Compose func(ctx context.Context, environmentID, name string) (project, service string, err error)
	// RedeployService runs a Compose service, whose container is name, with
	// another image: pulled unless it is an image ID, tagged as the image
	// reference the service's definition names, then deployed from the
	// project's saved stack. It returns the image ID the service ran before.
	RedeployService func(ctx context.Context, environmentID, project, service, name, image string, out io.Writer) (previous string, err error)
	// HTTP fetches the site's address after a release runs; nil uses a
	// client with a 10-second timeout.
	HTTP *http.Client
}

// checkURL is the address a release is checked at: the site's check
// address, or its first domain over HTTPS; "" without either.
func checkURL(s Site) string {
	if s.CheckURL != "" {
		return s.CheckURL
	}
	if len(s.Domains) > 0 {
		return "https://" + s.Domains[0] + "/"
	}
	return ""
}

// checkSite fetches the site's address until it answers with a status
// below 400, for up to the health wait.
func (m *Module) checkSite(ctx context.Context, s Site, out io.Writer) error {
	target := checkURL(s)
	if target == "" {
		fmt.Fprintln(out, "The site has no domain or check address, so it was not checked over HTTP.")
		return nil
	}
	fmt.Fprintf(out, "Checking %s.\n", target)
	deadline := time.Now().Add(m.timings().HealthWait)
	for {
		// Each attempt gets its own guarded client (tests set their own).
		client, guard := m.Deployer.HTTP, (*siteGuard)(nil)
		if client == nil {
			client, guard = guardedSiteClient()
		}
		req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
		if err != nil {
			return fmt.Errorf("%s is not a valid address", target)
		}
		req.Header.Set("User-Agent", "WeManageIt site check")
		res, err := client.Do(req)
		if err == nil {
			// Only the status is used; the body is never kept or shown.
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
			res.Body.Close()
			if res.StatusCode < 400 {
				fmt.Fprintf(out, "%s answered %d.\n", target, res.StatusCode)
				return nil
			}
			err = fmt.Errorf("%s answered %d", target, res.StatusCode)
		} else {
			err = fmt.Errorf("%s did not answer (%s)", target, siteCheckError(err, guard))
		}
		if guard != nil && guard.lastErr != nil {
			// A refused address does not change by waiting.
			return err
		}
		if !time.Now().Before(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(min(2*time.Second, time.Until(deadline))):
		}
	}
}

// siteCheckError says why a site check failed without the addresses it
// resolved to or other network details, since site members read release
// logs.
func siteCheckError(err error, guard *siteGuard) string {
	var ne net.Error
	switch {
	case guard != nil && guard.lastErr != nil:
		return guard.lastErr.Error()
	case errors.As(err, &ne) && ne.Timeout():
		return "it timed out"
	case strings.Contains(err.Error(), "redirect"):
		return "too many redirects, or a redirect away from http"
	case strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "tls:"):
		return "its HTTPS certificate was not accepted"
	case strings.Contains(err.Error(), "no such host"):
		return "its name does not resolve"
	default:
		return "the connection failed"
	}
}

// shortImage shortens an image ID for messages; references are unchanged.
func shortImage(image string) string {
	if id, ok := strings.CutPrefix(image, "sha256:"); ok && len(id) > 12 {
		return id[:12]
	}
	return image
}

// tags are the image tags CI may push for a commit: GitLab's short SHA
// (8), Git's (7) and the full SHA.
func tags(commit string) []string {
	out := []string{}
	for _, n := range []int{8, 7, len(commit)} {
		if n <= len(commit) {
			tag := commit[:n]
			dup := false
			for _, t := range out {
				dup = dup || t == tag
			}
			if !dup {
				out = append(out, tag)
			}
		}
	}
	return out
}

// dbLog appends a release's log as it goes, so members can follow it.
type dbLog struct {
	m       *Module
	release string
}

func (l dbLog) Write(p []byte) (int, error) {
	_, err := l.m.DB.Exec(context.Background(), `UPDATE website_releases SET log=left(log || $2, 65536),updated_at=now() WHERE id=$1`, l.release, string(p))
	return len(p), err
}

func (m *Module) setRelease(release, state, image, digest, msg string) {
	_, _ = m.DB.Exec(context.Background(), `UPDATE website_releases SET state=$2,image=CASE WHEN $3='' THEN image ELSE $3 END,digest=CASE WHEN $4='' THEN digest ELSE $4 END,
 error=$5,updated_at=now(),deployed_at=CASE WHEN $2='live' THEN now() ELSE deployed_at END WHERE id=$1`, release, state, image, digest, msg)
}

// deploying reports whether a release can be deployed now: the site has
// a deployment target and no other release of the site is deploying.
func (m *Module) canDeploy(s Site) bool {
	return m.Deployer.RemoteDigest != nil && m.Deployer.Redeploy != nil && s.EnvironmentID != "" && s.Container != "" && s.Image != ""
}

// startDeploy runs a release's deployment in the background.
func (m *Module) startDeploy(release string) {
	m.running.Add(1)
	go func() {
		defer m.running.Done()
		ctx, cancel := context.WithTimeout(context.Background(), m.timings().ImageWait+10*time.Minute)
		defer cancel()
		m.deploy(ctx, release)
	}()
}

// deploy waits for the release's image, redeploys the site's container
// with it and checks that it runs. An unhealthy container is replaced by
// the image that ran before.
func (m *Module) deploy(ctx context.Context, release string) {
	var siteID, commit string
	if err := m.DB.QueryRow(ctx, `SELECT site_id,commit FROM website_releases WHERE id=$1`, release).Scan(&siteID, &commit); err != nil {
		return
	}
	out := dbLog{m, release}
	fail := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		fmt.Fprintln(out, msg)
		m.setRelease(release, ReleaseFailed, "", "", msg)
	}
	s, err := m.Get(ctx, siteID)
	if err != nil {
		fail("The site was disconnected before deploying.")
		return
	}
	if !m.canDeploy(s) {
		fail("The site has no container and image to deploy to; set them in its connection.")
		return
	}
	m.setRelease(release, ReleaseWaiting, "", "", "")
	fmt.Fprintf(out, "Waiting for %s tagged with commit %s.\n", s.Image, commit[:min(8, len(commit))])
	var image, digest string
	deadline := time.Now().Add(m.timings().ImageWait)
	for image == "" {
		var lastErr error
		for _, tag := range tags(commit) {
			ref := s.Image + ":" + tag
			d, err := m.Deployer.RemoteDigest(ctx, s.EnvironmentID, ref)
			if err == nil {
				image, digest = ref, d
				break
			}
			lastErr = err
		}
		if image != "" {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			fail("No image for commit %s appeared in %s within %s (last answer: %v). Check the CI pipeline, then deploy the release again.", commit[:min(8, len(commit))], s.Image, m.timings().ImageWait, lastErr)
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(m.timings().ImagePoll):
		}
	}
	fmt.Fprintf(out, "Found %s (%s).\n", image, digest)
	m.setRelease(release, ReleaseDeploying, image, digest, "")
	project, service := "", ""
	if m.Deployer.Compose != nil {
		if project, service, err = m.Deployer.Compose(ctx, s.EnvironmentID, s.Container); err != nil {
			fail("Could not inspect %s: %v. Nothing was changed.", s.Container, err)
			return
		}
	}
	var backup, previous string
	var restore func(context.Context) error
	if project != "" {
		if m.Deployer.RedeployService == nil {
			fail("%s is service %s of Compose project %s, and Compose services cannot be deployed here.", s.Container, service, project)
			return
		}
		fmt.Fprintf(out, "%s is service %s of Compose project %s.\n", s.Container, service, project)
		if previous, err = m.Deployer.RedeployService(ctx, s.EnvironmentID, project, service, s.Container, image, out); err != nil {
			if previous == "" {
				fail("Deploying %s to service %s of %s did not start: %v. Nothing was changed.", image, service, project, err)
				return
			}
			fail("Deploying %s to service %s of %s did not complete: %v. Check the service; the image it ran before is %s.", image, service, project, err, shortImage(previous))
			return
		}
		restore = func(ctx context.Context) error {
			_, err := m.Deployer.RedeployService(ctx, s.EnvironmentID, project, service, s.Container, previous, out)
			return err
		}
	} else {
		if backup, previous, err = m.Deployer.Redeploy(ctx, s.EnvironmentID, s.Container, image, out); err != nil {
			fail("Deploying %s to %s did not complete: %v. The container's previous version was kept.", image, s.Container, err)
			return
		}
		restore = func(ctx context.Context) error {
			_, _, err := m.Deployer.Redeploy(ctx, s.EnvironmentID, s.Container, previous, out)
			return err
		}
	}
	// The new version must run, pass its health check and answer over HTTP.
	err = nil
	if m.Deployer.WaitRunning != nil {
		err = m.Deployer.WaitRunning(ctx, s.EnvironmentID, s.Container, m.timings().HealthWait)
	}
	if err == nil {
		err = m.checkSite(ctx, s, out)
	}
	if err != nil {
		was := shortImage(previous)
		fmt.Fprintf(out, "%v. Going back to %s.\n", err, was)
		if rollback := restore(context.WithoutCancel(ctx)); rollback != nil {
			kept := "the release before is kept as " + backup
			if backup == "" {
				kept = "its previous image is " + was
			}
			fail("The new version failed its checks (%v) and going back to %s failed too (%v). The container needs attention; %s.", err, was, rollback, kept)
			return
		}
		fail("The new version failed its checks (%v); %s runs again. The commit stays on the branch.", err, was)
		return
	}
	if m.Deployer.Remove != nil && backup != "" {
		if err := m.Deployer.Remove(ctx, s.EnvironmentID, backup); err != nil {
			fmt.Fprintf(out, "The previous container is kept as %s: %v.\n", backup, err)
		}
	}
	fmt.Fprintf(out, "%s runs %s.\n", s.Container, image)
	_, _ = m.DB.Exec(ctx, `UPDATE website_releases SET state='replaced',updated_at=now() WHERE site_id=$1 AND state='live' AND id<>$2`, s.ID, release)
	m.setRelease(release, ReleaseLive, image, digest, "")
}

// Start resumes releases waiting for their image. Releases interrupted
// while their container was being replaced are reported for checking:
// repeating a half-done replacement could act on the wrong container.
func (m *Module) Start(ctx context.Context) error {
	if _, err := m.DB.Exec(ctx, `UPDATE website_releases SET state='failed',updated_at=now(),
 error='WeManageIt stopped while deploying this release. Check the site''s container before deploying it again.' WHERE state='deploying'`); err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT id FROM website_releases WHERE state='waiting'`)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		m.startDeploy(id)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return m.startPreviews(ctx)
}

// redeploy deploys a committed release again: to retry a failed
// deployment, or to go back to an earlier release.
func (m *Module) redeploy(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RolePublisher)
	if !ok {
		return
	}
	if !m.canDeploy(s) {
		platform.Error(w, 409, "Set the site's server, container and image in its connection first")
		return
	}
	id := r.PathValue("release")
	tag, err := m.DB.Exec(r.Context(), `UPDATE website_releases SET state='waiting',error='',log=log || $3,updated_at=now()
 WHERE id::text=$1 AND site_id=$2 AND commit<>'' AND state IN ('committed','failed','live','replaced')
 AND NOT EXISTS(SELECT 1 FROM website_releases o WHERE o.site_id=$2 AND o.state IN ('publishing','waiting','deploying'))`,
		id, s.ID, "\nDeploying again, requested by "+platform.CurrentUser(r).Username+".\n")
	if err != nil {
		platform.Error(w, 500, "Could not deploy the release")
		return
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM website_releases WHERE id::text=$1 AND site_id=$2 AND commit<>'')`, id, s.ID).Scan(&exists)
		if !exists {
			platform.Error(w, 404, "Release not found")
		} else {
			platform.Error(w, 409, "Another release of this site is being published or deployed")
		}
		return
	}
	platform.Audit(m.DB, r, "website.deploy", s.Name, "started")
	m.startDeploy(id)
	platform.JSON(w, 202, map[string]string{"release": id})
}
