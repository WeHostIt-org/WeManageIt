package backuppolicies

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"wemanageit/internal/modules/flows"
	"wemanageit/internal/s3"
)

// Flows keep binary data in an S3 repository's bucket, under a prefix of
// their own beside the restic data. They use the repository's endpoint,
// bucket and access keys as saved, Shared Values included, so rotating the
// repository's keys rotates them for Flows too.

// BinaryS3Repositories lists the repositories of kind S3, for Flows binary data.
func (m *Module) BinaryS3Repositories(ctx context.Context) ([]flows.S3Repository, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,config FROM backup_repositories WHERE kind='s3' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []flows.S3Repository{}
	for rows.Next() {
		var r flows.S3Repository
		var raw []byte
		if rows.Scan(&r.ID, &r.Name, &raw) != nil {
			continue
		}
		var c map[string]any
		_ = json.Unmarshal(raw, &c)
		r.Provider, r.Bucket = str(c, "provider"), str(c, "bucket")
		out = append(out, r)
	}
	return out, rows.Err()
}

// BinaryS3Client connects to an S3 repository's bucket, and returns the
// repository's own prefix.
func (m *Module) BinaryS3Client(ctx context.Context, id string) (*s3.Client, string, error) {
	var kind, sealed string
	var name string
	var raw, sharedRaw []byte
	if m.DB.QueryRow(ctx, `SELECT name,kind,config,env,shared_env FROM backup_repositories WHERE id::text=$1`, id).Scan(&name, &kind, &raw, &sealed, &sharedRaw) != nil {
		return nil, "", errors.New("the Backup Repository was not found")
	}
	if kind != "s3" {
		return nil, "", errors.New("the Backup Repository is not of kind S3")
	}
	var c map[string]any
	_ = json.Unmarshal(raw, &c)
	d, err := resolveDestination(kind, c, "")
	if err != nil {
		return nil, "", err
	}
	saved, err := m.openEnv(sealed)
	if err != nil {
		return nil, "", err
	}
	shared := map[string]string{}
	_ = json.Unmarshal(sharedRaw, &shared)
	values, err := m.resolveShared(toRepository(ctx, id, name, kind, c, ""), saved, shared)
	if err != nil {
		return nil, "", err
	}
	env, _ := d.prepare(values)
	if env["AWS_ACCESS_KEY_ID"] == "" || env["AWS_SECRET_ACCESS_KEY"] == "" {
		return nil, "", errors.New("the Backup Repository has no access keys")
	}
	// d.url is s3:<host or scheme://host>/<bucket>[/<prefix>].
	rest := strings.TrimPrefix(d.url, "s3:")
	scheme := "https://"
	if i := strings.Index(rest, "://"); i >= 0 {
		scheme, rest = rest[:i+3], rest[i+3:]
	}
	host, path, _ := strings.Cut(rest, "/")
	bucket, prefix, _ := strings.Cut(path, "/")
	endpoint := scheme + host
	if _, err := url.Parse(endpoint); err != nil {
		return nil, "", errors.New("the Backup Repository's endpoint is not valid")
	}
	region := env["AWS_DEFAULT_REGION"]
	if region == "" {
		region = "us-east-1"
	}
	provider := str(c, "provider")
	return &s3.Client{Endpoint: endpoint, Region: region, Bucket: bucket, AccessKey: env["AWS_ACCESS_KEY_ID"], SecretKey: env["AWS_SECRET_ACCESS_KEY"],
		PathStyle: provider != "aws"}, prefix, nil
}
