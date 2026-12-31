package advertising

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// People review ads before they run: comments with a place on the picture,
// a yes or a no, and tasks in Work for what is left to do.

// taskKey is how a task in Work is called.
var taskKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,19}-[0-9]{1,9}$`)

// Comment is one on a picture or video.
type Comment struct {
	ID string `json:"id"`
	// X and Y are its place, 0 to 1 from the top left; null for the whole.
	X    *float64  `json:"x"`
	Y    *float64  `json:"y"`
	Text string    `json:"text"`
	By   string    `json:"by"`
	At   time.Time `json:"at"`
	// DoneBy settled it.
	DoneBy string `json:"doneBy"`
	// Task is the key of its task in Work, such as ADS-12.
	Task string `json:"task"`
	Mine bool   `json:"mine"`
}

// Review is where an ad's review stands.
type Review struct {
	// State is none, asked, approved or changes.
	State    string     `json:"state"`
	By       string     `json:"by"`
	At       *time.Time `json:"at"`
	Note     string     `json:"note"`
	Comments []Comment  `json:"comments"`
}

func (m *Module) readReview(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.review(r)
}

func (m *Module) review(r *http.Request) (Review, error) {
	ctx, id := r.Context(), r.PathValue("id")
	out := Review{State: "none", Comments: []Comment{}}
	if _, err := m.asset(ctx, id); err != nil {
		return out, err
	}
	err := m.DB.QueryRow(ctx, `SELECT state,who,at,note FROM advertising_reviews WHERE asset_id=$1`, id).Scan(&out.State, &out.By, &out.At, &out.Note)
	if err != nil && !missing(err) {
		return out, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,x,y,text,who,at,done_by,task,who_id=$2 FROM advertising_comments WHERE asset_id=$1 ORDER BY at,id`, id, platform.CurrentUser(r).ID)
	out.Comments, err = collect(rows, err, func(r pgx.CollectableRow, c *Comment) error {
		return r.Scan(&c.ID, &c.X, &c.Y, &c.Text, &c.By, &c.At, &c.DoneBy, &c.Task, &c.Mine)
	})
	return out, err
}

// ReviewInput asks for a review or answers one.
type ReviewInput struct {
	// State is asked, approved, changes or none.
	State string `json:"state"`
	Note  string `json:"note"`
}

func (m *Module) saveReview(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	in, ok := input[ReviewInput](w, r)
	if !ok {
		return raw{}, nil
	}
	a, err := m.asset(ctx, id)
	if err != nil {
		return nil, err
	}
	switch in.State {
	case "none", "asked":
	case "approved", "changes":
		// Whoever made it does not wave it through.
		if in.State == "approved" && a.makerID == platform.CurrentUser(r).ID && !m.manages(r) {
			return nil, denied("Someone else has to approve what you made")
		}
	default:
		return nil, bad("A review is asked, approved, changes or none")
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO advertising_reviews(asset_id,state,who,at,note,tenant_id) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(asset_id) DO UPDATE SET state=$2,who=$3,at=$4,note=$5`,
		id, in.State, who(r), m.now(), block(in.Note, 1000), owner(ctx)); err != nil {
		return nil, err
	}
	m.history(ctx, id, who(r), map[string]string{"none": "Review Ended", "asked": "Review Asked", "approved": "Approved", "changes": "Changes Asked"}[in.State], nil)
	if in.State == "asked" {
		m.tell(ctx, "advertising-review-"+id, "info", who(r)+" Asks for a Review of "+a.Name, firstOf(block(in.Note, 1000), "Open it in the Creative Library, under Advertising."), nil)
	}
	return m.review(r)
}

func (m *Module) addComment(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	in, ok := input[Comment](w, r)
	if !ok {
		return raw{}, nil
	}
	if _, err := m.asset(ctx, id); err != nil {
		return nil, err
	}
	if in.Text = block(in.Text, 5000); in.Text == "" {
		return nil, bad("Write the comment")
	}
	if (in.X == nil) != (in.Y == nil) || in.X != nil && !(*in.X >= 0 && *in.X <= 1 && *in.Y >= 0 && *in.Y <= 1) {
		return nil, bad("A comment's place is on the picture")
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM advertising_comments WHERE asset_id=$1`, id).Scan(&n); err != nil {
		return nil, err
	}
	if n >= 500 {
		return nil, conflict("There are 500 comments already. Remove some first")
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO advertising_comments(id,asset_id,x,y,text,who,who_id,at,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, platform.ID(), id, in.X, in.Y, in.Text, who(r), platform.CurrentUser(r).ID, m.now(), owner(ctx)); err != nil {
		return nil, err
	}
	return m.review(r)
}

// CommentChange settles a comment, or links its task in Work.
type CommentChange struct {
	Done *bool   `json:"done"`
	Task *string `json:"task"`
}

func (m *Module) changeComment(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("comment")
	in, ok := input[CommentChange](w, r)
	if !ok {
		return raw{}, nil
	}
	if in.Done != nil {
		by := ""
		if *in.Done {
			by = who(r)
		}
		if err := m.oneComment(ctx, `UPDATE advertising_comments SET done_by=$3 WHERE id::text=$1 AND asset_id::text=$2`, id, r.PathValue("id"), by); err != nil {
			return nil, err
		}
	}
	if in.Task != nil {
		task := strings.ToUpper(line(*in.Task, 40))
		if task != "" && !taskKey.MatchString(task) {
			return nil, bad("A task in Work has a key such as ADS-12")
		}
		if err := m.oneComment(ctx, `UPDATE advertising_comments SET task=$3 WHERE id::text=$1 AND asset_id::text=$2`, id, r.PathValue("id"), task); err != nil {
			return nil, err
		}
	}
	return m.review(r)
}

func (m *Module) oneComment(ctx context.Context, sql string, args ...any) error {
	tag, err := m.DB.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		err = errMissing
	}
	return err
}

func (m *Module) removeComment(_ http.ResponseWriter, r *http.Request) (any, error) {
	if err := m.oneComment(r.Context(), `DELETE FROM advertising_comments WHERE id::text=$1 AND asset_id::text=$2 AND (who_id=$3 OR $4)`, r.PathValue("comment"), r.PathValue("id"), platform.CurrentUser(r).ID, m.manages(r)); err != nil {
		return nil, err
	}
	return m.review(r)
}
