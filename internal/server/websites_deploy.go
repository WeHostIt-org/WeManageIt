package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
)

// composeRedeploy deploys a website release to a Compose service: the
// release image is pulled and tagged as the reference the service's
// definition names, then the service alone is deployed from its saved stack
// without pulling, so Compose recreates it with that image. Going back
// passes the previous image ID, which is tagged the same way.
func composeRedeploy(c *containers.Module, s *stacks.Module, queue *jobs.Module) func(ctx context.Context, environmentID, project, service, name, image string, out io.Writer) (string, error) {
	return func(ctx context.Context, environmentID, project, service, name, image string, out io.Writer) (string, error) {
		id, err := s.Lookup(ctx, environmentID, project)
		if err != nil {
			return "", err
		}
		if id == "" {
			return "", fmt.Errorf("the Compose project %s is not saved in WeManageIt; save it under Stacks first", project)
		}
		states, err := c.States(ctx, environmentID, []string{name})
		if err != nil {
			return "", err
		}
		if len(states) != 1 || states[0].Health == "missing" {
			return "", fmt.Errorf("%s was not found", name)
		}
		reference, previous := states[0].Image, states[0].ImageID
		if reference == "" || strings.Contains(reference, "@") || strings.HasPrefix(reference, "sha256:") {
			return "", errors.New("the service names its image by digest or ID; name it by tag in the Compose file so releases can replace it")
		}
		p, err := s.PrepareRedeploy(ctx, id, []string{service})
		if err != nil {
			return "", err
		}
		if !strings.HasPrefix(image, "sha256:") {
			if err = c.Pull(ctx, environmentID, image, out); err != nil {
				return "", err
			}
		}
		fmt.Fprintf(out, "Tagging %s as %s, the image service %s names.\n", image, reference, service)
		if err = c.TagImage(ctx, environmentID, image, reference); err != nil {
			return "", err
		}
		err = queue.RunNow(ctx, p, out)
		if err != nil && previous != "" && previous != image {
			// The reference names the image that ran before again, so the
			// service's next deploy does not pick up the failed release.
			if tagErr := c.TagImage(context.WithoutCancel(ctx), environmentID, previous, reference); tagErr != nil {
				fmt.Fprintf(out, "Could not tag the previous image as %s again: %v.\n", reference, tagErr)
			}
		}
		return previous, err
	}
}
