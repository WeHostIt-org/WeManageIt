package server

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/auth"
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
