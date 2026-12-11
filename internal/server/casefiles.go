package server

import (
	"context"
	"io"

	"wemanageit/internal/modules/flows"
)

// caseFiles keeps security Cases' uploads in the binary data store
// (encrypted, on Core's disk or in the S3 repository Flows use).
type caseFiles struct{ flows *flows.Module }

func (c caseFiles) Put(ctx context.Context, body io.Reader, name, mime string) (string, int64, error) {
	ref, err := c.flows.PutEvidence(ctx, body, name, mime)
	return ref.ID, ref.Size, err
}

func (c caseFiles) Open(ctx context.Context, id string) (io.ReadCloser, error) {
	return c.flows.OpenEvidence(ctx, id)
}

func (c caseFiles) Forget(ctx context.Context, id string) error {
	return c.flows.ForgetEvidence(ctx, id)
}
