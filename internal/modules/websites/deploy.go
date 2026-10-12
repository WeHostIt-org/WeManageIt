package websites

import (
	"context"
	"fmt"
	"io"
	"net/http"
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

var (
	// imageWait bounds how long a release waits for CI's image.
	imageWait = 45 * time.Minute
	// imagePoll is how often the registry is asked for it.
	imagePoll = 15 * time.Second
	// healthWait bounds how long a new container has to become healthy.
	healthWait = 90 * time.Second
)

// SetTimings changes how long releases wait for images and health, and how
// often they poll; tests shorten them.
func SetTimings(wait, poll, health time.Duration) {
	imageWait, imagePoll, healthWait = wait, poll, health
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
		ctx, cancel := context.WithTimeout(context.Background(), imageWait+10*time.Minute)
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
	deadline := time.Now().Add(imageWait)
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
			fail("No image for commit %s appeared in %s within %s (last answer: %v). Check the CI pipeline, then deploy the release again.", commit[:min(8, len(commit))], s.Image, imageWait, lastErr)
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(imagePoll):
		}
	}
	fmt.Fprintf(out, "Found %s (%s).\n", image, digest)
	m.setRelease(release, ReleaseDeploying, image, digest, "")
	backup, previous, err := m.Deployer.Redeploy(ctx, s.EnvironmentID, s.Container, image, out)
	if err != nil {
		fail("Deploying %s to %s did not complete: %v. The container's previous version was kept.", image, s.Container, err)
		return
	}
	if m.Deployer.WaitRunning != nil {
		if err = m.Deployer.WaitRunning(ctx, s.EnvironmentID, s.Container, healthWait); err != nil {
			fmt.Fprintf(out, "%v. Going back to %s.\n", err, previous)
			if _, _, rollback := m.Deployer.Redeploy(context.WithoutCancel(ctx), s.EnvironmentID, s.Container, previous, out); rollback != nil {
				fail("The new version did not run (%v) and going back to %s failed too (%v). The container needs attention; the release before is kept as %s.", err, previous, rollback, backup)
				return
			}
			fail("The new version did not run (%v); %s runs again. The commit stays on the branch.", err, previous)
			return
		}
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
	return rows.Err()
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
