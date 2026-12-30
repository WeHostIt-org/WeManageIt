package containers

import (
	"context"
	"errors"
	"strings"
	"wemanageit/internal/modules/jobs"
)

func (m *Module) PrepareProcedurePull(ctx context.Context, id, image string) (jobs.Prepared, error) {
	if image == "" || len(image) > 512 || strings.ContainsAny(image, " \r\n\t") {
		return jobs.Prepared{}, errors.New("Provide a valid image reference")
	}
	e, c, err := m.Environments.Get(ctx, id)
	if err != nil {
		return jobs.Prepared{}, errors.New("Environment unavailable")
	}
	return jobs.Prepare("image.pull", "image:"+strings.TrimRight(e.Endpoint, "/")+":"+image, image+" · "+e.Name, imageExecution{Image: image, Environment: e, TLS: c})
}
