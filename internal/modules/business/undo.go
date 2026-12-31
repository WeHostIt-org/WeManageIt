package business

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
)

// undoFor is how long an import can be undone, and is remembered.
const undoFor = 14 * 24 * time.Hour

// Import is a file someone imported.
type Import struct {
	ID string `json:"id"`
	// Kind is company, contact or person.
	Kind     string     `json:"kind"`
	Name     string     `json:"name"`
	Created  int        `json:"created"`
	Updated  int        `json:"updated"`
	By       string     `json:"by"`
	At       time.Time  `json:"at"`
	UndoneAt *time.Time `json:"undoneAt"`
	// Undoable says it is recent enough, and was not undone.
	Undoable bool `json:"undoable"`
}

// ImportList is past imports, newest first.
type ImportList struct {
	Imports []Import `json:"imports"`
}

// UndoResult is what undoing an import does, or did.
type UndoResult struct {
	Import
	// Removed and Restored count what goes, and what goes back to how it
	// was.
	Removed  int `json:"removed"`
	Restored int `json:"restored"`
	// Kept are records someone has worked on since, which stay as they are.
	Kept []Ref `json:"kept"`
}

const importSelect = `SELECT id::text,kind,name,created,updated,created_by,created_at,undone_at,undone_at IS NULL AND created_at>$2 FROM business_imports WHERE tenant_id=$1`

// keepImport remembers what an import did, so that it can be undone.
func keepImport(ctx context.Context, tx pgx.Tx, by string, kind importer, name string, did ImportResult, order []string, was map[string]any) error {
	if len(order) == 0 {
		return nil
	}
	id := platform.ID()
	if _, err := tx.Exec(ctx, `INSERT INTO business_imports(tenant_id,id,kind,name,created,updated,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`, owner(ctx), id, kind.kind, name, did.Create, did.Update, by); err != nil {
		return err
	}
	batch := &pgx.Batch{}
	for _, record := range order {
		var before any
		if v := was[record]; v != nil {
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			before = string(b)
		}
		batch.Queue(`INSERT INTO business_import_rows(tenant_id,import_id,record_id,revision,before) SELECT $1,$2,id,revision,$4::text::jsonb FROM `+kind.table+` WHERE tenant_id=$1 AND id=$3`, owner(ctx), id, record, before)
	}
	// What can no longer be undone keeps no copy of anyone's details.
	batch.Queue(`DELETE FROM business_import_rows USING business_imports i WHERE i.id=import_id AND i.tenant_id=$1 AND i.created_at<now()-$2::interval`, owner(ctx), undoFor)
	return tx.SendBatch(ctx, batch).Close()
}

// mayImport says whether someone may see and undo imports of a kind.
func (m *Module) mayImport(r *http.Request, kind string) bool {
	if kind == "person" {
		return m.may(r, PeopleManage)
	}
	return m.may(r, CustomersManage)
}

func (m *Module) listImports(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, importSelect+` ORDER BY created_at DESC,id LIMIT 100`, owner(ctx), m.now().Add(-undoFor))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Import])
	out := ImportList{Imports: []Import{}}
	for _, x := range list {
		if m.mayImport(r, x.Kind) {
			out.Imports = append(out.Imports, x)
		}
	}
	return out, err
}

func (m *Module) readImport(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.undoing(r, false)
}

func (m *Module) undoImport(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.undoing(r, true)
}

// undoing undoes an import, or does so and takes it back, to say what
// undoing would do.
func (m *Module) undoing(r *http.Request, apply bool) (UndoResult, error) {
	ctx := r.Context()
	var out UndoResult
	looked := errors.New("only looking")
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := namesLock(ctx, tx); err != nil {
			return err
		}
		if err := treeLock(ctx, tx); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, importSelect+` AND id::text=$3 FOR UPDATE`, owner(ctx), m.now().Add(-undoFor), r.PathValue("import"))
		if err != nil {
			return err
		}
		x, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Import])
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !m.mayImport(r, x.Kind) {
			return &refusal{404, "Import not found"}
		}
		if err != nil {
			return err
		}
		out = UndoResult{Import: x, Kept: []Ref{}}
		if !x.Undoable {
			if x.UndoneAt != nil {
				return conflict("This import was undone already")
			}
			return conflict("An import can be undone for 14 days")
		}
		if err = m.undo(ctx, tx, who(r), &out); err != nil {
			return err
		}
		if !apply {
			return looked
		}
		if err = tx.QueryRow(ctx, `UPDATE business_imports SET undone_at=now(),undone_by=$3 WHERE tenant_id=$1 AND id=$2 RETURNING undone_at`, owner(ctx), x.ID, who(r)).Scan(&out.UndoneAt); err != nil {
			return err
		}
		out.Undoable = false
		if _, err = tx.Exec(ctx, `DELETE FROM business_import_rows WHERE tenant_id=$1 AND import_id=$2`, owner(ctx), x.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business."+x.Kind+".import_undo", x.Name, nil, map[string]int{"removed": out.Removed, "restored": out.Restored, "kept": len(out.Kept)})
	})
	if errors.Is(err, looked) {
		err = nil
	}
	return out, err
}

type importedRow struct {
	id       string
	revision int
	before   []byte
}

func (m *Module) undo(ctx context.Context, tx pgx.Tx, by string, out *UndoResult) error {
	kind := map[string]importer{"company": importCompanies, "contact": importContacts, "person": importPeople}[out.Kind]
	rows, err := tx.Query(ctx, `SELECT record_id::text,revision,before FROM business_import_rows WHERE tenant_id=$1 AND import_id=$2`, owner(ctx), out.ID)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (x importedRow, err error) {
		return x, row.Scan(&x.id, &x.revision, &x.before)
	})
	if err != nil {
		return err
	}
	kept := func(id string) error {
		k := Ref{ID: id}
		err := tx.QueryRow(ctx, `SELECT name FROM `+kind.table+` WHERE tenant_id=$1 AND id=$2`, owner(ctx), id).Scan(&k.Name)
		if err == nil {
			out.Kept = append(out.Kept, k)
		}
		return err
	}
	// Undoing one record can touch another, so what changed since is asked
	// before anything is undone.
	changed := map[string]bool{}
	left := list[:0]
	for _, x := range list {
		var now int
		err := tx.QueryRow(ctx, `SELECT revision FROM `+kind.table+` WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, owner(ctx), x.id).Scan(&now)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // deleted since
		}
		if err != nil {
			return err
		}
		changed[x.id] = now != x.revision
		left = append(left, x)
	}
	// Changes go back first, so that nothing points at what is removed.
	for _, created := range []bool{false, true} {
		for _, x := range left {
			if (x.before == nil) != created {
				continue
			}
			used := changed[x.id]
			if created && !used {
				if used, err = m.used(ctx, tx, out.Kind, x.id); err != nil {
					return err
				}
			}
			if used {
				if err = kept(x.id); err != nil {
					return err
				}
				continue
			}
			if created {
				if _, err = tx.Exec(ctx, `DELETE FROM `+kind.table+` WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.id); err != nil {
					return err
				}
				out.Removed++
				continue
			}
			// Another record may have taken the name or place meanwhile.
			err = pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) error { return m.putBack(ctx, tx, by, out.Kind, x) })
			var no *refusal
			var pg *pgconn.PgError
			if errors.As(err, &no) || errors.As(err, &pg) && pg.Code == "23505" {
				if err = kept(x.id); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			out.Restored++
		}
	}
	return nil
}

// used says that something was added to a record the import made.
func (m *Module) used(ctx context.Context, tx pgx.Tx, kind, id string) (bool, error) {
	q := map[string]string{
		"company": `SELECT EXISTS(SELECT 1 FROM business_companies WHERE tenant_id=$1 AND id=$2 AND org_id IS NOT NULL) OR EXISTS(SELECT 1 FROM business_contacts WHERE tenant_id=$1 AND company_id=$2)
 OR EXISTS(SELECT 1 FROM business_links WHERE tenant_id=$1 AND company_id=$2) OR EXISTS(SELECT 1 FROM business_activities WHERE tenant_id=$1 AND company_id=$2)
 OR EXISTS(SELECT 1 FROM business_deals WHERE tenant_id=$1 AND company_id=$2) OR EXISTS(SELECT 1 FROM business_followups WHERE tenant_id=$1 AND company_id=$2)
 OR EXISTS(SELECT 1 FROM business_contracts WHERE tenant_id=$1 AND company_id=$2) OR EXISTS(SELECT 1 FROM business_quotes WHERE tenant_id=$1 AND company_id=$2) OR EXISTS(SELECT 1 FROM business_orders WHERE tenant_id=$1 AND supplier_id=$2) OR EXISTS(SELECT 1 FROM business_bills WHERE tenant_id=$1 AND supplier_id=$2)
 OR EXISTS(SELECT 1 FROM business_invoices WHERE tenant_id=$1 AND company_id=$2) OR EXISTS(SELECT 1 FROM business_projects WHERE tenant_id=$1 AND company_id=$2)
 OR EXISTS(SELECT 1 FROM business_price_answers WHERE tenant_id=$1 AND supplier_id=$2) OR EXISTS(SELECT 1 FROM business_parts WHERE tenant_id=$1 AND supplier_id=$2) OR EXISTS(SELECT 1 FROM business_expenses WHERE tenant_id=$1 AND company_id=$2)`,
		"contact": `SELECT EXISTS(SELECT 1 FROM business_contacts WHERE tenant_id=$1 AND id=$2 AND user_id IS NOT NULL) OR EXISTS(SELECT 1 FROM business_activities WHERE tenant_id=$1 AND contact_id=$2) OR EXISTS(SELECT 1 FROM business_quotes WHERE tenant_id=$1 AND contact_id=$2)`,
		"person": `SELECT EXISTS(SELECT 1 FROM business_people WHERE tenant_id=$1 AND id=$2 AND user_id IS NOT NULL) OR EXISTS(SELECT 1 FROM business_companies WHERE tenant_id=$1 AND owner_id=$2)
 OR EXISTS(SELECT 1 FROM business_deals WHERE tenant_id=$1 AND owner_id=$2) OR EXISTS(SELECT 1 FROM business_leads WHERE tenant_id=$1 AND owner_id=$2)
 OR EXISTS(SELECT 1 FROM business_expenses WHERE tenant_id=$1 AND person_id=$2) OR EXISTS(SELECT 1 FROM business_orders WHERE tenant_id=$1 AND person_id=$2)
 OR EXISTS(SELECT 1 FROM business_people p WHERE p.tenant_id=$1 AND p.manager_id=$2 AND NOT EXISTS(SELECT 1 FROM business_import_rows x WHERE x.tenant_id=$1 AND x.record_id=p.id AND x.before IS NULL))`,
	}[kind]
	var is bool
	return is, tx.QueryRow(ctx, q, owner(ctx), id).Scan(&is)
}

// putBack writes a record as it was before the import.
func (m *Module) putBack(ctx context.Context, tx pgx.Tx, by, kind string, x importedRow) error {
	switch kind {
	case "company":
		now, err := companyByID(ctx, tx, x.id)
		if err != nil {
			return err
		}
		var in CompanyInput
		if err = json.Unmarshal(x.before, &in); err != nil {
			return err
		}
		if in.Fields, err = known(ctx, tx, "company", in.Fields); err != nil {
			return err
		}
		in.Revision = now.Revision
		_, err = m.putCompany(ctx, tx, by, &now, in)
		return err
	case "contact":
		now, err := m.contactByID(ctx, tx, x.id)
		if err != nil {
			return err
		}
		var in ContactInput
		if err = json.Unmarshal(x.before, &in); err != nil {
			return err
		}
		if in.Fields, err = known(ctx, tx, "contact", in.Fields); err != nil {
			return err
		}
		in.Revision = now.Revision
		_, err = m.putContact(ctx, tx, by, now.CompanyID, &now, in)
		return err
	}
	list, err := m.people(ctx, tx, x.id)
	if err != nil || len(list) != 1 {
		return errors.Join(err, pgx.ErrNoRows)
	}
	var in PersonInput
	if err = json.Unmarshal(x.before, &in); err != nil {
		return err
	}
	if in.Fields, err = known(ctx, tx, "person", in.Fields); err != nil {
		return err
	}
	in.Revision = list[0].Revision
	_, err = m.putPerson(ctx, tx, by, &list[0], in)
	return err
}
