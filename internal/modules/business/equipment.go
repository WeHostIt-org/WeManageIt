package business

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Equipment is what people are given to work with. An item can be one of
// the inventory's assets, which then says how it is doing; what is kept
// here is who has it.

// EquipmentInput is what someone writes about an item.
type EquipmentInput struct {
	// Tag is the label on it, such as CL-1024.
	Tag        string `json:"tag"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Serial     string `json:"serial"`
	WarrantyOn string `json:"warrantyOn"`
	Notes      string `json:"notes"`
	// AssetID is its asset in the inventory, or empty.
	AssetID string `json:"assetId"`
	// RetiredOn is the day it was thrown away or sold, or empty.
	RetiredOn string `json:"retiredOn"`
	Revision  int    `json:"revision"`
}

// Equipment is an item and who has it.
type Equipment struct {
	ID string `json:"id"`
	EquipmentInput
	PersonID string     `json:"personId"`
	Person   string     `json:"person"`
	HandedAt *time.Time `json:"handedAt"`
	// DueOn is when it comes back: the day that was set, or their last day.
	DueOn string `json:"dueOn"`
	// Confirming asks them to confirm that they received it.
	Confirming  bool       `json:"confirming"`
	ConfirmedAt *time.Time `json:"confirmedAt"`
}

// EquipmentList are items.
type EquipmentList struct {
	Items []Equipment `json:"items"`
}

// EquipmentPage is an item with where it has been.
type EquipmentPage struct {
	Equipment
	Log []EquipmentLog `json:"log"`
}

// EquipmentLog is one thing that happened to an item.
type EquipmentLog struct {
	// What is handed, confirmed or returned.
	What   string    `json:"what"`
	Person string    `json:"person"`
	Note   string    `json:"note"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
}

// HandInput gives an item to someone.
type HandInput struct {
	PersonID string `json:"personId"`
	DueOn    string `json:"dueOn"`
	// Confirm asks them to confirm that they received it.
	Confirm bool   `json:"confirm"`
	Note    string `json:"note"`
}

// ReturnInput takes an item back.
type ReturnInput struct {
	// Note says how it came back.
	Note string `json:"note"`
}

// Device is an asset that can be handed out.
type Device struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Tag        string `json:"tag"`
	WarrantyOn string `json:"warrantyOn"`
}

// Devices are assets that are not equipment yet.
type Devices struct {
	Devices []Device `json:"devices"`
}

func (m *Module) equipment(ctx context.Context, q querier, where string, args ...any) ([]Equipment, error) {
	rows, err := q.Query(ctx, `SELECT e.id::text,e.tag,e.kind,e.name,e.serial,COALESCE(e.warranty_on::text,''),e.notes,COALESCE(e.asset_id::text,''),COALESCE(e.retired_on::text,''),e.revision,COALESCE(p.id::text,''),COALESCE(p.name,''),e.handed_at,
 COALESCE(LEAST(e.due_on,p.left_on)::text,''),e.confirming,e.confirmed_at FROM business_equipment e LEFT JOIN business_people p ON p.id=e.person_id WHERE e.tenant_id=$1 `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (e Equipment, err error) {
		return e, row.Scan(&e.ID, &e.Tag, &e.Kind, &e.Name, &e.Serial, &e.WarrantyOn, &e.Notes, &e.AssetID, &e.RetiredOn, &e.Revision, &e.PersonID, &e.Person, &e.HandedAt, &e.DueOn, &e.Confirming, &e.ConfirmedAt)
	})
	return append([]Equipment{}, list...), err
}

// item locks one item.
func (m *Module) item(ctx context.Context, tx pgx.Tx, id string) (Equipment, error) {
	list, err := m.equipment(ctx, tx, `AND e.id::text=$2 FOR UPDATE OF e`, id)
	if err == nil && len(list) == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return Equipment{}, err
	}
	return list[0], nil
}

// listEquipment are all items for those who manage people, what someone
// has, and else what the reader has.
func (m *Module) listEquipment(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, person := r.Context(), r.URL.Query().Get("person")
	if person == "" && m.may(r, PeopleManage) {
		list, err := m.equipment(ctx, m.DB, `ORDER BY e.retired_on IS NOT NULL,lower(e.name),e.tag LIMIT 10000`)
		return EquipmentList{list}, err
	}
	if person == "" || person == "me" {
		p, err := m.myself(ctx, m.DB, r)
		if err != nil {
			return nil, err
		}
		person = p.ID
	} else if _, err := m.leaveOf(r, person); err != nil {
		return nil, err
	}
	list, err := m.equipment(ctx, m.DB, `AND e.person_id::text=$2 ORDER BY lower(e.name),e.tag`, person)
	return EquipmentList{list}, err
}

func (m *Module) readEquipment(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := m.equipment(ctx, m.DB, `AND e.id::text=$2`, r.PathValue("item"))
	if err == nil && len(list) == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT l.what,COALESCE(p.name,''),l.note,l.by_name,l.at FROM business_equipment_log l LEFT JOIN business_people p ON p.id=l.person_id WHERE l.tenant_id=$1 AND l.equipment_id=$2 ORDER BY l.at DESC,l.id LIMIT 200`, owner(ctx), list[0].ID)
	if err != nil {
		return nil, err
	}
	log, err := pgx.CollectRows(rows, pgx.RowToStructByPos[EquipmentLog])
	return EquipmentPage{list[0], append([]EquipmentLog{}, log...)}, err
}

func (e *EquipmentInput) check() error {
	if err := tidyAll(tidy{"The tag", &e.Tag, 60}, tidy{"The kind", &e.Kind, 60}, tidy{"The name", &e.Name, 160}, tidy{"The serial number", &e.Serial, 120}); err != nil {
		return err
	}
	var err error
	if e.Notes, err = block("The notes", e.Notes, 2000); err != nil {
		return err
	}
	if e.Name == "" {
		return bad("Give the item a name")
	}
	if e.AssetID != "" && !uuidText.MatchString(e.AssetID) {
		return bad("That device was not found")
	}
	if err = checkDay("The end of the warranty", e.WarrantyOn); err != nil {
		return err
	}
	return checkDay("The day it was retired", e.RetiredOn)
}

func (m *Module) saveEquipment(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[EquipmentInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("item")
	if in.AssetID != "" && m.Assets != nil {
		seen, err := m.Assets(r, []string{in.AssetID})
		if err != nil {
			return nil, err
		}
		if len(seen) == 0 {
			return nil, bad("That device was not found")
		}
	}
	var out Equipment
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var before *Equipment
		var err error
		if id == "" {
			id = platform.ID()
			_, err = tx.Exec(ctx, `INSERT INTO business_equipment(tenant_id,id,tag,kind,name,serial,warranty_on,notes,asset_id,retired_on,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::date,$8,NULLIF($9,'')::uuid,NULLIF($10,'')::date,$11,$11)`,
				owner(ctx), id, in.Tag, in.Kind, in.Name, in.Serial, in.WarrantyOn, in.Notes, in.AssetID, in.RetiredOn, who(r))
		} else {
			var old Equipment
			if old, err = m.item(ctx, tx, id); err != nil {
				return err
			}
			if before = &old; old.Revision != in.Revision {
				return errChanged
			}
			if in.RetiredOn != "" && old.PersonID != "" {
				return conflict("%s has it. Take it back first", old.Person)
			}
			_, err = tx.Exec(ctx, `UPDATE business_equipment SET tag=$3,kind=$4,name=$5,serial=$6,warranty_on=NULLIF($7,'')::date,notes=$8,asset_id=NULLIF($9,'')::uuid,retired_on=NULLIF($10,'')::date,updated_by=$11,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`,
				owner(ctx), id, in.Tag, in.Kind, in.Name, in.Serial, in.WarrantyOn, in.Notes, in.AssetID, in.RetiredOn, who(r))
		}
		if unique(err) {
			return conflict("Another item has that tag, or is that device")
		}
		if err != nil {
			return err
		}
		if out, err = m.item(ctx, tx, id); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.equipment.save", out.Name, before, out)
	})
	return out, err
}

func (m *Module) deleteEquipment(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		e, err := m.item(ctx, tx, r.PathValue("item"))
		if err != nil {
			return err
		}
		if e.PersonID != "" {
			return conflict("%s has it. Take it back first", e.Person)
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_equipment WHERE tenant_id=$1 AND id=$2`, owner(ctx), e.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.equipment.delete", e.Name, e, nil)
	})
}

// logged writes where an item went, with the audit trail.
func (m *Module) logged(ctx context.Context, tx pgx.Tx, r *http.Request, e Equipment, person, what, note string) (Equipment, error) {
	if _, err := tx.Exec(ctx, `INSERT INTO business_equipment_log(tenant_id,id,equipment_id,person_id,what,note,by_name,at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, owner(ctx), platform.ID(), e.ID, person, what, note, who(r), m.now()); err != nil {
		return e, err
	}
	out, err := m.item(ctx, tx, e.ID)
	if err != nil {
		return e, err
	}
	return out, audit(ctx, tx, r, "business.equipment."+what, out.Name, e, out)
}

func (m *Module) handEquipment(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[HandInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The note", &in.Note, 300}); err != nil {
		return nil, err
	}
	if err := checkDay("The day it comes back", in.DueOn); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var out Equipment
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		p, err := m.personByID(ctx, tx, in.PersonID)
		if err != nil {
			return err
		}
		if p.State == "left" {
			return conflict("%s has left", p.Name)
		}
		e, err := m.item(ctx, tx, r.PathValue("item"))
		if err != nil {
			return err
		}
		if e.PersonID != "" {
			return conflict("%s has it. Take it back first", e.Person)
		}
		if e.RetiredOn != "" {
			return conflict("It was retired")
		}
		if _, err = tx.Exec(ctx, `UPDATE business_equipment SET person_id=$3,handed_at=$4,due_on=NULLIF($5,'')::date,confirming=$6,confirmed_at=NULL,updated_by=$7,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), e.ID, p.ID, m.now(), in.DueOn, in.Confirm && p.UserID != "", who(r)); err != nil {
			return err
		}
		out, err = m.logged(ctx, tx, r, e, p.ID, "handed", in.Note)
		return err
	})
	if err == nil && out.Confirming {
		_ = m.tellPerson(ctx, m.DB, out.PersonID, Note{"business.equipment", "Did you receive " + out.Name + "?", "Confirm it on your own page.", "/#Business%20my%20page"})
	}
	return out, err
}

func (m *Module) returnEquipment(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ReturnInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The note", &in.Note, 300}); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var out Equipment
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		e, err := m.item(ctx, tx, r.PathValue("item"))
		if err != nil {
			return err
		}
		if e.PersonID == "" {
			return conflict("Nobody has it")
		}
		if _, err = tx.Exec(ctx, `UPDATE business_equipment SET person_id=NULL,handed_at=NULL,due_on=NULL,confirming=false,confirmed_at=NULL,updated_by=$3,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), e.ID, who(r)); err != nil {
			return err
		}
		out, err = m.logged(ctx, tx, r, e, e.PersonID, "returned", in.Note)
		return err
	})
}

func (m *Module) confirmEquipment(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var out Equipment
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		p, err := m.myself(ctx, tx, r)
		if err != nil {
			return err
		}
		e, err := m.item(ctx, tx, r.PathValue("item"))
		if err != nil {
			return err
		}
		if e.PersonID != p.ID {
			return pgx.ErrNoRows
		}
		if !e.Confirming || e.ConfirmedAt != nil {
			return conflict("It does not wait for you")
		}
		if _, err = tx.Exec(ctx, `UPDATE business_equipment SET confirmed_at=$3,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), e.ID, m.now()); err != nil {
			return err
		}
		out, err = m.logged(ctx, tx, r, e, p.ID, "confirmed", "")
		return err
	})
}

func (m *Module) listDevices(_ http.ResponseWriter, r *http.Request) (any, error) {
	out := Devices{[]Device{}}
	if m.Devices == nil {
		return out, nil
	}
	list, err := m.Devices(r)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(r.Context(), `SELECT asset_id::text FROM business_equipment WHERE tenant_id=$1 AND asset_id IS NOT NULL`, owner(r.Context()))
	if err != nil {
		return nil, err
	}
	used, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	had := map[string]bool{}
	for _, id := range used {
		had[id] = true
	}
	for _, d := range list {
		if !had[d.ID] {
			out.Devices = append(out.Devices, d)
		}
	}
	return out, nil
}
