package business

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Private details are sealed with the master key, one value for a person.
// Only the person and those with the HR records right open them. Every
// opening by someone else asks for a reason, and the person sees who it was.

const (
	privatePurpose = "business.private"
	bankPurpose    = "business.bank"
)

// Bank is where someone is paid.
type Bank struct {
	Holder string `json:"holder"`
	Name   string `json:"name"`
	// Number is an IBAN or an account number, with what the country needs.
	Number string `json:"number"`
}

// PrivateInput are someone's private details.
type PrivateInput struct {
	Address  string `json:"address"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	Birthday string `json:"birthday"`
	// Emergency is who to call.
	EmergencyName     string `json:"emergencyName"`
	EmergencyRelation string `json:"emergencyRelation"`
	EmergencyPhone    string `json:"emergencyPhone"`
	Bank              Bank   `json:"bank"`
	// IDNumber is a social insurance or tax number.
	IDNumber string `json:"idNumber"`
	// Notes, such as medical ones, are written by HR. The person reads them.
	Notes string `json:"notes"`
	// Revision is the one a change was made from; 0 for the first.
	Revision int `json:"revision"`
}

// Private are someone's private details, opened.
type Private struct {
	PrivateInput
	// NewBank is a change of bank details that waits for a second person.
	NewBank *Bank  `json:"newBank"`
	BankBy  string `json:"bankBy"`
	// Pay is what their jobs pay, by job.
	Pay map[string]Pay `json:"pay"`
}

// OpenInput says why someone opens private details.
type OpenInput struct {
	Reason string `json:"reason"`
}

// BankAnswer accepts or refuses new bank details.
type BankAnswer struct {
	Accept bool `json:"accept"`
}

// View is one opening of someone's private details.
type View struct {
	By     string    `json:"by"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// Views are the last times someone's private details were opened.
type Views struct {
	Views []View `json:"views"`
}

func (p *PrivateInput) check() error {
	var err error
	if p.Address, err = block("The address", p.Address, 500); err != nil {
		return err
	}
	if p.Notes, err = block("The notes", p.Notes, 5000); err != nil {
		return err
	}
	if err = tidyAll(tidy{"The email address", &p.Email, 254}, tidy{"The phone number", &p.Phone, 60}, tidy{"The birthday", &p.Birthday, 20}, tidy{"The emergency contact", &p.EmergencyName, 120}, tidy{"The relation", &p.EmergencyRelation, 60},
		tidy{"The emergency phone number", &p.EmergencyPhone, 60}, tidy{"The account holder", &p.Bank.Holder, 120}, tidy{"The bank", &p.Bank.Name, 120}, tidy{"The account number", &p.Bank.Number, 80}, tidy{"The identity number", &p.IDNumber, 60}); err != nil {
		return err
	}
	if err = checkEmail(p.Email); err != nil {
		return err
	}
	return checkDay("The birthday", p.Birthday)
}

// readPrivate opens someone's details. Someone without any has empty ones.
func (m *Module) readPrivate(ctx context.Context, q querier, person string) (Private, error) {
	p := Private{Pay: map[string]Pay{}}
	var id, details, bank string
	err := q.QueryRow(ctx, `SELECT id::text,details,bank,bank_by,revision FROM business_private WHERE tenant_id=$1 AND person_id=$2`, owner(ctx), person).Scan(&id, &details, &bank, &p.BankBy, &p.Revision)
	if err != nil && err != pgx.ErrNoRows {
		return p, err
	}
	if err == nil {
		revision := p.Revision
		if err = m.unseal(privatePurpose, id, details, &p.PrivateInput); err != nil {
			return p, err
		}
		p.Revision = revision
		if bank != "" {
			p.NewBank = &Bank{}
			if err = m.unseal(bankPurpose, id, bank, p.NewBank); err != nil {
				return p, err
			}
		}
	}
	rows, err := q.Query(ctx, `SELECT id::text,pay FROM business_jobs WHERE tenant_id=$1 AND person_id=$2 AND pay<>''`, owner(ctx), person)
	if err != nil {
		return p, err
	}
	var job, pay string
	_, err = pgx.ForEachRow(rows, []any{&job, &pay}, func() error {
		var v Pay
		err := m.unseal(payPurpose, job, pay, &v)
		p.Pay[job] = v
		return err
	})
	return p, err
}

// writePrivate seals someone's details. With newBank, that is what waits.
func (m *Module) writePrivate(ctx context.Context, tx pgx.Tx, person, by string, in PrivateInput, newBank *Bank, bankBy string) error {
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO business_private(tenant_id,id,person_id,revision) VALUES($1,$2,$3,0) ON CONFLICT(person_id) DO UPDATE SET person_id=excluded.person_id RETURNING id::text`, owner(ctx), platform.ID(), person).Scan(&id)
	if err != nil {
		return err
	}
	revision := in.Revision
	in.Revision = 0
	details, err := m.seal(privatePurpose, id, in)
	if err != nil {
		return err
	}
	bank := ""
	if newBank != nil {
		if bank, err = m.seal(bankPurpose, id, newBank); err != nil {
			return err
		}
	} else {
		bankBy = ""
	}
	tag, err := tx.Exec(ctx, `UPDATE business_private SET details=$3,bank=$4,bank_by=$5,bank_at=CASE WHEN $4='' THEN NULL ELSE COALESCE(bank_at,now()) END,updated_by=$6,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND revision=$7`, owner(ctx), id, details, bank, bankBy, by, revision)
	if err == nil && tag.RowsAffected() == 0 {
		err = errChanged
	}
	return err
}

// changedDetails names what differs, for the audit trail, which never holds
// the values.
func changedDetails(a, b PrivateInput) []string {
	out := []string{}
	for _, x := range []struct {
		name string
		same bool
	}{{"address", a.Address == b.Address}, {"email", a.Email == b.Email}, {"phone", a.Phone == b.Phone}, {"birthday", a.Birthday == b.Birthday}, {"emergency contact", a.EmergencyName == b.EmergencyName && a.EmergencyPhone == b.EmergencyPhone && a.EmergencyRelation == b.EmergencyRelation},
		{"bank details", a.Bank == b.Bank}, {"identity number", a.IDNumber == b.IDNumber}, {"notes", a.Notes == b.Notes}} {
		if !x.same {
			out = append(out, x.name)
		}
	}
	return out
}

func (m *Module) openPrivate(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[OpenInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The reason", &in.Reason, 200}); err != nil {
		return nil, err
	}
	if len(in.Reason) < 3 {
		return nil, bad("Say why you open these details. The person sees it")
	}
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var out Private
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// Written down before anyone sees anything.
		if err := m.viewed(ctx, tx, r, p, in.Reason); err != nil {
			return err
		}
		out, err = m.readPrivate(ctx, tx, p.ID)
		return err
	})
}

func (m *Module) savePrivate(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PrivateInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if p.UserID == platform.CurrentUser(r).ID {
		return nil, conflict("Change your own details on My Page")
	}
	return m.changePrivate(r, p, in, false)
}

// changePrivate saves details; mine says that the person does it.
func (m *Module) changePrivate(r *http.Request, p Person, in PrivateInput, mine bool) (any, error) {
	ctx := r.Context()
	var out Private
	waits := false
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		before, err := m.readPrivate(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		newBank, by := before.NewBank, before.BankBy
		if mine {
			in.Notes = before.Notes
			if in.Bank != before.Bank {
				// Money goes where this says: someone else looks at it first.
				if newBank == nil || in.Bank != *newBank {
					bank := in.Bank
					newBank, by, waits = &bank, who(r), true
				}
				in.Bank = before.Bank
			}
		} else if in.Bank != before.Bank {
			newBank = nil
		}
		changed := changedDetails(before.PrivateInput, in)
		if waits {
			changed = append(changed, "new bank details, to be checked")
		}
		if len(changed) == 0 {
			if in.Revision != before.Revision {
				return errChanged
			}
			out = before
			return nil
		}
		if err = m.writePrivate(ctx, tx, p.ID, who(r), in, newBank, by); err != nil {
			return err
		}
		if err = audit(ctx, tx, r, "business.private.update", p.Name, nil, map[string]any{"changed": changed}); err != nil {
			return err
		}
		out, err = m.readPrivate(ctx, tx, p.ID)
		return err
	})
	if err == nil && waits {
		m.tellBank(ctx, p)
	}
	return out, err
}

// answerBank accepts or refuses new bank details. It is never the person,
// nor whoever wrote them.
func (m *Module) answerBank(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[BankAnswer](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		d, err := m.readPrivate(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if d.NewBank == nil {
			return conflict("No new bank details wait for an answer")
		}
		if p.UserID == platform.CurrentUser(r).ID || d.BankBy == who(r) {
			return &refusal{403, "Someone else has to check your bank details"}
		}
		action := "business.bank.refuse"
		if in.Accept {
			d.Bank, action = *d.NewBank, "business.bank.accept"
		}
		if err = m.writePrivate(ctx, tx, p.ID, who(r), d.PrivateInput, nil, ""); err != nil {
			return err
		}
		return audit(ctx, tx, r, action, p.Name, nil, nil)
	})
	if err != nil {
		return nil, err
	}
	n := Note{"business.bank", "Your new bank details were refused", "Your pay still goes to the account you had. Ask who looks after HR what was wrong.", "/#Business%20my%20page"}
	if in.Accept {
		n.Title, n.Body = "Your new bank details were accepted", "Your next pay goes to the new account."
	}
	return nil, m.tellPerson(ctx, m.DB, p.ID, n)
}

func (m *Module) views(ctx context.Context, person string) (Views, error) {
	rows, err := m.DB.Query(ctx, `SELECT by_name,reason,at FROM business_views WHERE tenant_id=$1 AND person_id=$2 ORDER BY at DESC LIMIT 100`, owner(ctx), person)
	if err != nil {
		return Views{}, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[View])
	return Views{append([]View{}, list...)}, err
}

func (m *Module) listViews(_ http.ResponseWriter, r *http.Request) (any, error) {
	p, err := m.personByID(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return m.views(r.Context(), p.ID)
}

func (m *Module) readMyPrivate(_ http.ResponseWriter, r *http.Request) (any, error) {
	p, err := m.myself(r.Context(), m.DB, r)
	if err != nil {
		return nil, err
	}
	return m.readPrivate(r.Context(), m.DB, p.ID)
}

func (m *Module) saveMyPrivate(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PrivateInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	p, err := m.myself(r.Context(), m.DB, r)
	if err != nil {
		return nil, err
	}
	return m.changePrivate(r, p, in, true)
}

// tellHolders sends a note to everyone who holds a right, but not to the
// account it is about. A note that cannot be sent stops nothing.
func (m *Module) tellHolders(ctx context.Context, right, but string, n Note) {
	list, err := m.holders(ctx, right)
	if err != nil || m.Tell == nil {
		return
	}
	for _, a := range slices.DeleteFunc(list, func(a string) bool { return a == but }) {
		_ = m.Tell(context.WithoutCancel(ctx), a, n)
	}
}

// dayCount writes a number of days: "1 day", "2.5 days".
func dayCount(n float64) string {
	s := strconv.FormatFloat(n, 'f', -1, 64)
	if s == "1" {
		return "1 day"
	}
	return s + " days"
}

// tellBank tells HR that new bank details wait for a check.
func (m *Module) tellBank(ctx context.Context, p Person) {
	m.tellHolders(ctx, HRRecords, p.UserID, Note{"business.bank", p.Name + " changed their bank details", "Check with them in person or by phone, then accept or refuse the change.", "/#Business%20directory?person=" + p.ID})
}
