package advertising

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/ai"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// AI is what the workspace asks of the AI area: its helpers, under the
// person's own permissions, keys and limits.
type AI interface {
	Help(ctx context.Context, c ai.HelperCall) (ai.HelperResult, error)
	Draw(ctx context.Context, c ai.DrawCall) ([]llm.Image, error)
	ImageMakers(ctx context.Context, u platform.User) []ai.ImageMaker
	Speak(ctx context.Context, c ai.SpeakCall) (llm.Image, error)
	Speakers(ctx context.Context, u platform.User) []ai.Speaker
}

// refusal is an answer a person can act on.
type refusal struct {
	status  int
	message string
}

func (e *refusal) Error() string { return e.message }

func bad(format string, args ...any) error { return &refusal{400, fmt.Sprintf(format, args...)} }
func conflict(format string, args ...any) error {
	return &refusal{409, fmt.Sprintf(format, args...)}
}
func denied(format string, args ...any) error { return &refusal{403, fmt.Sprintf(format, args...)} }

var errMissing = &refusal{404, "Not found"}

// changedMeanwhile answers for a save made from an older copy.
var changedMeanwhile = &refusal{409, "Someone changed this meanwhile. Load it again, then make your change"}

// words turns a cause into what a person reads, and says whether it is
// theirs to know.
func words(err error) (int, string) {
	var x *refusal
	var n *networkError
	var a *ai.Refusal
	switch {
	case errors.As(err, &x):
		return x.status, x.message
	case missing(err):
		return 404, "Not found"
	case errors.Is(err, errSignIn):
		return 409, "Someone has to sign in to the network again, under Connections"
	case errors.As(err, &n):
		return 502, n.Error()
	case errors.As(err, &a):
		return 403, capital(a.Error())
	}
	return 500, "Something went wrong in WeManageIt"
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// raw is an answer a handler has already written.
type raw struct{}

// at makes a handler of a function that returns its answer. The person needs
// level on at least one ad account; "" needs nothing here.
func (m *Module) at(level string, f func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if level != "" {
			has, err := m.best(r)
			if err != nil {
				platform.Error(w, 500, "Could not check what you may do")
				return
			}
			if rank(has) < rank(level) {
				platform.Error(w, 403, "This needs "+level+" access to an ad account")
				return
			}
		}
		out, err := f(w, r)
		if err != nil {
			status, message := words(err)
			if status == 500 {
				slog.ErrorContext(r.Context(), "Advertising: a request failed", "path", r.Pattern, "error", err)
			}
			platform.Error(w, status, message)
			return
		}
		if _, done := out.(raw); done {
			return
		}
		if out == nil {
			out = map[string]bool{"ok": true}
		}
		platform.JSON(w, 200, out)
	}
}

// best is the highest level the request's person has on any account.
// Someone who manages Advertising is an admin before the first account.
func (m *Module) best(r *http.Request) (string, error) {
	if m.manages(r) {
		return "admin", nil
	}
	levels, err := m.levels(r)
	best := ""
	if m.holds(r, ReadRight) {
		best = "viewer"
	}
	for _, l := range levels {
		if rank(l) > rank(best) {
			best = l
		}
	}
	return best, err
}

// account is an account in use the person has at least a level on.
func (m *Module) account(r *http.Request, id, level string) (Account, error) {
	list, err := m.readable(r)
	if err != nil {
		return Account{}, err
	}
	i := slices.IndexFunc(list, func(a Account) bool { return a.ID == id })
	if i < 0 {
		return Account{}, &refusal{404, "Ad account not found"}
	}
	if rank(list[i].Level) < rank(level) {
		return Account{}, denied("This needs %s access to %s", level, list[i].Name)
	}
	return list[i], nil
}

// input reads a request's body. A false second value means it was answered.
func input[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	ok := platform.Decode(w, r, &v)
	return v, ok
}

func who(r *http.Request) string { return platform.CurrentUser(r).Username }

// numberOf reads a whole number of the address within bounds.
func numberOf(r *http.Request, name string, usual, low, high int) (int, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return usual, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < low || n > high {
		return 0, bad("%s is %d to %d", name, low, high)
	}
	return n, nil
}

// line is one line of text of at most n characters; block keeps its line
// breaks.
func line(s string, n int) string { return clip(strings.Join(strings.Fields(s), " "), n) }

func block(s string, n int) string {
	rows := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i := range rows {
		rows[i] = clip(rows[i], n)
	}
	s = strings.TrimSpace(strings.Join(rows, "\n"))
	if x := []rune(s); len(x) > n {
		s = string(x[:n])
	}
	return s
}

// lines tidies a list: trimmed, without empty or repeated entries.
func lines(list []string, most, length int) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range list {
		s = line(s, length)
		if s == "" || seen[strings.ToLower(s)] || len(out) == most {
			continue
		}
		seen[strings.ToLower(s)] = true
		out = append(out, s)
	}
	return out
}

func asJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("null")
	}
	return b
}

// fromAI reads the JSON object in a model's answer, with or without a code
// fence and words around it.
func fromAI(s string, v any) error {
	a, b := strings.IndexByte(s, '{'), strings.LastIndexByte(s, '}')
	if a < 0 || b < a || json.Unmarshal([]byte(s[a:b+1]), v) != nil {
		return &refusal{502, "AI answered something that could not be read. Try again"}
	}
	return nil
}

// ask sends one question to AI for the request's person.
func (m *Module) ask(ctx context.Context, u platform.User, feature, node, system, prompt string, most int, files ...ai.HelperFile) (ai.HelperResult, error) {
	if m.AI == nil {
		return ai.HelperResult{}, &refusal{503, "AI is not available here"}
	}
	res, err := m.AI.Help(ctx, ai.HelperCall{User: u, Feature: "advertising." + feature, Node: node, Capability: "propose", System: system,
		Prompt: func(bool) string { return prompt }, MaxTokens: most, Files: files})
	if err != nil {
		if errors.Is(err, ai.ErrRefused) {
			return res, err
		}
		return res, &refusal{502, "AI could not answer: " + clip(err.Error(), 300)}
	}
	return res, nil
}

func day(t time.Time) string { return t.Format(time.DateOnly) }
