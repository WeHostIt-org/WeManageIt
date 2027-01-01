package business

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// ActivityKinds are what someone can write on a company's timeline.
var ActivityKinds = []string{"call", "meeting", "email", "note"}

// ActivityInput is one call, meeting, email or note.
type ActivityInput struct {
	// Kind is call, meeting, email or note.
	Kind      string `json:"kind"`
	ContactID string `json:"contactId"`
	Body      string `json:"body"`
	// At is when it happened; now when left out.
	At       *time.Time `json:"at"`
	Revision int        `json:"revision"`
}

// Activity is an entry of a company's timeline.
type Activity struct {
	ID        string    `json:"id"`
	CompanyID string    `json:"companyId"`
	Kind      string    `json:"kind"`
	ContactID string    `json:"contactId"`
	Contact   string    `json:"contact"`
	Body      string    `json:"body"`
	At        time.Time `json:"at"`
	By        string    `json:"by"`
	Revision  int       `json:"revision"`
}

// ActivityList is a page of a company's timeline, newest first.
type ActivityList struct {
	Activities []Activity `json:"activities"`
	Total      int        `json:"total"`
}

const activitySelect = `SELECT a.id::text,a.company_id::text,a.kind,COALESCE(a.contact_id::text,''),COALESCE(k.name,''),a.body,a.happened_at,a.created_by,a.revision
 FROM business_activities a LEFT JOIN business_contacts k ON k.id=a.contact_id WHERE a.tenant_id=$1`

func activityByID(ctx context.Context, q querier, id string) (Activity, error) {
	rows, err := q.Query(ctx, activitySelect+` AND a.id::text=$2`, owner(ctx), id)
	if err != nil {
		return Activity{}, err
	}
	a, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Activity])
	if err == pgx.ErrNoRows {
		err = &refusal{404, "This entry was deleted"}
	}
	return a, err
}

func (m *Module) listActivities(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	c, err := companyByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	limit, err := number(r, "limit", 50, 1, 500)
	if err != nil {
		return nil, err
	}
	out := ActivityList{Activities: []Activity{}}
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM business_activities WHERE tenant_id=$1 AND company_id=$2`, owner(ctx), c.ID).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, activitySelect+` AND a.company_id=$2 ORDER BY a.happened_at DESC,a.id LIMIT $3`, owner(ctx), c.ID, limit)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Activity])
	if list != nil {
		out.Activities = list
	}
	return out, err
}

func (m *Module) saveActivity(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ActivityInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if in.Kind == "" {
		in.Kind = "note"
	}
	if !slices.Contains(ActivityKinds, in.Kind) {
		return nil, bad("kind is call, meeting, email or note")
	}
	var err error
	if in.Body, err = block("The text", in.Body, 10_000); err != nil {
		return nil, err
	}
	if in.Body == "" {
		return nil, bad("Write what happened")
	}
	at := m.now()
	if in.At != nil {
		at = *in.At
		if at.Year() < 1900 || at.After(m.now().Add(24*time.Hour)) {
			return nil, bad("Choose a time that has passed")
		}
	}
	ctx, id := r.Context(), r.PathValue("activity")
	var out Activity
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		company, action := r.PathValue("id"), "business.activity.create"
		if id != "" {
			before, err := activityByID(ctx, tx, id)
			if err != nil {
				return err
			}
			if before.Revision != in.Revision {
				return errChanged
			}
			if in.At == nil {
				at = before.At
			}
			company, action = before.CompanyID, "business.activity.update"
		}
		c, err := companyByID(ctx, tx, company)
		if err != nil {
			return err
		}
		if in.ContactID != "" {
			var there bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_contacts WHERE tenant_id=$1 AND company_id=$2 AND id::text=$3)`, owner(ctx), c.ID, in.ContactID).Scan(&there); err != nil {
				return err
			}
			if !there {
				return bad("The contact is not at %s", c.Name)
			}
		}
		if id == "" {
			id = platform.ID()
			_, err = tx.Exec(ctx, `INSERT INTO business_activities(tenant_id,id,company_id,kind,contact_id,body,happened_at,created_by,updated_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$8)`,
				owner(ctx), id, c.ID, in.Kind, in.ContactID, in.Body, at, who(r))
		} else {
			tag, e := tx.Exec(ctx, `UPDATE business_activities SET kind=$4,contact_id=NULLIF($5,'')::uuid,body=$6,happened_at=$7,updated_by=$8,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND revision=$3`,
				owner(ctx), id, in.Revision, in.Kind, in.ContactID, in.Body, at, who(r))
			if err = e; err == nil && tag.RowsAffected() == 0 {
				err = errChanged
			}
		}
		if err != nil {
			return err
		}
		if out, err = activityByID(ctx, tx, id); err != nil {
			return err
		}
		// What was said stays out of the audit trail, which more people read.
		return audit(ctx, tx, r, action, c.Name+"/"+out.Kind, nil, nil)
	})
	return out, err
}

func (m *Module) deleteActivity(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		a, err := activityByID(ctx, tx, r.PathValue("activity"))
		if err != nil {
			return err
		}
		c, err := companyByID(ctx, tx, a.CompanyID)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_activities WHERE tenant_id=$1 AND id=$2`, owner(ctx), a.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.activity.delete", c.Name+"/"+a.Kind, nil, nil)
	})
}
