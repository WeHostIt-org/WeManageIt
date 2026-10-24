package compliance

import (
	"context"
	"encoding/json"

	"wemanageit/internal/modules/jobs"
)

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
func jsonMarshal(v any) ([]byte, error)   { return json.Marshal(v) }
func jobsCurrent(ctx context.Context) string {
	return jobs.Current(ctx)
}
