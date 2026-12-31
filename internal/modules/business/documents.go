package business

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Documents about someone, such as a contract or a work permit, are sealed
// with the master key.

const (
	documentPurpose = "business.document"
	mostDocument    = 10 << 20
	mostDocuments   = 200
)

// DocumentInput is what is written about a document.
type DocumentInput struct {
	Name string `json:"name"`
	// EndsOn is the last day it is valid, or empty.
	EndsOn string `json:"endsOn"`
	// Visible lets the person read it on their own page.
	Visible bool `json:"visible"`
	// Signing asks the person to sign it.
	Signing bool `json:"signing"`
	// FileName, FileType and File (base64) are the file. A change without
	// a file keeps the one there is.
	FileName string `json:"fileName"`
	FileType string `json:"fileType"`
	File     []byte `json:"file"`
}

// Document is a document about someone, without its file.
type Document struct {
	ID       string `json:"id"`
	PersonID string `json:"personId"`
	Person   string `json:"person"`
	Name     string `json:"name"`
	FileName string `json:"fileName"`
	FileType string `json:"fileType"`
	Size     int    `json:"size"`
	EndsOn   string `json:"endsOn"`
	Visible  bool   `json:"visible"`
	// Signing asks for a signature. SignedAt, SignedName and Digest say who
	// signed what and when.
	Signing    bool       `json:"signing"`
	SignedAt   *time.Time `json:"signedAt"`
	SignedName string     `json:"signedName"`
	Digest     string     `json:"digest"`
	AddedBy    string     `json:"addedBy"`
	AddedAt    time.Time  `json:"addedAt"`
}

// Documents are someone's documents, or those that end soon.
type Documents struct {
	Documents []Document `json:"documents"`
}

// SignInput is a signature: the full name, typed.
type SignInput struct {
	Name string `json:"name"`
	// Digest is that of the file they read.
	Digest string `json:"digest"`
}

const documentColumns = `d.id::text,d.person_id::text,p.name,d.name,d.file_name,d.file_type,d.size,COALESCE(d.ends_on::text,''),d.visible,d.signing,d.signed_at,d.signed_name,d.digest,d.created_by,d.created_at FROM business_documents d JOIN business_people p ON p.id=d.person_id`

func (m *Module) documents(ctx context.Context, q querier, where string, args ...any) ([]Document, error) {
	rows, err := q.Query(ctx, `SELECT `+documentColumns+` WHERE d.tenant_id=$1 `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Document])
	return append([]Document{}, list...), err
}

func (m *Module) listDocuments(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	list, err := m.documents(ctx, m.DB, `AND d.person_id=$2 ORDER BY d.created_at DESC`, p.ID)
	return Documents{list}, err
}

// listEnding are the documents that end within so many days, or have ended,
// of people who have not left.
func (m *Module) listEnding(_ http.ResponseWriter, r *http.Request) (any, error) {
	days, err := number(r, "days", 90, 0, 730)
	if err != nil {
		return nil, err
	}
	list, err := m.documents(r.Context(), m.DB, `AND d.ends_on<=$2::date+$3::int AND (p.left_on IS NULL OR p.left_on>=$2::date) ORDER BY d.ends_on,lower(p.name) LIMIT 1000`, m.today(), days)
	return Documents{list}, err
}

var fileTypes = map[string]string{".pdf": "application/pdf", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".txt": "text/plain; charset=utf-8",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document", ".odt": "application/vnd.oasis.opendocument.text", ".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"}

func (d *DocumentInput) check(added bool) error {
	if err := tidyAll(tidy{"The name", &d.Name, 160}, tidy{"The name of the file", &d.FileName, 200}); err != nil {
		return err
	}
	if d.Name == "" {
		return bad("Give the document a name")
	}
	if err := checkDay("The last day", d.EndsOn); err != nil {
		return err
	}
	if d.Signing && !d.Visible {
		return bad("A document that is to be signed has to be shown to the person")
	}
	if len(d.File) == 0 {
		if added {
			return bad("Choose a file")
		}
		return nil
	}
	if len(d.File) > mostDocument {
		return bad("A file is at most 10 MB")
	}
	d.FileName = path.Base(strings.ReplaceAll(d.FileName, `\`, "/"))
	if d.FileType = fileTypes[strings.ToLower(path.Ext(d.FileName))]; d.FileType == "" {
		return bad("A document is a PDF, a picture, text, or a Word, Excel or OpenDocument file")
	}
	return nil
}

func (m *Module) saveDocument(w http.ResponseWriter, r *http.Request) (any, error) {
	var in DocumentInput
	if !platform.DecodeLimit(w, r, &in, mostDocument*4/3+64<<10) {
		return answered{}, nil
	}
	ctx, id := r.Context(), r.PathValue("document")
	if err := in.check(id == ""); err != nil {
		return nil, err
	}
	var out Document
	asked := false
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		person := r.PathValue("id")
		var before *Document
		if id != "" {
			list, err := m.documents(ctx, tx, `AND d.id::text=$2 FOR UPDATE OF d`, id)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				return pgx.ErrNoRows
			}
			before, person = &list[0], list[0].PersonID
			if before.SignedAt != nil && (len(in.File) > 0 || in.Name != before.Name || !in.Signing) {
				return conflict("It is signed, so its name and file stay. Add the new version as another document")
			}
		}
		p, err := m.personByID(ctx, tx, person)
		if err != nil {
			return err
		}
		if before == nil {
			id = platform.ID()
			var n int
			if err = tx.QueryRow(ctx, `SELECT count(*) FROM business_documents WHERE tenant_id=$1 AND person_id=$2`, owner(ctx), p.ID).Scan(&n); err != nil {
				return err
			}
			if n >= mostDocuments {
				return conflict("A person has at most %d documents", mostDocuments)
			}
		}
		if err = m.putDocument(ctx, tx, id, p.ID, who(r), in, before == nil); err != nil {
			return err
		}
		list, err := m.documents(ctx, tx, `AND d.id::text=$2`, id)
		if err != nil {
			return err
		}
		out = list[0]
		asked = in.Signing && (before == nil || !before.Signing)
		if before == nil {
			return audit(ctx, tx, r, "business.document.add", p.Name, nil, out)
		}
		return audit(ctx, tx, r, "business.document.update", p.Name, before, out)
	})
	if err == nil && asked {
		m.askToSign(ctx, out)
	}
	return out, err
}

func (m *Module) askToSign(ctx context.Context, d Document) {
	_ = m.tellPerson(ctx, m.DB, d.PersonID, Note{"business.document", "Please sign: " + d.Name, "Read it on your own page, then type your name to sign.", "/#Business%20my%20page"})
}

// putDocument writes a checked document.
func (m *Module) putDocument(ctx context.Context, tx pgx.Tx, id, person, by string, in DocumentInput, added bool) error {
	if len(in.File) == 0 {
		_, err := tx.Exec(ctx, `UPDATE business_documents SET name=$3,reminded=CASE WHEN ends_on IS DISTINCT FROM NULLIF($4,'')::date THEN NULL ELSE reminded END,ends_on=NULLIF($4,'')::date,visible=$5,signing=$6,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), id, in.Name, in.EndsOn, in.Visible, in.Signing)
		return err
	}
	if m.Vault == nil {
		return fmt.Errorf("business: no vault")
	}
	sum := sha256.Sum256(in.File)
	sealed := []byte(m.Vault.SealBytesFor(documentPurpose, id, in.File))
	sql := `INSERT INTO business_documents(tenant_id,id,name,ends_on,visible,signing,file_name,file_type,size,digest,body,person_id,created_by) VALUES($1,$2::uuid,$3,NULLIF($4,'')::date,$5,$6,$7,$8,$9,$10,$11,$12,$13)`
	args := []any{owner(ctx), id, in.Name, in.EndsOn, in.Visible, in.Signing, in.FileName, in.FileType, len(in.File), hex.EncodeToString(sum[:]), sealed, person, by}
	if !added {
		sql = `UPDATE business_documents SET name=$3,ends_on=NULLIF($4,'')::date,visible=$5,signing=$6,file_name=$7,file_type=$8,size=$9,digest=$10,body=$11,reminded=NULL,updated_at=now() WHERE tenant_id=$1 AND id=$2::uuid`
		args = args[:11]
	}
	_, err := tx.Exec(ctx, sql, args...)
	return err
}

// sendDocument answers with a document's file. HR reads every one, and the
// person those that are shown to them.
func (m *Module) sendDocument(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := m.documents(ctx, m.DB, `AND d.id::text=$2`, r.PathValue("document"))
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, pgx.ErrNoRows
	}
	d := list[0]
	account, err := accountOf(ctx, m.DB, d.PersonID)
	if err != nil {
		return nil, err
	}
	u := platform.CurrentUser(r)
	if mine := account == u.ID; mine && !d.Visible || !mine && !m.may(r, HRRecords) {
		return nil, pgx.ErrNoRows
	} else if !mine {
		if err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO business_views(tenant_id,id,person_id,by_account,by_name,reason) VALUES($1,$2,$3,$4,$5,$6)`, owner(ctx), platform.ID(), d.PersonID, u.ID, u.Username, "Document: "+d.Name); err != nil {
				return err
			}
			return audit(ctx, tx, r, "business.document.open", d.Person, nil, map[string]string{"document": d.Name})
		}); err != nil {
			return nil, err
		}
	}
	b, err := m.documentFile(ctx, m.DB, d.ID)
	if err != nil {
		return nil, err
	}
	return sendFile(w, plainName(d.FileName), d.FileType, b)
}

func (m *Module) documentFile(ctx context.Context, q querier, id string) ([]byte, error) {
	var sealed []byte
	if err := q.QueryRow(ctx, `SELECT body FROM business_documents WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), id).Scan(&sealed); err != nil {
		return nil, err
	}
	if m.Vault == nil {
		return nil, fmt.Errorf("business: no vault")
	}
	return m.Vault.OpenBytesFor(documentPurpose, id, string(sealed))
}

func (m *Module) deleteDocument(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		list, err := m.documents(ctx, tx, `AND d.id::text=$2 FOR UPDATE OF d`, r.PathValue("document"))
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return pgx.ErrNoRows
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_documents WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), list[0].ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.document.delete", list[0].Person, list[0], nil)
	})
}

// signDocument is the person signing: their name, the moment, the address
// they did it from and the digest of the file.
func (m *Module) signDocument(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[SignInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"Your name", &in.Name, 120}); err != nil {
		return nil, err
	}
	ctx := r.Context()
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	d, err := m.sign(ctx, p, r.PathValue("document"), in, platform.ClientIP(r), func(tx pgx.Tx, d Document) error {
		return audit(ctx, tx, r, "business.document.sign", p.Name, nil, map[string]string{"document": d.Name, "digest": d.Digest})
	})
	return d, err
}

// sign writes someone's signature, and has record write it down.
func (m *Module) sign(ctx context.Context, p Person, id string, in SignInput, address string, record func(pgx.Tx, Document) error) (Document, error) {
	var d Document
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		list, err := m.documents(ctx, tx, `AND d.id::text=$2 AND d.person_id=$3 AND d.visible FOR UPDATE OF d`, id, p.ID)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return pgx.ErrNoRows
		}
		d = list[0]
		if !d.Signing || d.SignedAt != nil {
			return conflict("It does not wait for your signature")
		}
		if !strings.EqualFold(in.Name, p.Name) {
			return bad("Type your name as it is in the directory: %s", p.Name)
		}
		if in.Digest != d.Digest {
			return conflict("The document changed since you read it. Read it again, then sign")
		}
		if _, err = tx.Exec(ctx, `UPDATE business_documents SET signed_at=$3,signed_name=$4,signed_from=$5,updated_at=now() WHERE tenant_id=$1 AND id=$2`, owner(ctx), d.ID, m.now(), in.Name, address); err != nil {
			return err
		}
		if list, err = m.documents(ctx, tx, `AND d.id::text=$2`, d.ID); err != nil {
			return err
		}
		d = list[0]
		return record(tx, d)
	})
	if err == nil {
		m.tellHolders(ctx, HRRecords, p.UserID, Note{"business.document", p.Name + " signed " + d.Name, "", "/#Business%20directory?person=" + p.ID})
	}
	return d, err
}

// remindDocuments tells HR, and the person where they may see it, that a
// document ends soon.
func (m *Module) remindDocuments(ctx context.Context) error {
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil || len(s.Remind) == 0 || m.Tell == nil {
		return err
	}
	list, err := m.documents(ctx, m.DB, `AND d.ends_on BETWEEN $2::date AND $2::date+$3::int AND (p.left_on IS NULL OR p.left_on>=$2::date) ORDER BY d.ends_on LIMIT 1000`, m.today(), s.Remind[0])
	if err != nil {
		return err
	}
	today, _ := time.Parse(time.DateOnly, m.today())
	for _, d := range list {
		ends, _ := time.Parse(time.DateOnly, d.EndsOn)
		left := int(ends.Sub(today).Hours() / 24)
		step := s.Remind[0]
		for _, n := range s.Remind {
			if left <= n {
				step = n
			}
		}
		tag, err := m.DB.Exec(ctx, `UPDATE business_documents SET reminded=$3 WHERE tenant_id=$1 AND id=$2 AND (reminded IS NULL OR reminded>$3)`, owner(ctx), d.ID, step)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		when := "ends in " + dayCount(float64(left))
		if left == 0 {
			when = "ends today"
		}
		m.tellHolders(ctx, HRRecords, "", Note{"business.document", d.Name + " of " + d.Person + " " + when, "", "/#Business%20directory?person=" + d.PersonID})
		if d.Visible {
			if err = m.tellPerson(ctx, m.DB, d.PersonID, Note{"business.document", "Your " + d.Name + " " + when, "Tell who looks after HR when you have a new one.", "/#Business%20my%20page"}); err != nil {
				return err
			}
		}
	}
	return nil
}

// plainName is a file's name that is safe in a header.
func plainName(name string) string {
	return strings.Map(func(c rune) rune {
		if c < 32 || c > 126 || strings.ContainsRune(`"\;%`, c) {
			return '_'
		}
		return c
	}, name)
}
