package business

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Stock: spare parts, where they are, and what was used for which server
// and customer. Every change of a count is in the log.

// StockPartInput is a kind of part at a place.
type StockPartInput struct {
	Name  string `json:"name"`
	Place string `json:"place"`
	// Keep is how many there should be at least.
	Keep int `json:"keep"`
	// Price is what one costs, before tax. Receiving an order updates it.
	Price      string `json:"price"`
	SupplierID string `json:"supplierId"`
	// Count is how many there are, only for a new part; after that,
	// counting stock changes it.
	Count    int `json:"count"`
	Revision int `json:"revision"`
}

// StockPart is a part in stock.
type StockPart struct {
	ID string `json:"id"`
	StockPartInput
	Supplier string `json:"supplier"`
	Low      bool   `json:"low"`
	// OrderID is a purchase that brings more, with its number or empty while
	// it has none, and OnOrder how many.
	OrderID string `json:"orderId"`
	Order   string `json:"order"`
	OnOrder int    `json:"onOrder"`
}

// StockParts is what is in stock.
type StockParts struct {
	Parts    []StockPart `json:"parts"`
	Value    string      `json:"value"`
	Low      int         `json:"low"`
	Currency string      `json:"currency"`
}

// StockPartPage is a part with what happened to it.
type StockPartPage struct {
	StockPart
	Log []PartLog `json:"log"`
}

// PartLog is one change of a count.
type PartLog struct {
	// What is added, received, used or counted.
	What    string    `json:"what"`
	Change  int       `json:"change"`
	Asset   string    `json:"asset"`
	Company string    `json:"company"`
	Order   string    `json:"order"`
	Note    string    `json:"note"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
}

// UseInput takes parts out of stock.
type UseInput struct {
	Count int `json:"count"`
	// AssetID is the server they went into, and CompanyID the customer they
	// were for; one or both, or a note.
	AssetID   string `json:"assetId"`
	CompanyID string `json:"companyId"`
	Note      string `json:"note"`
}

// CountInput is what was counted.
type CountInput struct {
	Counts []PartCount `json:"counts"`
	Note   string      `json:"note"`
}

// PartCount is how many of a part there are. Was is what the list said, so
// that a change in between is noticed.
type PartCount struct {
	ID    string `json:"id"`
	Was   int    `json:"was"`
	Count int    `json:"count"`
}

func (m *Module) parts(ctx context.Context, q querier, where string, args ...any) ([]StockPart, error) {
	rows, err := q.Query(ctx, `SELECT p.id::text,p.name,p.place,p.keep,p.price::text,COALESCE(p.supplier_id::text,''),p.count,p.revision,COALESCE(s.name,''),p.count<p.keep,COALESCE(o.id::text,''),COALESCE(o.number,''),COALESCE(o.n,0)::int
 FROM business_parts p LEFT JOIN business_companies s ON s.id=p.supplier_id LEFT JOIN LATERAL (SELECT o.id,o.number,(SELECT sum((l->>'quantity')::int-(l->>'received')::int) FROM jsonb_array_elements(o.lines) l WHERE l->>'partId'=p.id::text) n FROM business_orders o
  WHERE o.tenant_id=p.tenant_id AND o.state IN ('asked','approved','ordered') AND o.lines@>jsonb_build_array(jsonb_build_object('partId',p.id::text)) ORDER BY o.created_at DESC LIMIT 1) o ON true WHERE p.tenant_id=$1 AND p.archived_at IS NULL `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (p StockPart, err error) {
		return p, row.Scan(&p.ID, &p.Name, &p.Place, &p.Keep, &p.Price, &p.SupplierID, &p.Count, &p.Revision, &p.Supplier, &p.Low, &p.OrderID, &p.Order, &p.OnOrder)
	})
	return append([]StockPart{}, list...), err
}

func (m *Module) part(ctx context.Context, q querier, id, lock string) (StockPart, error) {
	list, err := m.parts(ctx, q, `AND p.id::text=$2 `+lock, id)
	if err == nil && len(list) == 0 {
		err = &refusal{404, "StockPart not found"}
	}
	if err != nil {
		return StockPart{}, err
	}
	return list[0], nil
}

func (m *Module) listParts(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	out := StockParts{}
	var err error
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.Parts, err = m.parts(ctx, m.DB, `ORDER BY p.count<p.keep DESC,lower(p.name),p.id LIMIT 5000`); err != nil {
		return nil, err
	}
	var value int64
	for _, p := range out.Parts {
		value += cash(p.Price) * int64(p.Count)
		if p.Low {
			out.Low++
		}
	}
	out.Value = cents(value)
	return out, nil
}

func (m *Module) readPart(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.partPage(r.Context(), r.PathValue("part"))
}

func (m *Module) partPage(ctx context.Context, id string) (any, error) {
	p, err := m.part(ctx, m.DB, id, "")
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT l.what,l.change,l.asset,COALESCE(c.name,''),COALESCE(o.number,''),l.note,l.by_name,l.at FROM business_part_log l LEFT JOIN business_companies c ON c.id=l.company_id LEFT JOIN business_orders o ON o.id=l.order_id WHERE l.tenant_id=$1 AND l.part_id=$2 ORDER BY l.at DESC,l.id DESC LIMIT 200`, owner(ctx), p.ID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PartLog])
	return StockPartPage{p, append([]PartLog{}, list...)}, err
}

func (p *StockPartInput) check() error {
	if err := tidyAll(tidy{"The name", &p.Name, 160}, tidy{"The place", &p.Place, 120}); err != nil {
		return err
	}
	if p.Name == "" {
		return bad("Give the part a name")
	}
	if p.Keep < 0 || p.Keep > 1_000_000 || p.Count < 0 || p.Count > 1_000_000 {
		return bad("A count is 0 to 1,000,000")
	}
	_, err := amount("The price", &p.Price)
	return err
}

func (m *Module) savePart(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[StockPartInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("part")
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var before any
		if id != "" {
			old, err := m.part(ctx, tx, id, `FOR UPDATE OF p`)
			if err != nil {
				return err
			}
			if old.Revision != in.Revision {
				return errChanged
			}
			before = old
		}
		if in.SupplierID != "" {
			if _, err := supplies(ctx, tx, in.SupplierID); err != nil {
				return err
			}
		}
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_parts WHERE tenant_id=$1 AND archived_at IS NULL AND lower(name)=lower($2) AND lower(place)=lower($3) AND id::text<>$4)`, owner(ctx), in.Name, in.Place, id).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return conflict("%s is there already, at the same place", in.Name)
		}
		var err error
		if id == "" {
			id = platform.ID()
			if _, err = tx.Exec(ctx, `INSERT INTO business_parts(tenant_id,id,name,place,keep,price,supplier_id,created_by,updated_by) VALUES($1,$2::uuid,$3,$4,$5,$6::text::numeric,NULLIF($7,'')::uuid,$8,$8)`, owner(ctx), id, in.Name, in.Place, in.Keep, in.Price, in.SupplierID, who(r)); err == nil && in.Count > 0 {
				err = m.move(ctx, tx, id, in.Count, partMove{what: "added", by: who(r)})
			}
		} else {
			_, err = tx.Exec(ctx, `UPDATE business_parts SET name=$3,place=$4,keep=$5,price=$6::text::numeric,supplier_id=NULLIF($7,'')::uuid,updated_by=$8,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), id, in.Name, in.Place, in.Keep, in.Price, in.SupplierID, who(r))
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.part.save", in.Name, before, in)
	})
	if err != nil {
		return nil, err
	}
	return m.partPage(ctx, id)
}

func (m *Module) archivePart(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		p, err := m.part(ctx, tx, r.PathValue("part"), `FOR UPDATE OF p`)
		if err != nil {
			return err
		}
		if p.OrderID != "" {
			return conflict("%s is on order. Receive or cancel that first", p.Name)
		}
		if _, err = tx.Exec(ctx, `UPDATE business_parts SET archived_at=now(),updated_by=$3,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), p.ID, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.part.archive", p.Name, p, nil)
	})
}

// partMove is why a count changes.
type partMove struct{ what, price, asset, assetName, company, order, note, by string }

// move changes a count and writes it down. It never goes below 0.
func (m *Module) move(ctx context.Context, tx pgx.Tx, id string, change int, x partMove) error {
	var name, price string
	var count int
	err := tx.QueryRow(ctx, `SELECT name,count,price::text FROM business_parts WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, owner(ctx), id).Scan(&name, &count, &price)
	if err != nil {
		return err
	}
	if count+change < 0 {
		return conflict("Only %d of %s are in stock", count, name)
	}
	if x.price != "" && cash(x.price) > 0 {
		price = x.price
	}
	if _, err = tx.Exec(ctx, `UPDATE business_parts SET count=count+$3,price=$4::text::numeric,updated_by=$5,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), id, change, price, x.by); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO business_part_log(tenant_id,id,part_id,what,change,price,asset_id,asset,company_id,order_id,note,by_name,at) VALUES($1,$2,$3::uuid,$4,$5,$6::text::numeric,NULLIF($7,'')::uuid,$8,NULLIF($9,'')::uuid,NULLIF($10,'')::uuid,$11,$12,$13)`,
		owner(ctx), platform.ID(), id, x.what, change, price, x.asset, x.assetName, x.company, x.order, x.note, x.by, m.now())
	return err
}

func (m *Module) usePart(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[UseInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The note", &in.Note, 300}); err != nil {
		return nil, err
	}
	if in.Count < 1 || in.Count > 1_000_000 {
		return nil, bad("Write how many you take")
	}
	if in.AssetID == "" && in.CompanyID == "" && in.Note == "" {
		return nil, bad("Say what it is for: a server, a customer, or a note")
	}
	ctx, id := r.Context(), r.PathValue("part")
	x := partMove{what: "used", company: in.CompanyID, note: in.Note, by: who(r)}
	if in.AssetID != "" {
		if !uuidText.MatchString(in.AssetID) || m.Assets == nil {
			return nil, bad("The server was not found")
		}
		seen, err := m.Assets(r, []string{in.AssetID})
		if err != nil {
			return nil, err
		}
		if len(seen) != 1 {
			return nil, bad("The server was not found")
		}
		x.asset, x.assetName = seen[0].ID, seen[0].Name
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		p, err := m.part(ctx, tx, id, "")
		if err != nil {
			return err
		}
		if in.CompanyID != "" {
			if _, err = companyByID(ctx, tx, in.CompanyID); err != nil {
				return err
			}
		} else if x.asset != "" {
			// A server that is linked to one customer counts for them.
			if err = tx.QueryRow(ctx, `SELECT COALESCE(CASE WHEN count(*)=1 THEN min(company_id::text) END,'') FROM business_links WHERE tenant_id=$1 AND asset_id=$2::uuid`, owner(ctx), x.asset).Scan(&x.company); err != nil {
				return err
			}
		}
		if err = m.move(ctx, tx, p.ID, -in.Count, x); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.part.use", p.Name, nil, map[string]any{"count": in.Count, "for": strings.TrimSpace(x.assetName + " " + in.Note)})
	})
	if err != nil {
		return nil, err
	}
	return m.partPage(ctx, id)
}

func (m *Module) countParts(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[CountInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The note", &in.Note, 300}); err != nil {
		return nil, err
	}
	if len(in.Counts) == 0 || len(in.Counts) > 5000 {
		return nil, bad("Count at least one part")
	}
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		changed := map[string]int{}
		for _, c := range in.Counts {
			if c.Count < 0 || c.Count > 1_000_000 {
				return bad("A count is 0 to 1,000,000")
			}
			p, err := m.part(ctx, tx, c.ID, `FOR UPDATE OF p`)
			if err != nil {
				return err
			}
			if p.Count != c.Was {
				return conflict("%s changed from %d to %d while you counted. Load the page again and count it once more", p.Name, c.Was, p.Count)
			}
			if c.Count == p.Count {
				continue
			}
			if err = m.move(ctx, tx, p.ID, c.Count-p.Count, partMove{what: "counted", note: in.Note, by: who(r)}); err != nil {
				return err
			}
			changed[p.Name] += c.Count - p.Count
		}
		return audit(ctx, tx, r, "business.part.count", "Stock", nil, changed)
	})
}
