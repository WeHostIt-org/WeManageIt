package backuppolicies

import (
	"context"
	"errors"
	"strings"

	"wemanageit/internal/s3"
)

// The Flows Object Storage node can use an S3 backup repository's bucket
// with the repository's keys. Flows checks that the run's user may use
// backup repositories before it asks for one here.

// S3Repository is an enabled S3 backup repository, by name.
type S3Repository struct {
	ID   string
	Name string
}

// S3Repositories lists the enabled S3 backup repositories.
func (m *Module) S3Repositories(ctx context.Context) ([]S3Repository, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM backup_repositories WHERE kind='s3' AND enabled ORDER BY name`)
	if err != nil {
		return nil, errors.New("Could not load backup repositories")
	}
	defer rows.Close()
	out := []S3Repository{}
	for rows.Next() {
		var r S3Repository
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, errors.New("Could not load backup repositories")
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// S3Client opens an enabled S3 backup repository, by ID or name, as a
// client for its bucket, with the keys from its write-only or shared
// variables. Its prefix is returned so callers can show where restic keeps
// its data; the client itself reaches the whole bucket.
func (m *Module) S3Client(ctx context.Context, ref string) (*s3.Client, S3Repository, string, error) {
	var repo S3Repository
	var config map[string]any
	var env string
	var shared map[string]string
	err := m.DB.QueryRow(ctx, `SELECT id::text,name,config,env,shared_env FROM backup_repositories WHERE kind='s3' AND enabled AND (id::text=$1 OR name=$1)`, ref).
		Scan(&repo.ID, &repo.Name, &config, &env, &shared)
	if err != nil {
		return nil, repo, "", errors.New("No enabled S3 backup repository " + ref)
	}
	if _, err := resolveDestination("s3", config, ""); err != nil {
		return nil, repo, "", err
	}
	values, err := m.openEnv(env)
	if err != nil {
		return nil, repo, "", err
	}
	if values, err = m.resolveShared(toRepository(ctx, repo.ID, repo.Name, "s3", config, ""), values, shared); err != nil {
		return nil, repo, "", err
	}
	provider := str(config, "provider")
	endpoint := str(config, "endpoint")
	region := str(config, "region")
	switch {
	case region == "" && provider == "r2":
		region = "auto"
	case region == "":
		region = "us-east-1"
	}
	if endpoint == "" {
		endpoint = s3Providers[provider]
		if provider == "aws" && region != "us-east-1" {
			endpoint = "s3." + region + ".amazonaws.com"
		}
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	access, secret := values["AWS_ACCESS_KEY_ID"], values["AWS_SECRET_ACCESS_KEY"]
	if access == "" || secret == "" {
		return nil, repo, "", errors.New("Backup repository " + repo.Name + " has no access key")
	}
	c := &s3.Client{Endpoint: endpoint, Region: region, Bucket: str(config, "bucket"), AccessKey: access, SecretKey: secret,
		// Self-hosted and most compatible services address buckets in the
		// path; Amazon S3 by host name.
		PathStyle: provider != "aws"}
	return c, repo, strings.Trim(str(config, "prefix"), "/"), nil
}
