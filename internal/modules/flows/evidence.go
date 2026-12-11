package flows

import (
	"context"
	"errors"
	"io"
)

// EvidenceOwner is the owner other modules' files are kept under in the
// binary data store (Security cases' uploads). No workspace has this ID,
// so no Flow, run or workspace listing ever reaches these files, and the
// hourly sweep leaves them: their module removes them with ForgetEvidence.
const EvidenceOwner = "00000000-0000-4000-8000-00000000ca5e"

// PutEvidence stores a file in the binary data store (encrypted, on Core's
// disk or in the S3 repository Flows use), within the store's file limit.
// The caller limits the size it accepts first.
func (m *Module) PutEvidence(ctx context.Context, body io.Reader, name, mime string) (BinaryRef, error) {
	return m.writeBinary(ctx, EvidenceOwner, "", nil, body, name, mime)
}

// OpenEvidence opens a file PutEvidence stored.
func (m *Module) OpenEvidence(ctx context.Context, id string) (io.ReadCloser, error) {
	f, err := m.binaryFile(ctx, id, EvidenceOwner)
	if err != nil {
		return nil, err
	}
	return m.openBinary(ctx, f)
}

// ForgetEvidence removes a file PutEvidence stored; the sweep removes its
// bytes once no file uses them.
func (m *Module) ForgetEvidence(ctx context.Context, id string) error {
	if m.DB == nil {
		return errors.New("the binary data store is not available")
	}
	_, err := m.DB.Exec(ctx, `DELETE FROM flow_binary_files WHERE id::text=$1 AND workspace_id=$2::uuid`, id, EvidenceOwner)
	return err
}
