package devices

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Remote assistance shares the screen of somebody at a Linux desktop. The
// agent asks them, on their screen, and starts nothing without a yes; the
// screen stays on the device's loopback and is reached through the agent
// and the graphical gateway of Remote Access, by whoever asked and nobody
// else. A session shows on the device as long as it lasts and ends there,
// here, or when its time is up.

// Refused is a device's answer other than ok (agentprotocol.DeviceResponse).
type Refused struct{ State, Code, Message string }

func (e *Refused) Error() string { return e.Message }

// Assist is one session, or the question for it.
type Assist struct {
	ID          string `json:"id"`
	DeviceID    string `json:"deviceId"`
	RequestedBy string `json:"requestedBy"`
	Reason      string `json:"reason"`
	Control     bool   `json:"control"`
	Recorded    bool   `json:"recorded"`
	// Status is asking, active, declined, ended or failed.
	Status string `json:"status"`
	// Person is who answered at the device.
	Person     string     `json:"person"`
	CreatedAt  time.Time  `json:"createdAt"`
	AnsweredAt *time.Time `json:"answeredAt"`
	EndsAt     *time.Time `json:"endsAt"`
	EndedAt    *time.Time `json:"endedAt"`
	Message    string     `json:"message"`
	// Connection opens the screen in Remote Access, for whoever asked
	// while it is active.
	Connection string `json:"connection"`
	byID       string
}

// ConnectionPrefix marks a Remote Access connection that is an assistance
// session.
const ConnectionPrefix = "assist:"

const assistColumns = `id::text,environment_id::text,requested_by,reason,control,recorded,status,person,created_at,answered_at,ends_at,ended_at,message,requested_by_id::text`

func scanAssist(row pgx.Row, u platform.User) (Assist, error) {
	var a Assist
	err := row.Scan(&a.ID, &a.DeviceID, &a.RequestedBy, &a.Reason, &a.Control, &a.Recorded, &a.Status, &a.Person, &a.CreatedAt, &a.AnsweredAt, &a.EndsAt, &a.EndedAt, &a.Message, &a.byID)
	if a.Status == "active" && a.byID == u.ID {
		a.Connection = ConnectionPrefix + a.ID
	}
	return a, err
}

func (m *Module) assists(ctx context.Context, device string, u platform.User) ([]Assist, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+assistColumns+` FROM device_assist WHERE environment_id=$1::uuid ORDER BY created_at DESC LIMIT 20`, device)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Assist{}
	for rows.Next() {
		a, err := scanAssist(rows, u)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// assistProblem is why nobody can be asked now, or "".
func (m *Module) assistProblem(ctx context.Context, s Settings, d Device, caps *agentprotocol.DeviceCapabilities) string {
	switch {
	case !s.Assist:
		return "Remote assistance is off. An administrator turns it on in Devices › Settings"
	case d.State == "waiting" || d.State == "revoked":
		return "The device is not approved"
	case caps == nil:
		return "Read its inventory first, so Core knows what the device can do"
	}
	for _, c := range caps.Commands {
		if c.Command != agentprotocol.DeviceAssistStart {
			continue
		}
		if !c.Enabled {
			return first(c.Reason, "The device does not allow it")
		}
		if !m.reachable(ctx, d.ID) {
			return "The device is not connected now"
		}
		if m.Gateway != nil {
			return m.Gateway(ctx)
		}
		return ""
	}
	return "The device's agent does not offer it"
}

// AssistInput asks somebody to share their screen.
type AssistInput struct {
	Reason  string `json:"reason"`
	Control bool   `json:"control"`
	Record  bool   `json:"record"`
}

func (m *Module) askAssist(w http.ResponseWriter, r *http.Request) {
	d, err := m.find(r, "write")
	if err != nil {
		answer(w, err)
		return
	}
	var in AssistInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	in.Reason = clean(in.Reason, 200)
	s, err := m.settings(ctx)
	if err != nil {
		answer(w, err)
		return
	}
	var caps *agentprotocol.DeviceCapabilities
	if err := m.DB.QueryRow(ctx, `SELECT capabilities FROM devices WHERE environment_id=$1::uuid`, d.ID).Scan(&caps); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		answer(w, err)
		return
	}
	why := m.assistProblem(ctx, s, d, caps)
	switch {
	case m.May == nil || !m.May(ctx, u, d.ID):
		err = &problem{status: 403, text: "You need terminal access to the device to see its screen"}
	case why != "":
		err = clash("%s", why)
	case in.Reason == "":
		err = bad("Say why. The person at the device reads it before they answer")
	case in.Control && !s.AssistControl:
		err = bad("Sessions here only look. An administrator allows control in Devices › Settings")
	case in.Record && s.AssistRecording == "never":
		err = bad("Sessions are not recorded here")
	}
	recorded := in.Record || s.AssistRecording == "always"
	if err == nil && !recorded && m.Records != nil {
		// Remote Access may record every session whatever is chosen here;
		// the question has to say so.
		recorded, err = m.Records(ctx, u, d.ID)
	}
	if err != nil {
		answer(w, err)
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	id := platform.ID()
	_, err = m.DB.Exec(ctx, `INSERT INTO device_assist(id,environment_id,requested_by,requested_by_id,reason,control,recorded,status,created_at) VALUES($1::uuid,$2::uuid,$3,$4::uuid,$5,$6,$7,'asking',$8)`, id, d.ID, u.Username, u.ID, in.Reason, in.Control, recorded, m.now())
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		err = clash("Somebody is already asking for, or sharing, this screen")
	}
	if err == nil {
		// Written before anybody is asked: no session without its record.
		err = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "device.assist.request", d.ID, "success", map[string]any{"session": id, "reason": in.Reason, "control": in.Control, "recorded": recorded}))
		if err != nil {
			m.closeAssist(ctx, id, "failed", "It could not be written to the audit log")
		}
	}
	if err != nil {
		answer(w, err)
		return
	}
	q := agentprotocol.DeviceAssist{ID: id, Requester: clean(u.Username, 100), Reason: in.Reason, Control: in.Control, Recorded: recorded, ConsentSeconds: s.ConsentSeconds, Minutes: s.AssistMinutes}
	go m.ask(context.WithoutCancel(ctx), u, d.ID, q)
	a, err := scanAssist(m.DB.QueryRow(ctx, `SELECT `+assistColumns+` FROM device_assist WHERE id=$1::uuid`, id), u)
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 202, a)
}

// ask puts the question and records the answer.
func (m *Module) ask(ctx context.Context, u platform.User, device string, q agentprotocol.DeviceAssist) {
	actx, cancel := context.WithTimeout(ctx, time.Duration(q.ConsentSeconds)*time.Second+time.Minute)
	defer cancel()
	var st agentprotocol.DeviceAssistState
	err := m.Ask(actx, device, agentprotocol.DeviceAssistStart, q, &st)
	if err == nil && (!st.Active || st.ID != q.ID || st.Port < 1024 || st.Port > 65535 || st.Password == "" || len(st.Password) > 128) {
		err = errors.New("The device's answer makes no sense")
	}
	now := m.now()
	outcome, details := "success", map[string]any{"session": q.ID}
	if err != nil {
		status, message := "failed", clean(err.Error(), 300)
		var no *Refused
		if errors.As(err, &no) && no.State == agentprotocol.DeviceRefused {
			status = "declined"
		}
		outcome, details["reason"] = "refused", message
		m.closeAssist(ctx, q.ID, status, message)
		if status == "failed" {
			m.stopOnDevice(ctx, device, q.ID)
		}
	} else {
		person := clean(st.User, 120)
		details["person"] = person
		tag, e := m.DB.Exec(ctx, `UPDATE device_assist SET status='active',person=$2,port=$3,secret=$4,answered_at=$5,ends_at=$6 WHERE id=$1::uuid AND status='asking'`,
			q.ID, person, st.Port, m.Vault.SealFor("device-assist", q.ID, st.Password), now, now.Add(time.Duration(q.Minutes)*time.Minute))
		if e != nil || tag.RowsAffected() == 0 {
			// Taken back meanwhile: what the device shares ends too.
			m.stopOnDevice(ctx, device, q.ID)
			outcome, details["reason"] = "refused", "It was taken back before the answer"
		}
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "device.assist.answer", Resource: device, Outcome: outcome, Details: details})
}

// closeAssist ends a session's record, once, and forgets its secret.
func (m *Module) closeAssist(ctx context.Context, id, status, message string) bool {
	tag, err := m.DB.Exec(ctx, `UPDATE device_assist SET status=$2,message=$3,ended_at=$4,secret='',port=0 WHERE id=$1::uuid AND status IN ('asking','active')`, id, status, clean(message, 300), m.now())
	if err != nil {
		slog.ErrorContext(ctx, "Devices: an assistance session could not be closed", "session", id, "error", err)
		return false
	}
	if tag.RowsAffected() == 1 && m.Close != nil {
		m.Close(ctx, id, message)
	}
	return tag.RowsAffected() == 1
}

func (m *Module) stopOnDevice(ctx context.Context, device, id string) {
	if m.Ask == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if err := m.Ask(ctx, device, agentprotocol.DeviceAssistStop, map[string]string{"id": id}, nil); err != nil {
		slog.InfoContext(ctx, "Devices: the device was not told that assistance ended; it ends by its own time limit", "device", device, "session", id, "error", err)
	}
}

// session reads a session on a device the caller manages.
func (m *Module) session(r *http.Request) (Assist, error) {
	id := r.PathValue("session")
	if !uuidPattern.MatchString(id) {
		return Assist{}, errGone
	}
	a, err := scanAssist(m.DB.QueryRow(r.Context(), `SELECT `+assistColumns+` FROM device_assist WHERE id=$1::uuid`, id), platform.CurrentUser(r))
	if err != nil {
		return a, err
	}
	if !reach(r, "write")(a.DeviceID) {
		return a, errGone
	}
	return a, nil
}

func (m *Module) serveAssist(w http.ResponseWriter, r *http.Request) {
	a, err := m.session(r)
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, a)
}

func (m *Module) endAssist(w http.ResponseWriter, r *http.Request) {
	a, err := m.session(r)
	u := platform.CurrentUser(r)
	if err == nil && a.byID != u.ID && u.Role != "admin" {
		err = &problem{status: 403, text: "Whoever asked, or an administrator, ends it"}
	}
	if err != nil {
		answer(w, err)
		return
	}
	ctx := r.Context()
	if m.closeAssist(ctx, a.ID, "ended", "Ended by "+u.Username) {
		platform.Audit(m.DB, r, "device.assist.end", a.DeviceID, "success")
		m.stopOnDevice(ctx, a.DeviceID, a.ID)
	}
	m.serveAssist(w, r)
}

func (m *Module) endAll(ctx context.Context, why string) {
	rows, err := m.DB.Query(ctx, `SELECT `+assistColumns+` FROM device_assist WHERE status IN ('asking','active')`)
	if err != nil {
		return
	}
	list := []Assist{}
	for rows.Next() {
		if a, err := scanAssist(rows, platform.User{}); err == nil {
			list = append(list, a)
		}
	}
	rows.Close()
	for _, a := range list {
		if m.closeAssist(ctx, a.ID, "ended", why) {
			go m.stopOnDevice(context.WithoutCancel(ctx), a.DeviceID, a.ID)
		}
	}
}

// expireAssists ends sessions whose time is up, whose question was never
// answered (Core restarted), or that ended at the device.
func (m *Module) expireAssists(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT `+assistColumns+` FROM device_assist WHERE status IN ('asking','active')`)
	if err != nil {
		return err
	}
	list := []Assist{}
	for rows.Next() {
		a, err := scanAssist(rows, platform.User{})
		if err != nil {
			rows.Close()
			return err
		}
		list = append(list, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := m.now()
	for _, a := range list {
		status, why := "", ""
		switch {
		case a.Status == "asking" && now.Sub(a.CreatedAt) > (agentprotocol.MaxAssistConsent+90)*time.Second:
			status, why = "failed", "The device did not answer"
		case a.Status == "active" && a.EndsAt != nil && !now.Before(*a.EndsAt):
			status, why = "ended", "Its time was up"
		case a.Status == "active" && m.reachable(ctx, a.DeviceID):
			rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			var st agentprotocol.DeviceAssistState
			err := m.Ask(rctx, a.DeviceID, agentprotocol.DeviceAssistRead, map[string]string{"id": a.ID}, &st)
			cancel()
			if err == nil && !st.Active {
				status, why = "ended", ended(st.Ended)
			}
		}
		if status != "" && m.closeAssist(ctx, a.ID, status, why) {
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "system", Action: "device.assist.end", Resource: a.DeviceID, Outcome: "success", Details: map[string]any{"session": a.ID, "reason": why}})
			go m.stopOnDevice(ctx, a.DeviceID, a.ID)
		}
	}
	return nil
}

func ended(code string) string {
	switch code {
	case "stopped":
		return "The person at the device ended it"
	case "closed":
		return "The screen was closed"
	case "time":
		return "Its time was up"
	case "requested":
		return "It was ended"
	}
	return "The device stopped sharing"
}

// Viewer is what Remote Access needs to open an active session's screen.
type Viewer struct {
	Name     string
	DeviceID string
	Port     int
	Password string
	Control  bool
	Recorded bool
	Until    time.Time
}

// View resolves a session for whoever asked for it, while it is active. It
// is also the live check of an open viewer. Everybody else is told it does
// not exist.
func (m *Module) View(ctx context.Context, u platform.User, id string) (Viewer, error) {
	id = strings.TrimPrefix(id, ConnectionPrefix)
	if !uuidPattern.MatchString(id) {
		return Viewer{}, errGone
	}
	var v Viewer
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT e.name,s.environment_id::text,s.port,s.secret,s.control,s.recorded,s.ends_at FROM device_assist s JOIN environments e ON e.id=s.environment_id JOIN agents a ON a.id=s.environment_id AND a.approved AND NOT a.revoked
 WHERE s.id=$1::uuid AND s.requested_by_id::text=$2 AND s.status='active' AND s.ends_at>$3 AND (SELECT assist AND (assist_control OR NOT s.control) FROM device_settings)`, id, u.ID, m.now()).
		Scan(&v.Name, &v.DeviceID, &v.Port, &sealed, &v.Control, &v.Recorded, &v.Until)
	if errors.Is(err, pgx.ErrNoRows) {
		return Viewer{}, errGone
	}
	if err != nil {
		return Viewer{}, err
	}
	if m.May == nil || !m.May(ctx, u, v.DeviceID) {
		return Viewer{}, errGone
	}
	if v.Password, _, err = m.Vault.OpenFor("device-assist", id, sealed); err != nil {
		return Viewer{}, errors.New("The session's password could not be opened")
	}
	return v, nil
}

// Missing says whether an error of View means that there is no such
// session for the person, rather than that it could not be read.
func Missing(err error) bool { return errors.Is(err, errGone) }

// Asset is what Inventory records about a device's life.
type Asset struct {
	DeviceID  string `json:"deviceId"`
	Device    string `json:"device"`
	Ownership string `json:"ownership"`
	User      string `json:"user"`
	// AssetID opens the device in Inventory, where these are edited; empty
	// until Inventory has collected it.
	AssetID      string   `json:"assetId"`
	Owner        string   `json:"owner"`
	Lifecycle    string   `json:"lifecycle"`
	AssetTag     string   `json:"assetTag"`
	Supplier     string   `json:"supplier"`
	CostCentre   string   `json:"costCentre"`
	PurchaseDate string   `json:"purchaseDate"`
	Cost         *float64 `json:"cost"`
	Currency     string   `json:"currency"`
	WarrantyEnd  string   `json:"warrantyEnd"`
	SupportEnd   string   `json:"supportEnd"`
	EndOfLife    string   `json:"endOfLife"`
	// Warranty is ended, ending (within the days of the settings), covered
	// or unknown.
	Warranty string `json:"warranty"`
	Links    int    `json:"links"`
}

// Assets is the asset report.
type Assets struct {
	WarrantyDays int     `json:"warrantyDays"`
	Items        []Asset `json:"items"`
}

func warranty(end, today string, days int) string {
	if end == "" {
		return "unknown"
	}
	if end < today {
		return "ended"
	}
	t, err := time.Parse(time.DateOnly, today)
	if err == nil && end <= t.AddDate(0, 0, days).Format(time.DateOnly) {
		return "ending"
	}
	return "covered"
}

func (m *Module) serveAssets(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, err := m.settings(ctx)
	if err != nil {
		answer(w, err)
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,e.name,COALESCE(d.ownership,'company'),COALESCE(u.username,''),COALESCE(i.id::text,''),COALESCE(g.name,o.username,''),COALESCE(t.lifecycle,''),COALESCE(t.asset_tag,''),COALESCE(t.supplier,''),COALESCE(t.cost_centre,''),
 COALESCE(t.purchase_date::text,''),t.cost::float8,COALESCE(t.currency,''),COALESCE(t.warranty_end::text,''),COALESCE(t.support_end::text,''),COALESCE(t.end_of_life::text,''),'',COALESCE((SELECT jsonb_array_length(l.links) FROM resource_metadata l WHERE l.kind='environment' AND l.id=a.id::text),0)
 FROM agents a JOIN environments e ON e.id=a.id AND e.kind<>'kubernetes' LEFT JOIN devices d ON d.environment_id=a.id LEFT JOIN users u ON u.id=d.user_id
 LEFT JOIN inventory_assets i ON i.key='server:'||a.id::text AND i.tenant_id=0 LEFT JOIN inventory_attributes t ON t.asset_id=i.id LEFT JOIN users o ON o.id=t.owner_user LEFT JOIN iam_groups g ON g.id=t.owner_group
 WHERE NOT a.revoked ORDER BY lower(e.name),a.id`)
	if err != nil {
		answer(w, err)
		return
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Asset])
	if err != nil {
		answer(w, err)
		return
	}
	see := reach(r, "read")
	out := Assets{WarrantyDays: s.WarrantyDays, Items: []Asset{}}
	today := m.now().Format(time.DateOnly)
	for _, a := range all {
		if see(a.DeviceID) {
			a.Warranty = warranty(a.WarrantyEnd, today, s.WarrantyDays)
			out.Items = append(out.Items, a)
		}
	}
	platform.JSON(w, 200, out)
}
