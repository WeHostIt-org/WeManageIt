//go:build !probe_lean

package probe

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func init() {
	Register("mongodb", checkMongoDB)
	RegisterValidator("mongodb", func(s *Spec) error {
		if err := need("connection string", s.DatabaseConnectionString); err != nil {
			return err
		}
		if _, err := mongoDatabase(s.DatabaseConnectionString); err != nil {
			return err
		}
		if _, err := mongoCommand(s); err != nil {
			return err
		}
		return nil
	})
}

// mongoCommand is the command document to run: the query as extended JSON,
// or {"ping": 1}.
func mongoCommand(s *Spec) (bson.D, error) {
	q := strings.TrimSpace(s.DatabaseQuery)
	if q == "" {
		return bson.D{{Key: "ping", Value: 1}}, nil
	}
	var cmd bson.D
	if err := bson.UnmarshalExtJSON([]byte(q), false, &cmd); err != nil {
		return nil, fmt.Errorf("the query is not a JSON command document: %v", err)
	}
	if len(cmd) == 0 {
		return nil, errors.New("the query is an empty command document")
	}
	return cmd, nil
}

func checkMongoDB(ctx context.Context, s *Spec, env *Env) Result {
	db, err := mongoDatabase(s.DatabaseConnectionString)
	if err != nil {
		return fail("%v", err)
	}
	cmd, err := mongoCommand(s)
	if err != nil {
		return fail("%v", err)
	}
	opts := options.Client().ApplyURI(s.DatabaseConnectionString).
		SetDialer(envDialer{s, env}).
		SetMaxPoolSize(1)
	if d, has := ctx.Deadline(); has {
		t := time.Until(d)
		opts.SetServerSelectionTimeout(t).SetConnectTimeout(t)
	}
	client, err := mongo.Connect(opts)
	if err != nil {
		return dbFail(s, err)
	}
	defer client.Disconnect(context.Background())
	if db == "" {
		db = "admin"
	}
	raw, err := client.Database(db).RunCommand(ctx, cmd).Raw()
	if err != nil {
		return dbFail(s, err)
	}
	text, err := bson.MarshalExtJSON(raw, false, false)
	if err != nil {
		return fail("decoding the result: %v", err)
	}
	if strings.TrimSpace(s.JSONQuery) == "" {
		return ok("command succeeded")
	}
	r := jsonQueryResult(ctx, s.JSONQuery, s.JSONOperator, s.ExpectedValue, text)
	r.NoRetry = !r.Up && s.RetryOnlyOnStatusCodeFailure
	return r
}

// mongoDatabase is the database named in a mongodb:// or mongodb+srv://
// URI. It does not resolve SRV records; the driver does when connecting.
func mongoDatabase(cs string) (string, error) {
	cs = strings.TrimSpace(cs)
	rest, found := strings.CutPrefix(cs, "mongodb://")
	if !found {
		rest, found = strings.CutPrefix(cs, "mongodb+srv://")
	}
	if !found {
		return "", errors.New("connection string must start with mongodb:// or mongodb+srv://")
	}
	rest, _, _ = strings.Cut(rest, "?")
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		rest = rest[at+1:]
	}
	hosts, db, _ := strings.Cut(rest, "/")
	if hosts == "" {
		return "", errors.New("connection string has no host")
	}
	if u, err := url.PathUnescape(db); err == nil {
		db = u
	}
	return db, nil
}
