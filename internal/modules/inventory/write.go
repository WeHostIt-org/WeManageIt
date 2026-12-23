package inventory

import (
	"context"
	"encoding/csv"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/resources"
	"wemanageit/internal/platform"
)

// Attributes are what people set on an asset (§5.3), with its
// organization details (tags, description, quick links).
type Attributes struct {
	OwnerGroup   string   `json:"ownerGroup"`
	OwnerUser    string   `json:"ownerUser"`
	ProjectID    string   `json:"projectId"`
	Criticality  int      `json:"criticality"`
	Stage        string   `json:"stage"`
	Lifecycle    string   `json:"lifecycle"`
	Manufacturer string   `json:"manufacturer"`
	Model        string   `json:"model"`
	Serial       string   `json:"serial"`
	AssetTag     string   `json:"assetTag"`
	Supplier     string   `json:"supplier"`
	OrderRef     string   `json:"orderRef"`
	CostCentre   string   `json:"costCentre"`
	PurchaseDate string   `json:"purchaseDate"`
	Cost         *float64 `json:"cost"`
	Currency     string   `json:"currency"`
	WarrantyEnd  string   `json:"warrantyEnd"`
	SupportEnd   string   `json:"supportEnd"`
	EndOfLife    string   `json:"endOfLife"`
	Site         string   `json:"site"`
	Location     string   `json:"location"`
	Rack         string   `json:"rack"`
	RackUnit     int      `json:"rackUnit"`
	Notes        string   `json:"notes"`
	// Overrides are discovered hardware fields a person changed; Discovered
	// is what discovery reports for them, shown beside an override.
	Overrides  []string          `json:"overrides"`
	Discovered map[string]string `json:"discovered"`
	Version    int               `json:"version"`
	// Organization details, kept in the Resources catalog's table.
	Tags        []string         `json:"tags"`
	Description string           `json:"description"`
	Links       []resources.Link `json:"links"`
	UpdatedBy   string           `json:"updatedBy"`
	UpdatedAt   *time.Time       `json:"updatedAt"`
}

var (
	stages     = []string{"production", "staging", "development", "test"}
	lifecycles = []string{"planned", "ordered", "in-stock", "deployed", "maintenance", "retired", "disposed"}
	// hardwareFacts are discovered facts behind hardware fields.
	hardwareFacts = map[string]string{"manufacturer": "vendor", "model": "model", "serial": "serial"}
)

func dateOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (a *Attributes) validate() error {
	trimAll := []*string{&a.OwnerGroup, &a.OwnerUser, &a.ProjectID, &a.Stage, &a.Lifecycle, &a.Manufacturer, &a.Model, &a.Serial, &a.AssetTag, &a.Supplier, &a.OrderRef, &a.CostCentre,
		&a.PurchaseDate, &a.Currency, &a.WarrantyEnd, &a.SupportEnd, &a.EndOfLife, &a.Site, &a.Location, &a.Rack}
	for _, p := range trimAll {
		*p = strings.TrimSpace(*p)
		if utf8.RuneCountInString(*p) > 120 {
			return errors.New("Keep each field to 120 characters")
		}
	}
	if a.Criticality < 0 || a.Criticality > 4 {
		return errors.New("Criticality is 1 (critical) to 4 (low), or 0 for none")
	}
	if a.Stage != "" && !slices.Contains(stages, a.Stage) {
		return errors.New("Stage is production, staging, development or test")
	}
	if a.Lifecycle != "" && !slices.Contains(lifecycles, a.Lifecycle) {
		return errors.New("Lifecycle is " + strings.Join(lifecycles, ", "))
	}
	for _, d := range []string{a.PurchaseDate, a.WarrantyEnd, a.SupportEnd, a.EndOfLife} {
		if d != "" {
			if _, err := time.Parse("2006-01-02", d); err != nil {
				return errors.New("Dates are YYYY-MM-DD")
			}
		}
	}
	if a.Currency != "" && (len(a.Currency) != 3 || strings.ToUpper(a.Currency) != a.Currency) {
		return errors.New("Currency is a three-letter code such as EUR")
	}
	if a.Cost != nil && (*a.Cost < 0 || *a.Cost > 1e10) {
		return errors.New("Cost must be 0 or more")
	}
	if a.RackUnit < 0 || a.RackUnit > 100 {
		return errors.New("Rack unit is 1 to 100")
	}
	if utf8.RuneCountInString(a.Notes) > 4000 {
		return errors.New("Keep notes to 4,000 characters")
	}
	for _, id := range []string{a.OwnerGroup, a.OwnerUser, a.ProjectID} {
		if id != "" && !uuidLike(id) {
			return errors.New("Owners and projects are named by ID")
		}
	}
	d := resources.Details{Tags: a.Tags, Description: a.Description, Links: a.Links}
	if err := d.Validate(); err != nil {
		return err
	}
	a.Tags, a.Description, a.Links = d.Tags, d.Description, d.Links
	return nil
}

func uuidLike(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func (m *Module) readAttributes(ctx context.Context, id string, n *node) Attributes {
	a := Attributes{Overrides: []string{}, Discovered: map[string]string{}, Tags: []string{}, Links: []resources.Link{}}
	var owner, user, project, stage, lifecycle, purchase, warranty, support, eol *string
	var crit, unit *int16
	var cost *float64
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT owner_group::text,owner_user::text,project_id::text,criticality,stage,lifecycle,manufacturer,model,serial,asset_tag,supplier,order_ref,
 purchase_date::text,cost::float8,currency,warranty_end::text,support_end::text,end_of_life::text,site,location,rack,rack_unit,notes,overrides,version,updated_by,updated_at,cost_centre
 FROM inventory_attributes WHERE asset_id=$1`, id).Scan(&owner, &user, &project, &crit, &stage, &lifecycle, &a.Manufacturer, &a.Model, &a.Serial, &a.AssetTag, &a.Supplier, &a.OrderRef,
		&purchase, &cost, &a.Currency, &warranty, &support, &eol, &a.Site, &a.Location, &a.Rack, &unit, &a.Notes, &a.Overrides, &a.Version, &a.UpdatedBy, &at, &a.CostCentre)
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	if err == nil {
		a.OwnerGroup, a.OwnerUser, a.ProjectID, a.Stage, a.Lifecycle = str(owner), str(user), str(project), str(stage), str(lifecycle)
		a.PurchaseDate, a.WarrantyEnd, a.SupportEnd, a.EndOfLife = str(purchase), str(warranty), str(support), str(eol)
		a.Cost = cost
		if crit != nil {
			a.Criticality = int(*crit)
		}
		if unit != nil {
			a.RackUnit = int(*unit)
		}
		a.UpdatedAt = &at
	}
	if a.Overrides == nil {
		a.Overrides = []string{}
	}
	// Discovered hardware fields fill what nobody set.
	if n != nil {
		for field, fact := range hardwareFacts {
			if v, _ := n.facts[fact].(string); v != "" {
				a.Discovered[field] = v
			}
		}
		if a.Manufacturer == "" {
			a.Manufacturer = a.Discovered["manufacturer"]
		}
		if a.Model == "" {
			a.Model = a.Discovered["model"]
		}
		if a.Serial == "" {
			a.Serial = a.Discovered["serial"]
		}
		k, ref := metaRef(n.kind, n.key)
		var tags []string
		var links []byte
		if m.DB.QueryRow(ctx, `SELECT description,tags,links FROM resource_metadata WHERE kind=$1 AND id=$2`, k, ref).Scan(&a.Description, &tags, &links) == nil {
			a.Tags = tags
			_ = jsonUnmarshal(links, &a.Links)
		}
		if n.kind == "server" || n.kind == "cluster" {
			a.Tags = (&ctxData{}).tags(n)
		}
		if a.Tags == nil {
			a.Tags = []string{}
		}
		if a.Links == nil {
			a.Links = []resources.Link{}
		}
	}
	return a
}

// editable loads a readable asset for a write and checks the person may
// change it.
func (m *Module) editable(w http.ResponseWriter, r *http.Request, ref string) (*snapshot, *node, bool) {
	ctx := r.Context()
	s, err := m.graph(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return nil, nil, false
	}
	id := ref
	if s.nodes[id] == nil {
		id = s.byKey[ref]
	}
	if id == "" || s.nodes[id] == nil {
		platform.Error(w, 404, "Asset not found")
		return nil, nil, false
	}
	id = s.canon(id)
	v := m.viewerFor(r)
	vis, err := m.visibleCanon(ctx, v, s)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return nil, nil, false
	}
	if !vis.has(id) {
		platform.Error(w, 404, "Asset not found")
		return nil, nil, false
	}
	n := s.nodes[id]
	if !m.canWrite(ctx, v, row{id: id, key: n.key, kind: n.kind, permKind: n.permKind, permID: n.permID, workspace: n.workspace}, s.effOwner[id]) {
		platform.Error(w, 403, "You may not change this asset")
		return nil, nil, false
	}
	return s, n, true
}

func (m *Module) putAttributes(w http.ResponseWriter, r *http.Request) {
	var in Attributes
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	s, n, ok := m.editable(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	ctx := r.Context()
	// Owner-group managers who have no other right may set only
	// criticality and stage.
	v := m.viewerFor(r)
	limited := !m.canWrite(ctx, v, row{id: n.id, key: n.key, kind: n.kind, permKind: n.permKind, permID: n.permID, workspace: n.workspace}, "")
	old := m.readAttributes(ctx, n.id, n)
	if limited {
		keep := old
		keep.Criticality, keep.Stage, keep.Version = in.Criticality, in.Stage, in.Version
		in = keep
	}
	if in.Version != old.Version {
		platform.Error(w, 409, "The asset changed since you opened it; reload and try again")
		return
	}
	// Discovered values are stored only as overrides.
	in.Overrides = []string{}
	for field, value := range map[string]*string{"manufacturer": &in.Manufacturer, "model": &in.Model, "serial": &in.Serial} {
		if d := old.Discovered[field]; d != "" {
			if *value == d {
				*value = ""
			} else if *value != "" {
				in.Overrides = append(in.Overrides, field)
			}
		}
	}
	slices.Sort(in.Overrides)
	if err := m.checkRefs(ctx, in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the attributes")
		return
	}
	defer tx.Rollback(ctx)
	if err := m.writeAttributes(ctx, tx, n, in, platform.CurrentUser(r).Username); err != nil {
		if strings.Contains(err.Error(), "inventory_attributes_asset_tag") {
			platform.Error(w, 409, "Another asset has that asset tag")
			return
		}
		platform.Error(w, 500, "Could not save the attributes")
		return
	}
	diff := attributeDiff(old, in)
	if len(diff) > 0 {
		if err := record(ctx, tx, n.id, "user", platform.CurrentUser(r).ID, "attributes", diff, ""); err != nil {
			platform.Error(w, 500, "Could not save the attributes")
			return
		}
		if err := platform.WriteAudit(ctx, tx, platform.Entry(r, "inventory.attributes", n.key, "success", diff)); err != nil {
			platform.Error(w, 500, "Could not save the attributes")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the attributes")
		return
	}
	m.bump()
	_ = s
	s2, _ := m.graph(ctx)
	platform.JSON(w, 200, m.readAttributes(ctx, n.id, s2.nodes[n.id]))
}

// checkRefs checks that named owners and projects exist.
func (m *Module) checkRefs(ctx context.Context, a Attributes) error {
	check := func(query, id, msg string) error {
		if id == "" {
			return nil
		}
		var ok bool
		if m.DB.QueryRow(ctx, query, id).Scan(&ok); !ok {
			return errors.New(msg)
		}
		return nil
	}
	if err := check(`SELECT EXISTS(SELECT 1 FROM iam_groups WHERE id::text=$1)`, a.OwnerGroup, "That owner group does not exist"); err != nil {
		return err
	}
	if err := check(`SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1)`, a.OwnerUser, "That owner does not exist"); err != nil {
		return err
	}
	return check(`SELECT EXISTS(SELECT 1 FROM inventory_projects WHERE id::text=$1)`, a.ProjectID, "That project does not exist")
}

func nilIf[T comparable](v, zero T) any {
	if v == zero {
		return nil
	}
	return v
}

// writeAttributes stores attributes and organization details.
func (m *Module) writeAttributes(ctx context.Context, tx pgx.Tx, n *node, a Attributes, by string) error {
	if a.Overrides == nil {
		a.Overrides = []string{}
	}
	if a.Tags == nil {
		a.Tags = []string{}
	}
	if a.Links == nil {
		a.Links = []resources.Link{}
	}
	var cost any
	if a.Cost != nil {
		cost = *a.Cost
	}
	if _, err := tx.Exec(ctx, `INSERT INTO inventory_attributes(asset_id,owner_group,owner_user,project_id,criticality,stage,lifecycle,manufacturer,model,serial,asset_tag,supplier,order_ref,
 purchase_date,cost,currency,warranty_end,support_end,end_of_life,site,location,rack,rack_unit,notes,overrides,updated_by,warned,cost_centre)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,0,$27)
 ON CONFLICT(asset_id) DO UPDATE SET owner_group=$2,owner_user=$3,project_id=$4,criticality=$5,stage=$6,lifecycle=$7,manufacturer=$8,model=$9,serial=$10,asset_tag=$11,supplier=$12,order_ref=$13,
 purchase_date=$14,cost=$15,currency=$16,warranty_end=$17,support_end=$18,end_of_life=$19,site=$20,location=$21,rack=$22,rack_unit=$23,notes=$24,overrides=$25,updated_by=$26,updated_at=now(),cost_centre=$27,
 version=inventory_attributes.version+1,warned=CASE WHEN inventory_attributes.warranty_end IS DISTINCT FROM $17::date THEN 0 ELSE inventory_attributes.warned END`,
		n.id, nilIf(a.OwnerGroup, ""), nilIf(a.OwnerUser, ""), nilIf(a.ProjectID, ""), nilIf(a.Criticality, 0), nilIf(a.Stage, ""), nilIf(a.Lifecycle, ""),
		a.Manufacturer, a.Model, a.Serial, a.AssetTag, a.Supplier, a.OrderRef, dateOrNil(a.PurchaseDate), cost, a.Currency,
		dateOrNil(a.WarrantyEnd), dateOrNil(a.SupportEnd), dateOrNil(a.EndOfLife), a.Site, a.Location, a.Rack, nilIf(a.RackUnit, 0), a.Notes, a.Overrides, by, a.CostCentre); err != nil {
		return err
	}
	k, ref := metaRef(n.kind, n.key)
	tags := a.Tags
	if k == "environment" {
		if _, err := tx.Exec(ctx, `UPDATE environments SET tags=$2 WHERE id::text=$1`, ref, a.Tags); err != nil {
			return err
		}
		tags = []string{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO resource_metadata(kind,id,description,tags,links,updated_by) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(kind,id) DO UPDATE SET description=$3,tags=$4,links=$5,updated_at=now(),updated_by=$6`, k, ref, a.Description, tags, jsonOf(a.Links), by)
	return err
}

// attributeDiff is the history diff of an attributes change.
func attributeDiff(old, new Attributes) map[string]any {
	diff := map[string]any{}
	add := func(k string, a, b any) {
		if string(jsonOf(a)) != string(jsonOf(b)) {
			diff[k] = []any{a, b}
		}
	}
	add("ownerGroup", old.OwnerGroup, new.OwnerGroup)
	add("ownerUser", old.OwnerUser, new.OwnerUser)
	add("projectId", old.ProjectID, new.ProjectID)
	add("criticality", old.Criticality, new.Criticality)
	add("stage", old.Stage, new.Stage)
	add("lifecycle", old.Lifecycle, new.Lifecycle)
	for k, pair := range map[string][2]string{"manufacturer": {old.Manufacturer, new.Manufacturer}, "model": {old.Model, new.Model}, "serial": {old.Serial, new.Serial},
		"assetTag": {old.AssetTag, new.AssetTag}, "supplier": {old.Supplier, new.Supplier}, "orderRef": {old.OrderRef, new.OrderRef}, "costCentre": {old.CostCentre, new.CostCentre}, "purchaseDate": {old.PurchaseDate, new.PurchaseDate},
		"currency": {old.Currency, new.Currency}, "warrantyEnd": {old.WarrantyEnd, new.WarrantyEnd}, "supportEnd": {old.SupportEnd, new.SupportEnd}, "endOfLife": {old.EndOfLife, new.EndOfLife},
		"site": {old.Site, new.Site}, "location": {old.Location, new.Location}, "rack": {old.Rack, new.Rack}, "notes": {old.Notes, new.Notes}, "description": {old.Description, new.Description}} {
		if pair[1] == "" && (k == "manufacturer" || k == "model" || k == "serial") {
			// Cleared to the discovered value.
			pair[1] = old.Discovered[k]
		}
		add(k, pair[0], pair[1])
	}
	add("cost", old.Cost, new.Cost)
	add("rackUnit", old.RackUnit, new.RackUnit)
	add("tags", old.Tags, new.Tags)
	add("links", old.Links, new.Links)
	return diff
}

// BulkInput sets the same fields on several assets.
type BulkInput struct {
	IDs         []string `json:"ids"`
	OwnerGroup  *string  `json:"ownerGroup"`
	ProjectID   *string  `json:"projectId"`
	Criticality *int     `json:"criticality"`
	Stage       *string  `json:"stage"`
	AddTags     []string `json:"addTags"`
	RemoveTags  []string `json:"removeTags"`
}

// BulkResult says what a bulk edit changed and refused.
type BulkResult struct {
	Changed int               `json:"changed"`
	Refused map[string]string `json:"refused"`
}

func (m *Module) bulk(w http.ResponseWriter, r *http.Request) {
	var in BulkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > 500 {
		platform.Error(w, 400, "Select 1 to 500 assets")
		return
	}
	ctx := r.Context()
	s, err := m.graph(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	v := m.viewerFor(r)
	vis, err := m.visibleCanon(ctx, v, s)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	out := BulkResult{Refused: map[string]string{}}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	defer tx.Rollback(ctx)
	by := platform.CurrentUser(r).Username
	for _, ref := range in.IDs {
		id := s.canon(ref)
		n := s.nodes[id]
		if n == nil || !vis.has(id) {
			out.Refused[ref] = "not found"
			continue
		}
		if !m.canWrite(ctx, v, row{id: id, key: n.key, kind: n.kind, permKind: n.permKind, permID: n.permID, workspace: n.workspace}, s.effOwner[id]) {
			out.Refused[ref] = "not allowed"
			continue
		}
		a := m.readAttributes(ctx, id, n)
		old := a
		old.Tags = append([]string(nil), a.Tags...)
		if in.OwnerGroup != nil {
			a.OwnerGroup = *in.OwnerGroup
		}
		if in.ProjectID != nil {
			a.ProjectID = *in.ProjectID
		}
		if in.Criticality != nil {
			a.Criticality = *in.Criticality
		}
		if in.Stage != nil {
			a.Stage = *in.Stage
		}
		for _, t := range in.AddTags {
			if !slices.Contains(a.Tags, t) {
				a.Tags = append(a.Tags, t)
			}
		}
		a.Tags = slices.DeleteFunc(a.Tags, func(t string) bool { return slices.Contains(in.RemoveTags, t) })
		for field := range map[string]bool{"manufacturer": true, "model": true, "serial": true} {
			if !slices.Contains(a.Overrides, field) {
				switch field {
				case "manufacturer":
					a.Manufacturer = ""
				case "model":
					a.Model = ""
				case "serial":
					a.Serial = ""
				}
			}
		}
		if err := a.validate(); err != nil {
			out.Refused[ref] = err.Error()
			continue
		}
		if err := m.checkRefs(ctx, a); err != nil {
			out.Refused[ref] = err.Error()
			continue
		}
		if err := m.writeAttributes(ctx, tx, n, a, by); err != nil {
			platform.Error(w, 500, "Could not save")
			return
		}
		if diff := attributeDiff(old, a); len(diff) > 0 {
			if err := record(ctx, tx, id, "user", platform.CurrentUser(r).ID, "attributes", diff, ""); err != nil {
				platform.Error(w, 500, "Could not save")
				return
			}
			out.Changed++
		}
	}
	if err := platform.WriteAudit(ctx, tx, platform.Entry(r, "inventory.bulk", "inventory", "success", map[string]any{"ids": in.IDs, "changed": out.Changed})); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	m.bump()
	platform.JSON(w, 200, out)
}

// ManualInput creates a manual asset.
type ManualInput struct {
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	Attributes Attributes `json:"attributes"`
}

func (m *Module) createAsset(w http.ResponseWriter, r *http.Request) {
	var in ManualInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !slices.Contains([]string{"service", "hardware", "external"}, in.Kind) {
		platform.Error(w, 400, "kind is service, hardware or external")
		return
	}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 120 {
		platform.Error(w, 400, "Name the asset in 1 to 120 characters")
		return
	}
	if err := in.Attributes.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	v := m.viewerFor(r)
	allowed := v.right(RightInventory)
	if in.Kind == "service" && !allowed && in.Attributes.OwnerGroup != "" && m.managesGroup(ctx, v.g.UserID, in.Attributes.OwnerGroup) {
		allowed = true
	}
	if !allowed {
		platform.Error(w, 403, "Creating assets needs the Inventory management right")
		return
	}
	if err := m.checkRefs(ctx, in.Attributes); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id, err := m.createManual(ctx, r, in, "manual")
	if err != nil {
		if strings.Contains(err.Error(), "asset_tag") {
			platform.Error(w, 409, "Another asset has that asset tag")
			return
		}
		slog.ErrorContext(ctx, "Inventory: creating an asset failed", "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 500, "Could not create the asset")
		return
	}
	r.SetPathValue("id", id)
	w2 := &statusWriter{ResponseWriter: w, status: 201}
	m.get(w2, r)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	if code == 200 {
		code = s.status
	}
	s.ResponseWriter.WriteHeader(code)
}

// createManual inserts a manual (or imported) asset with its attributes.
func (m *Module) createManual(ctx context.Context, r *http.Request, in ManualInput, source string) (string, error) {
	id := newID()
	key := in.Kind + ":" + id
	n := &node{id: id, key: key, kind: in.Kind, name: in.Name, facts: map[string]any{}}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO inventory_assets(id,key,kind,source,source_ref,name,facts,fingerprint,perm_kind,perm_id) VALUES($1,$2,$3,$4,$5,$6,'{}',$7,'manual',$5)`,
		id, key, in.Kind, source, id, in.Name, []byte{0}); err != nil {
		return "", err
	}
	by := ""
	if r != nil {
		by = platform.CurrentUser(r).Username
	}
	if err := m.writeAttributes(ctx, tx, n, in.Attributes, by); err != nil {
		return "", err
	}
	actor, kind := "", "api"
	if r != nil {
		actor, kind = platform.CurrentUser(r).ID, "user"
	}
	if err := record(ctx, tx, id, kind, actor, "created", map[string]any{"name": in.Name, "kind": in.Kind}, ""); err != nil {
		return "", err
	}
	if r != nil {
		if err := platform.WriteAudit(ctx, tx, platform.Entry(r, "inventory.asset.create", key, "success", map[string]any{"name": in.Name, "kind": in.Kind})); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	m.bump()
	return id, nil
}

func (m *Module) deleteAsset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, err := m.graph(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	id := r.PathValue("id")
	n := s.nodes[id]
	vis, err := m.visibleCanon(ctx, m.viewerFor(r), s)
	if err != nil || n == nil || !vis.has(s.canon(id)) {
		platform.Error(w, 404, "Asset not found")
		return
	}
	if n.source != "manual" && !strings.HasPrefix(n.source, "import:") {
		platform.Error(w, 409, "Only manual assets can be removed; discovered assets go when their source no longer reports them")
		return
	}
	if !m.viewerFor(r).right(RightInventory) {
		platform.Error(w, 403, "Removing assets needs the Inventory management right")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the asset")
		return
	}
	defer tx.Rollback(ctx)
	k, ref := metaRef(n.kind, n.key)
	if _, err := tx.Exec(ctx, `DELETE FROM resource_metadata WHERE kind=$1 AND id=$2`, k, ref); err != nil {
		platform.Error(w, 500, "Could not remove the asset")
		return
	}
	if _, err := tx.Exec(ctx, `DELETE FROM inventory_assets WHERE id=$1`, id); err != nil {
		platform.Error(w, 500, "Could not remove the asset")
		return
	}
	if err := record(ctx, tx, id, "user", platform.CurrentUser(r).ID, "removed", map[string]any{"name": n.name}, ""); err != nil {
		platform.Error(w, 500, "Could not remove the asset")
		return
	}
	if err := platform.WriteAudit(ctx, tx, platform.Entry(r, "inventory.asset.delete", n.key, "success", map[string]any{"name": n.name})); err != nil {
		platform.Error(w, 500, "Could not remove the asset")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not remove the asset")
		return
	}
	m.bump()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// NoteInput is a journal or maintenance entry.
type NoteInput struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

func (m *Module) note(w http.ResponseWriter, r *http.Request) {
	var in NoteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Kind != "note" && in.Kind != "maintenance" {
		platform.Error(w, 400, "kind is note or maintenance")
		return
	}
	if in.Text == "" || utf8.RuneCountInString(in.Text) > 4000 {
		platform.Error(w, 400, "Write 1 to 4,000 characters")
		return
	}
	_, n, ok := m.editable(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the note")
		return
	}
	defer tx.Rollback(ctx)
	if err := record(ctx, tx, n.id, "user", platform.CurrentUser(r).ID, in.Kind, map[string]any{"text": in.Text, "by": platform.CurrentUser(r).Username}, ""); err != nil {
		platform.Error(w, 500, "Could not save the note")
		return
	}
	if err := platform.WriteAudit(ctx, tx, platform.Entry(r, "inventory.note", n.key, "success", map[string]any{"kind": in.Kind})); err != nil {
		platform.Error(w, 500, "Could not save the note")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the note")
		return
	}
	var c Change
	var diff []byte
	_ = m.DB.QueryRow(ctx, `SELECT id,asset_id::text,at,actor_kind,actor,change,diff FROM inventory_changes WHERE asset_id=$1 ORDER BY id DESC LIMIT 1`, n.id).Scan(&c.ID, &c.AssetID, &c.At, &c.ActorKind, &c.Actor, &c.Change, &diff)
	c.Diff = rawJSON(diff)
	c.AssetName = n.name
	platform.JSON(w, 201, c)
}

// EdgeInput adds a manual relationship.
type EdgeInput struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Type   string `json:"type"`
	Via    string `json:"via"`
	Reason string `json:"reason"`
}

// EdgeOut is a relationship as the API shows it.
type EdgeOut struct {
	ID         string         `json:"id"`
	From       string         `json:"from"`
	To         string         `json:"to"`
	Type       string         `json:"type"`
	Via        string         `json:"via"`
	Label      string         `json:"label"`
	Origin     string         `json:"origin"`
	Source     string         `json:"source"`
	State      string         `json:"state"`
	Evidence   map[string]any `json:"evidence"`
	Confidence float64        `json:"confidence"`
	Reason     string         `json:"reason"`
	CreatedBy  string         `json:"createdBy"`
	FirstSeen  time.Time      `json:"firstSeen"`
	LastSeen   time.Time      `json:"lastSeen"`
}

// reaches reports whether to reaches from following edges of one type
// (a manual runs-on or part-of edge may not close a cycle).
func (s *snapshot) reaches(from, to, typ string) bool {
	seen := map[string]bool{}
	stack := []string{from}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if x == to {
			return true
		}
		if seen[x] {
			continue
		}
		seen[x] = true
		for _, l := range s.out[x] {
			if l.typ == typ {
				stack = append(stack, l.other)
			}
		}
	}
	return false
}

func (m *Module) addEdge(w http.ResponseWriter, r *http.Request) {
	var in EdgeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason, in.Via = strings.TrimSpace(in.Reason), strings.TrimSpace(in.Via)
	if !slices.Contains(EdgeTypes, in.Type) {
		platform.Error(w, 400, "type is "+strings.Join(EdgeTypes, ", "))
		return
	}
	if in.Reason == "" || utf8.RuneCountInString(in.Reason) > 500 {
		platform.Error(w, 400, "Give a reason of up to 500 characters")
		return
	}
	if utf8.RuneCountInString(in.Via) > 40 {
		platform.Error(w, 400, "Keep via to 40 characters")
		return
	}
	s, from, ok := m.editable(w, r, in.From)
	if !ok {
		return
	}
	ctx := r.Context()
	vis, _ := m.visibleCanon(ctx, m.viewerFor(r), s)
	toID := in.To
	if s.nodes[toID] == nil {
		toID = s.byKey[in.To]
	}
	if toID == "" || s.nodes[toID] == nil || !vis.has(s.canon(toID)) {
		platform.Error(w, 404, "The related asset was not found")
		return
	}
	toID = s.canon(toID)
	if toID == from.id {
		platform.Error(w, 400, "An asset cannot relate to itself")
		return
	}
	if (in.Type == RunsOn || in.Type == PartOf) && s.reaches(toID, from.id, in.Type) {
		platform.Error(w, 409, "That would make a "+in.Type+" cycle")
		return
	}
	id := newID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not add the relationship")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO inventory_edges(id,from_id,to_id,type,via,origin,source,reason,created_by) VALUES($1,$2,$3,$4,$5,'manual','',$6,$7)
 ON CONFLICT(from_id,to_id,type,via,origin) DO NOTHING`, id, from.id, toID, in.Type, in.Via, in.Reason, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not add the relationship")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "That relationship already exists")
		return
	}
	details := map[string]any{"type": in.Type, "to": toID, "via": in.Via, "reason": in.Reason}
	if err := record(ctx, tx, from.id, "user", platform.CurrentUser(r).ID, "edge-added", details, id); err != nil {
		platform.Error(w, 500, "Could not add the relationship")
		return
	}
	if err := platform.WriteAudit(ctx, tx, platform.Entry(r, "inventory.edge.add", from.key, "success", details)); err != nil {
		platform.Error(w, 500, "Could not add the relationship")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not add the relationship")
		return
	}
	m.bump()
	e, _ := m.edgeByID(ctx, id)
	platform.JSON(w, 201, e)
}

func (m *Module) edgeByID(ctx context.Context, id string) (EdgeOut, error) {
	var e EdgeOut
	var ev []byte
	err := m.DB.QueryRow(ctx, `SELECT id::text,from_id::text,to_id::text,type,via,label,origin,source,state,evidence,confidence,reason,created_by,first_seen,last_seen FROM inventory_edges WHERE id::text=$1`, id).
		Scan(&e.ID, &e.From, &e.To, &e.Type, &e.Via, &e.Label, &e.Origin, &e.Source, &e.State, &ev, &e.Confidence, &e.Reason, &e.CreatedBy, &e.FirstSeen, &e.LastSeen)
	_ = jsonUnmarshal(ev, &e.Evidence)
	if e.Evidence == nil {
		e.Evidence = map[string]any{}
	}
	return e, err
}

// edgeAccess loads an edge and checks the person may change it: write on
// its from asset and read on its to asset.
func (m *Module) edgeAccess(w http.ResponseWriter, r *http.Request) (EdgeOut, *node, bool) {
	ctx := r.Context()
	e, err := m.edgeByID(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Relationship not found")
		return e, nil, false
	}
	s, from, ok := m.editable(w, r, e.From)
	if !ok {
		return e, nil, false
	}
	vis, _ := m.visibleCanon(ctx, m.viewerFor(r), s)
	if s.nodes[e.To] == nil || !vis.has(s.canon(e.To)) {
		platform.Error(w, 404, "Relationship not found")
		return e, nil, false
	}
	return e, from, true
}

func (m *Module) removeEdge(w http.ResponseWriter, r *http.Request) {
	e, from, ok := m.edgeAccess(w, r)
	if !ok {
		return
	}
	if e.Origin != Manual && e.Origin != Imported {
		platform.Error(w, 409, "Only manual relationships can be removed; discovered ones go with their evidence")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the relationship")
		return
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM inventory_edges WHERE id::text=$1`, e.ID); err != nil {
		platform.Error(w, 500, "Could not remove the relationship")
		return
	}
	details := map[string]any{"type": e.Type, "to": e.To, "via": e.Via}
	if err := record(ctx, tx, from.id, "user", platform.CurrentUser(r).ID, "edge-removed", details, e.ID); err != nil {
		platform.Error(w, 500, "Could not remove the relationship")
		return
	}
	if err := platform.WriteAudit(ctx, tx, platform.Entry(r, "inventory.edge.remove", from.key, "success", details)); err != nil {
		platform.Error(w, 500, "Could not remove the relationship")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not remove the relationship")
		return
	}
	m.bump()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Decision answers a suggestion.
type Decision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

func (m *Module) decideEdge(w http.ResponseWriter, r *http.Request) {
	var in Decision
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Decision != "confirm" && in.Decision != "reject" {
		platform.Error(w, 400, "decision is confirm or reject")
		return
	}
	e, from, ok := m.edgeAccess(w, r)
	if !ok {
		return
	}
	if e.State != "suggested" && e.State != "stale" {
		platform.Error(w, 409, "Only suggested and stale relationships take a decision")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the decision")
		return
	}
	defer tx.Rollback(ctx)
	by := platform.CurrentUser(r).Username
	switch {
	case in.Decision == "confirm":
		// A confirmed suggestion becomes a manual relationship, keeping its
		// evidence; collectors no longer manage it.
		_, err = tx.Exec(ctx, `UPDATE inventory_edges SET origin='manual',source='',state='active',created_by=$2,reason=$3,confidence=1 WHERE id::text=$1`, e.ID, by, in.Reason)
	case e.State == "stale":
		_, err = tx.Exec(ctx, `DELETE FROM inventory_edges WHERE id::text=$1`, e.ID)
	default:
		// Rejected suggestions are remembered, never suggested again.
		_, err = tx.Exec(ctx, `UPDATE inventory_edges SET state='rejected',created_by=$2,reason=$3 WHERE id::text=$1`, e.ID, by, in.Reason)
	}
	if err != nil {
		if strings.Contains(err.Error(), "unique") || strings.Contains(err.Error(), "duplicate") {
			_, _ = tx.Exec(ctx, `DELETE FROM inventory_edges WHERE id::text=$1`, e.ID)
		} else {
			platform.Error(w, 500, "Could not save the decision")
			return
		}
	}
	details := map[string]any{"type": e.Type, "to": e.To, "decision": in.Decision}
	if err := record(ctx, tx, from.id, "user", platform.CurrentUser(r).ID, "edge-"+map[string]string{"confirm": "confirmed", "reject": "rejected"}[in.Decision], details, e.ID); err != nil {
		platform.Error(w, 500, "Could not save the decision")
		return
	}
	if err := platform.WriteAudit(ctx, tx, platform.Entry(r, "inventory.edge."+in.Decision, from.key, "success", details)); err != nil {
		platform.Error(w, 500, "Could not save the decision")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the decision")
		return
	}
	m.bump()
	out, _ := m.edgeByID(ctx, e.ID)
	platform.JSON(w, 200, out)
}

// Match is a suggested or decided identity match (§4.4).
type Match struct {
	ID          string              `json:"id"`
	A           Ref                 `json:"a"`
	B           Ref                 `json:"b"`
	AKind       string              `json:"aKind"`
	BKind       string              `json:"bKind"`
	Identifiers []map[string]string `json:"identifiers"`
	Conflict    bool                `json:"conflict"`
	State       string              `json:"state"`
	DecidedBy   string              `json:"decidedBy"`
	CreatedAt   time.Time           `json:"createdAt"`
}

func (m *Module) matchesAllowed(r *http.Request) bool {
	v := m.viewerFor(r)
	return v.right(RightInventory) || v.right(RightInfrastructure)
}

func (m *Module) matches(w http.ResponseWriter, r *http.Request) {
	if !m.matchesAllowed(r) {
		platform.Error(w, 403, "Matches need the Inventory management or Infrastructure administration right")
		return
	}
	state := r.URL.Query().Get("state")
	if state == "" {
		state = "suggested"
	}
	rows, err := m.DB.Query(r.Context(), `SELECT x.id::text,a.id::text,a.name,a.kind,b.id::text,b.name,b.kind,x.identifiers,x.conflict,x.state,x.decided_by,x.created_at
 FROM inventory_matches x JOIN inventory_assets a ON a.id=x.a JOIN inventory_assets b ON b.id=x.b WHERE ($1='all' OR x.state=$1) ORDER BY x.conflict DESC,x.created_at DESC LIMIT 500`, state)
	if err != nil {
		platform.Error(w, 500, "Could not read matches")
		return
	}
	defer rows.Close()
	out := []Match{}
	for rows.Next() {
		var x Match
		var ids []byte
		if rows.Scan(&x.ID, &x.A.ID, &x.A.Name, &x.AKind, &x.B.ID, &x.B.Name, &x.BKind, &ids, &x.Conflict, &x.State, &x.DecidedBy, &x.CreatedAt) == nil {
			_ = jsonUnmarshal(ids, &x.Identifiers)
			if x.Identifiers == nil {
				x.Identifiers = []map[string]string{}
			}
			out = append(out, x)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) decideMatch(w http.ResponseWriter, r *http.Request) {
	var in Decision
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Decision != "accept" && in.Decision != "reject" {
		platform.Error(w, 400, "decision is accept or reject")
		return
	}
	if !m.matchesAllowed(r) {
		platform.Error(w, 403, "Matches need the Inventory management or Infrastructure administration right")
		return
	}
	ctx := r.Context()
	var a, b string
	var conflict bool
	if m.DB.QueryRow(ctx, `SELECT a::text,b::text,conflict FROM inventory_matches WHERE id::text=$1`, r.PathValue("id")).Scan(&a, &b, &conflict) != nil {
		platform.Error(w, 404, "Match not found")
		return
	}
	state := map[string]string{"accept": "accepted", "reject": "rejected"}[in.Decision]
	if _, err := m.DB.Exec(ctx, `UPDATE inventory_matches SET state=$2,decided_by=$3,decided_at=now() WHERE id::text=$1`, r.PathValue("id"), state, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save the decision")
		return
	}
	m.audit(r, "inventory.merge."+in.Decision, a+"+"+b, map[string]any{"a": a, "b": b, "conflict": conflict})
	if err := m.Correlate(ctx); err != nil {
		platform.Error(w, 500, "Could not apply the decision")
		return
	}
	m.bump()
	platform.JSON(w, 200, map[string]string{"state": state})
}

// SplitInput separates facets from a merged asset.
type SplitInput struct {
	Facets []string `json:"facets"`
}

func (m *Module) split(w http.ResponseWriter, r *http.Request) {
	var in SplitInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.matchesAllowed(r) {
		platform.Error(w, 403, "Splitting needs the Inventory management or Infrastructure administration right")
		return
	}
	ctx := r.Context()
	s, err := m.graph(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	ref := r.PathValue("id")
	if s.nodes[ref] == nil {
		ref = s.byKey[ref]
	}
	primary := s.canon(ref)
	if s.nodes[primary] == nil {
		platform.Error(w, 404, "Asset not found")
		return
	}
	split := 0
	for _, f := range in.Facets {
		if s.nodes[f] == nil || s.canon(f) != primary || f == primary {
			continue
		}
		p := pairKey(f, primary)
		if _, err := m.DB.Exec(ctx, `INSERT INTO inventory_matches(id,a,b,state,decided_by,decided_at) VALUES($1,$2,$3,'rejected',$4,now())
 ON CONFLICT(a,b) DO UPDATE SET state='rejected',decided_by=$4,decided_at=now()`, newID(), p[0], p[1], platform.CurrentUser(r).Username); err != nil {
			platform.Error(w, 500, "Could not split")
			return
		}
		// Every other facet of the group may have merged this one too.
		for id, n := range s.nodes {
			if n.primary == primary && id != f {
				q := pairKey(f, id)
				_, _ = m.DB.Exec(ctx, `INSERT INTO inventory_matches(id,a,b,state,decided_by,decided_at) VALUES($1,$2,$3,'rejected',$4,now())
 ON CONFLICT(a,b) DO UPDATE SET state='rejected',decided_by=$4,decided_at=now()`, newID(), q[0], q[1], platform.CurrentUser(r).Username)
			}
		}
		split++
	}
	if split == 0 {
		platform.Error(w, 400, "Name facets merged into this asset")
		return
	}
	m.audit(r, "inventory.split", s.nodes[primary].key, map[string]any{"facets": in.Facets})
	if err := m.Correlate(ctx); err != nil {
		platform.Error(w, 500, "Could not split")
		return
	}
	m.bump()
	platform.JSON(w, 200, map[string]int{"split": split})
}

// importCSV creates or updates manual hardware from CSV (§10.5).
type ImportInput struct {
	CSV    string `json:"csv"`
	DryRun bool   `json:"dryRun"`
}

// ImportResult is what an import did, or would do.
type ImportResult struct {
	Created int           `json:"created"`
	Updated int           `json:"updated"`
	Errors  []ImportError `json:"errors"`
	DryRun  bool          `json:"dryRun"`
}

// ImportError is one refused row.
type ImportError struct {
	Row     int    `json:"row"`
	Message string `json:"message"`
}

var importFields = []string{"name", "kind", "manufacturer", "model", "serial", "assetTag", "supplier", "orderRef", "costCentre", "purchaseDate", "cost", "currency",
	"warrantyEnd", "supportEnd", "endOfLife", "site", "location", "rack", "rackUnit", "lifecycle", "stage", "criticality", "notes", "tags", "description"}

func (m *Module) importCSV(w http.ResponseWriter, r *http.Request) {
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.viewerFor(r).right(RightInventory) {
		platform.Error(w, 403, "Importing needs the Inventory management right")
		return
	}
	if len(in.CSV) == 0 || len(in.CSV) > 2<<20 {
		platform.Error(w, 400, "Send a CSV of up to 2 MiB")
		return
	}
	records, err := csv.NewReader(strings.NewReader(in.CSV)).ReadAll()
	if err != nil || len(records) < 2 {
		platform.Error(w, 400, "The CSV needs a header row and at least one asset")
		return
	}
	if len(records) > 5001 {
		platform.Error(w, 400, "Import up to 5,000 rows at a time")
		return
	}
	header := records[0]
	col := map[string]int{}
	for i, h := range header {
		h = strings.TrimSpace(h)
		if !slices.Contains(importFields, h) {
			platform.Error(w, 400, "Unknown column "+h+"; use "+strings.Join(importFields, ", "))
			return
		}
		col[h] = i
	}
	if _, ok := col["name"]; !ok {
		platform.Error(w, 400, "The CSV needs a name column")
		return
	}
	ctx := r.Context()
	out := ImportResult{Errors: []ImportError{}, DryRun: in.DryRun}
	get := func(rec []string, k string) string {
		if i, ok := col[k]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	s, err := m.graph(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	for i, rec := range records[1:] {
		rowNo := i + 2
		a := Attributes{Manufacturer: get(rec, "manufacturer"), Model: get(rec, "model"), Serial: get(rec, "serial"), AssetTag: get(rec, "assetTag"),
			Supplier: get(rec, "supplier"), OrderRef: get(rec, "orderRef"), CostCentre: get(rec, "costCentre"), PurchaseDate: get(rec, "purchaseDate"), Currency: get(rec, "currency"),
			WarrantyEnd: get(rec, "warrantyEnd"), SupportEnd: get(rec, "supportEnd"), EndOfLife: get(rec, "endOfLife"), Site: get(rec, "site"),
			Location: get(rec, "location"), Rack: get(rec, "rack"), Lifecycle: get(rec, "lifecycle"), Stage: get(rec, "stage"), Notes: get(rec, "notes"),
			Description: get(rec, "description"), Tags: []string{}, Links: []resources.Link{}}
		if t := get(rec, "tags"); t != "" {
			for _, x := range strings.Split(t, ";") {
				if x = strings.TrimSpace(x); x != "" {
					a.Tags = append(a.Tags, x)
				}
			}
		}
		if c := get(rec, "cost"); c != "" {
			f, err := strconv.ParseFloat(c, 64)
			if err != nil {
				out.Errors = append(out.Errors, ImportError{rowNo, "cost is not a number"})
				continue
			}
			a.Cost = &f
		}
		if u := get(rec, "rackUnit"); u != "" {
			a.RackUnit, _ = strconv.Atoi(u)
		}
		if c := get(rec, "criticality"); c != "" {
			a.Criticality, _ = strconv.Atoi(c)
		}
		kind := get(rec, "kind")
		if kind == "" {
			kind = "hardware"
		}
		name := get(rec, "name")
		if name == "" {
			out.Errors = append(out.Errors, ImportError{rowNo, "name is required"})
			continue
		}
		if !slices.Contains([]string{"service", "hardware", "external"}, kind) {
			out.Errors = append(out.Errors, ImportError{rowNo, "kind is service, hardware or external"})
			continue
		}
		if err := a.validate(); err != nil {
			out.Errors = append(out.Errors, ImportError{rowNo, err.Error()})
			continue
		}
		// An existing manual asset with the same asset tag or serial is
		// updated.
		var existing string
		if a.AssetTag != "" || a.Serial != "" {
			_ = m.DB.QueryRow(ctx, `SELECT a.id::text FROM inventory_assets a JOIN inventory_attributes t ON t.asset_id=a.id WHERE a.source IN ('manual','import:csv')
 AND ((t.asset_tag<>'' AND t.asset_tag=$1) OR (t.serial<>'' AND t.serial=$2)) LIMIT 1`, a.AssetTag, a.Serial).Scan(&existing)
		}
		if in.DryRun {
			if existing != "" {
				out.Updated++
			} else {
				out.Created++
			}
			continue
		}
		if existing != "" {
			n := s.nodes[existing]
			if n == nil {
				n = &node{id: existing, key: kind + ":" + existing, kind: kind, name: name, facts: map[string]any{}}
			}
			tx, err := m.DB.Begin(ctx)
			if err != nil {
				platform.Error(w, 500, "Could not import")
				return
			}
			old := m.readAttributes(ctx, existing, n)
			a.OwnerGroup, a.OwnerUser, a.ProjectID = old.OwnerGroup, old.OwnerUser, old.ProjectID
			err = m.writeAttributes(ctx, tx, n, a, platform.CurrentUser(r).Username)
			if err == nil {
				_, err = tx.Exec(ctx, `UPDATE inventory_assets SET name=$2 WHERE id=$1`, existing, name)
			}
			if err == nil {
				err = record(ctx, tx, existing, "user", platform.CurrentUser(r).ID, "attributes", attributeDiff(old, a), "")
			}
			if err == nil {
				err = tx.Commit(ctx)
			} else {
				tx.Rollback(ctx)
			}
			if err != nil {
				out.Errors = append(out.Errors, ImportError{rowNo, "could not update: " + trim(err.Error(), 120)})
				continue
			}
			out.Updated++
			continue
		}
		if _, err := m.createManual(ctx, nil, ManualInput{Kind: kind, Name: name, Attributes: a}, "manual"); err != nil {
			out.Errors = append(out.Errors, ImportError{rowNo, "could not create: " + trim(err.Error(), 120)})
			continue
		}
		out.Created++
	}
	if !in.DryRun {
		m.audit(r, "inventory.import", "inventory", map[string]any{"created": out.Created, "updated": out.Updated, "errors": len(out.Errors)})
		m.bump()
	}
	platform.JSON(w, 200, out)
}
