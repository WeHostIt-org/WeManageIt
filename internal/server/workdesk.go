package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/docs"
	"wemanageit/internal/modules/work"
)

// deskAccounts makes the service desk's customer accounts through auth.
type deskAccounts struct {
	db *pgxpool.Pool
	a  *auth.Module
}

func (d deskAccounts) CreateCustomer(ctx context.Context, username, displayName, email string) (string, error) {
	var id string
	err := pgx.BeginFunc(ctx, d.db, func(tx pgx.Tx) error {
		var err error
		id, err = d.a.CreateCustomerAccount(ctx, tx, auth.ShareAccount{Username: username, DisplayName: displayName, Email: email})
		return err
	})
	return id, err
}

func (d deskAccounts) SendSetup(ctx context.Context, userID, ip, portal string) error {
	return d.a.SendCustomerSetup(ctx, userID, ip, portal)
}

// deskKnowledge reads public Docs spaces for the portal.
type deskKnowledge struct{ d *docs.Module }

func (k deskKnowledge) Space(ctx context.Context, ref string) (string, bool, error) {
	return k.d.KnowledgeSpace(ctx, ref)
}

func (k deskKnowledge) Search(ctx context.Context, spaceID, q string, limit int) ([]work.Article, error) {
	list, err := k.d.KnowledgeSearch(ctx, spaceID, q, limit)
	out := make([]work.Article, 0, len(list))
	for _, a := range list {
		out = append(out, work.Article{ID: a.ID, Title: a.Title, Excerpt: a.Excerpt, UpdatedAt: a.UpdatedAt})
	}
	return out, err
}

func (k deskKnowledge) Article(ctx context.Context, spaceID, pageID string) (work.Article, error) {
	a, err := k.d.KnowledgeArticle(ctx, spaceID, pageID)
	return work.Article{ID: a.ID, Title: a.Title, Excerpt: a.Excerpt, Body: a.Body, UpdatedAt: a.UpdatedAt}, err
}

func (k deskKnowledge) Draft(ctx context.Context, r *http.Request, spaceID, title, body string) (string, error) {
	id, err := k.d.KnowledgeDraft(ctx, r, spaceID, title, body)
	if err != nil {
		if msg, ok := docs.Refusal(err); ok {
			return "", errors.New(msg)
		}
		return "", errors.New("Docs could not save the draft")
	}
	return id, nil
}

// portalSessionOnly lets only signed-in browser sessions reach the support
// portal's API: API keys, access tokens and every other credential sent in
// an Authorization header are refused, whoever they belong to, so the
// portal's customer-facing actions (requests, replies as the reporter,
// ratings) are never scripted with staff credentials outside the API's
// own catalogued routes.
func portalSessionOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"The support portal takes a signed-in session, not an API key or token"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// workFeedTokens gives Work the Change Calendar's feed tokens: one secret
// calendar address serves both feeds.
type workFeedTokens struct{ c *changes.Module }

func (f workFeedTokens) Active(ctx context.Context, userID string) (bool, error) {
	return f.c.FeedTokenActive(ctx, userID)
}

func (f workFeedTokens) Make(ctx context.Context, r *http.Request) (string, error) {
	return f.c.MakeFeedToken(ctx, r)
}
