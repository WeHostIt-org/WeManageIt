package mailcow

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

// ImportInput creates mailboxes from CSV with a header row naming columns:
// email (required), name, quota (MiB), password, active (1/0) and
// force_pw_update (1/0). Rows without a password get a generated one.
// DryRun checks the rows without creating anything.
type ImportInput struct {
	CSV    string `json:"csv"`
	DryRun bool   `json:"dryRun"`
}

// ImportRow is one row's outcome: created, ready (dry run), exists or
// failed. Password is a generated password, shown only in this answer.
type ImportRow struct {
	Line     int    `json:"line"`
	Email    string `json:"email"`
	Status   string `json:"status"`
	Error    string `json:"error"`
	Password string `json:"password,omitempty"`
}

func password() string {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func (m *Module) importMailboxes(w http.ResponseWriter, r *http.Request) {
	c, s, ok := m.connected(w, r)
	if !ok {
		return
	}
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reader := csv.NewReader(strings.NewReader(in.CSV))
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		platform.Error(w, 400, "Paste CSV with a header row, such as email,name,quota")
		return
	}
	col := map[string]int{}
	for i, h := range header {
		col[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, bom)))] = i
	}
	if _, ok := col["email"]; !ok {
		platform.Error(w, 400, "The header needs an email column")
		return
	}
	get := func(rec []string, name string) string {
		if i, ok := col[name]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	existing := map[string]bool{}
	if boxes, err := c.List(r.Context(), "get/mailbox/all"); err == nil {
		for _, b := range boxes {
			if u, ok := b["username"].(string); ok {
				existing[strings.ToLower(u)] = true
			}
		}
	} else {
		apiError(w, err, nil)
		return
	}
	out := []ImportRow{}
	created := 0
	for line := 2; ; line++ {
		rec, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if len(out) == 500 {
			platform.Error(w, 400, "Import up to 500 mailboxes at a time")
			return
		}
		row := ImportRow{Line: line}
		if err != nil {
			row.Status, row.Error = "failed", "Invalid CSV: "+err.Error()
			out = append(out, row)
			continue
		}
		row.Email = strings.ToLower(get(rec, "email"))
		local, domain, found := strings.Cut(row.Email, "@")
		quota := get(rec, "quota")
		switch {
		case !found || !emailPattern.MatchString(row.Email):
			row.Status, row.Error = "failed", "Not an email address"
		case existing[row.Email]:
			row.Status = "exists"
		case quota != "" && func() bool { n, err := strconv.Atoi(quota); return err != nil || n < 0 }():
			row.Status, row.Error = "failed", "Quota is a number of MiB"
		}
		if row.Status != "" {
			out = append(out, row)
			continue
		}
		existing[row.Email] = true
		if in.DryRun {
			row.Status = "ready"
			out = append(out, row)
			continue
		}
		pw := get(rec, "password")
		generated := pw == ""
		if generated {
			pw = password()
		}
		attr := map[string]any{"local_part": local, "domain": domain, "name": get(rec, "name"), "password": pw, "password2": pw,
			"active": orDefault(get(rec, "active"), "1"), "force_pw_update": orDefault(get(rec, "force_pw_update"), "0")}
		if quota != "" {
			attr["quota"] = quota
		}
		if _, err := c.Post(r.Context(), "add/mailbox", attr); err != nil {
			row.Status, row.Error = "failed", err.Error()
		} else {
			row.Status = "created"
			created++
			if generated {
				row.Password = pw
			}
		}
		out = append(out, row)
	}
	if !in.DryRun {
		platform.Audit(m.DB, r, "mailcow.import", s.ID, strconv.Itoa(created)+" created")
	}
	platform.JSON(w, 200, out)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// PasswordInput sets a new generated password on each mailbox, optionally
// requiring the user to change it at next login.
type PasswordInput struct {
	Items       []string `json:"items"`
	ForceChange bool     `json:"forceChange"`
	Confirm     string   `json:"confirm"`
}

// PasswordResult is one mailbox's new password, shown only in this answer.
type PasswordResult struct {
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	Error    string `json:"error"`
}

func (m *Module) resetPasswords(w http.ResponseWriter, r *http.Request) {
	c, s, ok := m.connected(w, r)
	if !ok {
		return
	}
	var in PasswordInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !validItems(in.Items) || len(in.Items) > 200 {
		platform.Error(w, 400, "Name 1 to 200 mailboxes")
		return
	}
	if strings.TrimSpace(in.Confirm) != strconv.Itoa(len(in.Items)) {
		platform.Error(w, 400, "Type "+strconv.Itoa(len(in.Items))+" to confirm; their current passwords stop working")
		return
	}
	out := make([]PasswordResult, 0, len(in.Items))
	for _, u := range in.Items {
		pw := password()
		force := "0"
		if in.ForceChange {
			force = "1"
		}
		res := PasswordResult{Username: u}
		if _, err := c.Post(r.Context(), "edit/mailbox", map[string]any{"items": []string{u}, "attr": map[string]any{"password": pw, "password2": pw, "force_pw_update": force}}); err != nil {
			res.Error = err.Error()
		} else {
			res.Password = pw
		}
		out = append(out, res)
	}
	platform.Audit(m.DB, r, "mailcow.passwords", s.ID+":"+strings.Join(first(in.Items, 20), ","), "success")
	platform.JSON(w, 200, out)
}

// bom starts CSV files saved by some spreadsheets.
var bom = string(rune(0xFEFF))
