package secrets

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

// Naming a secret in a Stack, a container or config files puts its value on
// a Server, where whoever may open the Server can read it. So a secret that
// needs a second administrator to be revealed needs one here as well: the
// person asks, another administrator agrees to these secrets at this place,
// and the person saves again.

// disclosureSchema is migration 9: who may not answer a request.
const disclosureSchema = `
ALTER TABLE secret_admin_requests ADD COLUMN excluded text[] NOT NULL DEFAULT '{}';
INSERT INTO module_migrations VALUES('secrets',9);`

const discloseKind = "disclose"

// second lists which of the secrets need a second administrator. names are
// Shared Configuration names or bao:// references; visible variables and
// names that do not exist need nobody.
func (m *Module) second(ctx context.Context, q querier, s Settings, names []string) ([]string, error) {
	if strictness(s) == 0 || len(names) == 0 {
		return nil, nil
	}
	var secret []string
	if err := q.QueryRow(ctx, `SELECT COALESCE(array_agg(name),'{}') FROM stack_values WHERE name=ANY($1) AND (secret OR reference)`, names).Scan(&secret); err != nil {
		return nil, err
	}
	var production, known []string
	if err := q.QueryRow(ctx, `SELECT COALESCE(array_agg(ref) FILTER(WHERE production),'{}'),COALESCE(array_agg(ref),'{}') FROM secret_inventory WHERE source IN ('shared','reference') AND gone_at IS NULL AND ref=ANY($1)`, names).Scan(&production, &known); err != nil {
		return nil, err
	}
	// The same place in the backend named directly is the same secret.
	var behind map[string]bool
	out := []string{}
	held, err := m.secondCredentials(ctx, q, s, names)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if held[n] || strings.HasPrefix(n, "$secret:") {
			// The inventory does not know what another backend keeps, so it
			// cannot be told from a production secret.
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
			continue
		}
		direct := secretref.Is(n)
		if slices.Contains(out, n) || !direct && !slices.Contains(secret, n) {
			continue
		}
		need := s.SecondApprover || slices.Contains(production, n)
		if !need && direct {
			if behind == nil {
				var err error
				if behind, err = m.productionReferences(ctx, q); err != nil {
					return nil, err
				}
			}
			// One the inventory does not know cannot be told from a
			// production secret.
			need = !slices.Contains(known, n) || behind[plainRef(n)]
		}
		if need {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

// secondCredentials are the Credentials in names (sharedvalues.CredentialName)
// that need a second administrator.
func (m *Module) secondCredentials(ctx context.Context, q querier, s Settings, names []string) (map[string]bool, error) {
	ids, prefix := []string{}, sharedvalues.CredentialName("")
	for _, n := range names {
		if id, ok := strings.CutPrefix(n, prefix); ok {
			ids = append(ids, id)
		}
	}
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	var list []string
	if err := q.QueryRow(ctx, `SELECT COALESCE(array_agg(ref),'{}') FROM secret_inventory WHERE source='credential' AND gone_at IS NULL AND ref=ANY($1) AND ($2 OR production)`, ids, s.SecondApprover).Scan(&list); err != nil {
		return nil, err
	}
	for _, id := range list {
		out[prefix+id] = true
	}
	return out, nil
}

func plainRef(s string) string {
	if r, err := secretref.Parse(s); err == nil {
		return r.String()
	}
	return s
}

// productionReferences are the places in backends that production secrets
// of Shared Configuration are kept at.
func (m *Module) productionReferences(ctx context.Context, q querier) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT v.value FROM stack_values v JOIN secret_inventory s ON s.source='shared' AND s.ref=v.name AND s.gone_at IS NULL AND s.production WHERE v.reference`)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := map[string]bool{}
	for _, sealed := range list {
		if plain, err := m.Vault.Open(sealed); err == nil {
			out[plainRef(plain)] = true
		}
	}
	return out, err
}

// approverSchema is migration 11: the same for reveals, and a request to
// let people who are no administrators ask for values.
const approverSchema = `
ALTER TABLE secret_requests ADD COLUMN excluded text[] NOT NULL DEFAULT '{}';
ALTER TABLE secret_settings_requests ADD COLUMN granted_reveals boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('secrets',11);`

// grantors are the people who gave a person their access to a secret: who
// created or approved the grant, and who put them in the group that has it.
// They do not count as somebody else when that person needs an approval. An
// administrator needs no grant, so nobody gave them theirs.
func grantors(ctx context.Context, q querier, userID string, secrets []string) ([]string, error) {
	var out []string
	err := q.QueryRow(ctx, `WITH g AS (SELECT g.* FROM secret_access_grants g JOIN secret_inventory s ON s.id=g.secret_id WHERE s.source IN ('shared','reference') AND s.ref=ANY($1) AND g.state='active' AND g.principal_kind||':'||g.principal_id=ANY($2))
 SELECT COALESCE(array_agg(DISTINCT id),'{}') FROM (SELECT created_by AS id FROM g UNION ALL SELECT u.id::text FROM g JOIN users u ON u.username=g.approver
 UNION ALL SELECT t.approved_by FROM g JOIN secret_targets t ON t.kind='grant' AND t.ref=g.id UNION ALL SELECT u.id::text FROM g JOIN secret_targets t ON t.kind='grant' AND t.ref=g.id JOIN users u ON u.username=t.approver
 UNION ALL SELECT u.id::text FROM g JOIN iam_group_members x ON g.principal_kind='group' AND x.group_id::text=g.principal_id AND x.user_id::text=$3 JOIN users u ON u.username=x.added_by) x WHERE id<>'' AND id<>$3 AND NOT EXISTS(SELECT 1 FROM users WHERE id::text=$3 AND role='admin')`,
		secrets, principals(ctx, q, userID), userID).Scan(&out)
	return out, err
}

// Unapproved says why something cannot be saved yet.
type Unapproved struct{ Text string }

func (e Unapproved) Error() string { return e.Text }

// Waiting is for sharedvalues.Waiting.
func (e Unapproved) Waiting() bool { return true }

// disclosed answers sharedvalues.Disclosed: whether a person may put these
// secrets at a place now. Without the approval it needs it asks for it, and
// answers an error that says so. An approval is for these secrets at this
// place and for content, a print of what gets them there, and is used up by
// the first save.
func (m *Module) disclosed(ctx context.Context, u platform.User, names []string, place, content, reason string) error {
	_, _, err := m.disclosing(ctx, u, names, place, content, reason, "")
	return err
}

// disclosing is disclosed, and answers which secrets needed the approval
// and who gave it. note is added to what the approver reads.
func (m *Module) disclosing(ctx context.Context, u platform.User, names []string, place, content, reason, note string) (need []string, approver string, err error) {
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return nil, "", errors.New("Could not read the secrets settings")
	}
	need, err = m.second(ctx, m.DB, s, names)
	if err != nil {
		return nil, "", errors.New("Could not check which secrets need a second administrator")
	}
	if len(need) == 0 {
		return nil, "", nil
	}
	if u.ID == "" {
		return nil, "", Unapproved{"A second administrator has to agree to " + strings.Join(need, ", ") + ", so a person has to save this"}
	}
	target := place + ": " + strings.Join(need, ", ")
	if content != "" {
		target += " #" + content
	}
	if approver, ok := m.agreed(ctx, u.ID, discloseKind, target); ok {
		return need, approver, platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, Action: "secret.disclose", Resource: place, Outcome: "success", Category: "change", Details: map[string]any{"references": need, "approver": approver}})
	}
	excluded, err := grantors(ctx, m.DB, u.ID, need)
	if err != nil {
		return nil, "", errors.New("Could not check who gave the access")
	}
	if reason == "" {
		reason = "Saving " + place
	}
	_, err = m.askAs(ctx, u, excluded, discloseKind, reason, target, "Use secrets in "+place, "The values of "+strings.Join(need, ", ")+" are then put there. Whoever may open that place can read them. The approval is for what they want to save now, and for one save."+space(note), "secret.disclose",
		func(tx pgx.Tx, action, resource string) error {
			return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, Action: action, Resource: place, Outcome: "success", Category: "change", Details: map[string]any{"references": need, "reason": reason}})
		})
	again := fmt.Sprintf("Save the same again within %d minutes after the approval.", s.RevealMinutes)
	switch {
	case errors.Is(err, errPending):
		return nil, "", Unapproved{"Another administrator was asked to agree to " + strings.Join(need, ", ") + " here and has not answered. " + again}
	case errors.Is(err, errNobody):
		return nil, "", Unapproved{"A second administrator has to agree to " + strings.Join(need, ", ") + " here, and nobody else can"}
	case err != nil:
		return nil, "", errors.New("Could not ask for approval")
	}
	return nil, "", Unapproved{"Another administrator has to agree to " + strings.Join(need, ", ") + " here. They were asked under Approvals. " + again}
}

// placeName words a place for people, and always the same way.
func (m *Module) placeName(ctx context.Context, at sharedvalues.Place) string {
	server := at.Server
	_ = m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, at.Server).Scan(&server)
	switch {
	case at.List != "":
		return "the value list of the workspace " + at.List
	case at.Stack != "":
		return "the Stack " + at.Stack + " on " + server
	case at.Container != "":
		return "the container " + at.Container + " on " + server
	}
	return server
}

func space(note string) string {
	if note == "" {
		return ""
	}
	return " " + note
}

// disclosedAt is for something that is saved. Saved for a consumer, the
// approval is kept as an agreement with it: saving or running the same again
// asks nobody, and what runs then is checked against it (handover).
func (m *Module) disclosedAt(ctx context.Context, u platform.User, names []string, at sharedvalues.Place) error {
	place := m.placeName(ctx, at)
	if at.For == nil {
		return m.disclosed(ctx, u, names, place, at.Content, "")
	}
	c := *at.For
	var kept []string
	if err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT COALESCE(array_agg(name),'{}') FROM secret_handovers WHERE consumer=$1 AND print=$2 AND name=ANY($3)`, consumerKey(c), c.Print, names).Scan(&kept); err != nil {
		return errors.New("Could not check the approvals")
	}
	names = slices.DeleteFunc(slices.Clone(names), func(n string) bool { return slices.Contains(kept, n) })
	need, approver, err := m.disclosing(ctx, u, names, place, c.Print, "", c.Note)
	if err != nil || len(need) == 0 {
		return err
	}
	return pgx.BeginFunc(tenant.AsPlatform(ctx), m.DB, func(tx pgx.Tx) error {
		return m.keepAgreement(tenant.AsPlatform(ctx), tx, handoverAsk{consumerKey(c), c.Print, need, consumerTitle(c)}, u.Username, approver, "Saving "+place)
	})
}

// mayDisclose is disclosed for a request, which it answers when not.
func (m *Module) mayDisclose(w http.ResponseWriter, r *http.Request, names []string, place, content, reason string) bool {
	err := m.disclosed(r.Context(), platform.CurrentUser(r), names, place, content, reason)
	if err != nil {
		platform.Error(w, 409, err.Error())
	}
	return err == nil
}
