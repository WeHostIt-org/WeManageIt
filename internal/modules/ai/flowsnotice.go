package ai

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The one-time Flows notice (docs/AI.md#flows): after an upgrade, Flows'
// AI Credentials follow the policy until an administrator answers. A
// scheduled or webhook Flow would stop without anyone watching, so while
// the choice is pending and Flows use AI Credentials, an instance health
// warning names the Flows and the people whose Flows need Use AI.

// NoticeFlow is a Flow that uses an AI Credential.
type NoticeFlow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	SavedBy string `json:"savedBy"`
	// HTTPRequest says an HTTP Request (or other generic) node uses the AI
	// Credential: that node is refused whatever the answer, since AI
	// Credentials serve AI nodes only.
	HTTPRequest bool `json:"httpRequest"`
}

// FlowUse is a Flow whose nodes (of NodeTypes) use AI Credentials, as the
// Flows module reports it (definitions are sealed).
type FlowUse struct {
	ID, Name, SavedBy string
	NodeTypes         []string
}

// NoticePerson is someone whose Flows use AI Credentials and who lacks the
// Use AI right (ai.use), so those Flows stop until it is granted.
type NoticePerson struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

// FlowsNotice lists what the pending choice affects.
type FlowsNotice struct {
	Flows  []NoticeFlow   `json:"flows"`
	People []NoticePerson `json:"people"`
}

// aiNode says a node type's credential slots take AI Credentials through
// the policy: the AI group's nodes (ai.agent, ai.llm, ai.embeddings and
// the rest).
func aiNode(t string) bool { return strings.HasPrefix(t, "ai.") }

// flowsNotice finds the Flows using AI Credentials, and their authors who
// lack Use AI.
func (m *Module) flowsNotice(ctx context.Context) (FlowsNotice, error) {
	out := FlowsNotice{Flows: []NoticeFlow{}, People: []NoticePerson{}}
	ids := []string{}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM connection_resources WHERE tenant_id=$1 AND type LIKE 'ai\_%'`, tid(ctx))
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		return out, rows.Err()
	}
	if m.FlowUses == nil {
		return out, nil
	}
	uses, err := m.FlowUses(ctx, ids)
	if err != nil {
		return out, err
	}
	authors := []string{}
	for _, u := range uses {
		f := NoticeFlow{ID: u.ID, Name: u.Name, SavedBy: u.SavedBy}
		for _, t := range u.NodeTypes {
			if !aiNode(t) {
				f.HTTPRequest = true
			}
		}
		out.Flows = append(out.Flows, f)
		if f.SavedBy != "" && !slices.Contains(authors, f.SavedBy) {
			authors = append(authors, f.SavedBy)
		}
	}
	for _, name := range authors {
		var id string
		if m.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1 AND status<>'deleted'`, name).Scan(&id) != nil {
			continue
		}
		if m.HasRight == nil || !m.HasRight(ctx, id, RightUse) {
			out.People = append(out.People, NoticePerson{ID: id, Username: name})
		}
	}
	return out, nil
}

// noticeAlertKey is the instance health alert for the pending choice.
const noticeAlertKey = "ai.flows.notice"

// CheckFlowsNotice raises or resolves the instance health warning for the
// pending Flows choice. Core runs it at start and every hour, and after
// the choice is answered.
func (m *Module) CheckFlowsNotice(ctx context.Context) error {
	if m.Alert == nil {
		return nil
	}
	p, err := m.policy(ctx, nil)
	if err != nil {
		return err
	}
	if p.FlowsNotice != "pending" {
		return m.Alert(ctx, false, "", "")
	}
	n, err := m.flowsNotice(ctx)
	if err != nil {
		return err
	}
	if len(n.Flows) == 0 {
		return m.Alert(ctx, false, "", "")
	}
	names := make([]string, 0, len(n.Flows))
	refused := 0
	for _, f := range n.Flows {
		names = append(names, f.Name)
		if f.HTTPRequest {
			refused++
		}
	}
	msg := fmt.Sprintf("%d Flows use AI Credentials (%s), and their AI calls follow the AI policy until an administrator answers the Flows notice in Artificial Intelligence → Policy; scheduled and webhook runs stop when the policy refuses them. Each Flow's author also needs the Use AI right (ai.use).",
		len(n.Flows), strings.Join(clipNames(names, 10), ", "))
	if len(n.People) > 0 {
		people := make([]string, 0, len(n.People))
		for _, p := range n.People {
			people = append(people, p.Username)
		}
		msg += fmt.Sprintf(" Without it now: %s.", strings.Join(clipNames(people, 10), ", "))
	}
	if refused > 0 {
		msg += fmt.Sprintf(" %d of them use an AI Credential in an HTTP Request or other generic node, which is refused: use an AI node instead.", refused)
	}
	return m.Alert(ctx, true, "AI Flows notice is waiting", msg)
}

func clipNames(names []string, n int) []string {
	if len(names) <= n {
		return names
	}
	return append(slices.Clone(names[:n]), fmt.Sprintf("and %d more", len(names)-n))
}

// WatchFlowsNotice runs CheckFlowsNotice now and every hour until ctx ends.
func (m *Module) WatchFlowsNotice(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		_ = m.CheckFlowsNotice(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
