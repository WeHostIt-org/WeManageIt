package procedures

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
	"wemanageit/internal/modules/jobs"
)

func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) (result error) {
	var p plan
	if json.Unmarshal(raw, &p) != nil || len(p.Stages) == 0 {
		return errors.New("Invalid procedure snapshot")
	}
	parent := jobs.ExecutionID(ctx)
	if parent == "" {
		return errors.New("Procedure execution identity unavailable")
	}
	// On any failure, cancel pending children and request cancellation of running children.
	defer func() {
		if result != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := m.Jobs.CancelChildren(cleanup, parent); err != nil {
				fmt.Fprintln(out, "Child cancellation could not be confirmed; inspect child executions.")
			}
		}
	}()
	var version int
	var author, actor string
	if err := m.DB.QueryRow(ctx, `SELECT version,owner_id::text FROM procedures WHERE id=$1`, p.ProcedureID).Scan(&version, &author); err != nil || version != p.Version {
		return errors.New("Procedure changed or was deleted before execution; submit a new run")
	}
	// Whoever started the run (a person, a Schedule's or webhook's owner)
	// and the last author must still be allowed every step themselves.
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE(actor_id::text,'') FROM jobs WHERE id::text=$1`, parent).Scan(&actor); err != nil {
		return errors.New("Procedure execution identity unavailable")
	}
	if err := m.mayRun(ctx, p.Operations, actor, author); err != nil {
		return err
	}
	for index, stage := range p.Stages {
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Fprintf(out, "Stage %d/%d: %s (%d operations).\n", index+1, len(p.Stages), stage.Name, len(stage.Actions))
		children, err := m.Jobs.EnqueueStage(ctx, parent, index, stage.Actions)
		if err != nil {
			return fmt.Errorf("Stage %s could not be queued: %w", stage.Name, err)
		}
		for _, child := range children {
			fmt.Fprintf(out, "Queued %s: %s [%s].\n", child.Kind, child.Label, child.ID)
		}
		if err = m.waitStage(ctx, parent, index, out); err != nil {
			return err
		}
		fmt.Fprintf(out, "Stage %s completed.\n", stage.Name)
	}
	fmt.Fprintln(out, "All stages completed.")
	return nil
}
func (m *Module) waitStage(ctx context.Context, parent string, index int, out io.Writer) error {
	timer := time.NewTicker(m.Jobs.PollInterval)
	defer timer.Stop()
	reported := map[string]bool{}
	for {
		children, err := m.Jobs.Children(ctx, parent)
		if err != nil {
			return errors.New("Could not read child executions")
		}
		pending, failed := false, false
		for _, child := range children {
			if child.StageIndex == nil || *child.StageIndex != index {
				continue
			}
			if child.State == "pending" || child.State == "running" {
				pending = true
				continue
			}
			if !reported[child.ID] {
				fmt.Fprintf(out, "%s: %s [%s].\n", child.Label, child.State, child.ID)
				reported[child.ID] = true
			}
			if child.State != "succeeded" {
				failed = true
			}
		}
		if !pending {
			if failed {
				return errors.New("Stage did not succeed; later stages were not started")
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
}
