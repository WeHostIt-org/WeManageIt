package flows

import (
	"context"

	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// consume makes a Flow's run a consumer of secrets: its definition with its
// steps and sub-Flows decides where their values go.
func (m *Module) consume(ctx context.Context, job string, p plan) (context.Context, error) {
	var updatedBy, user string
	_ = m.DB.QueryRow(ctx, `SELECT updated_by FROM flows WHERE id::text=$1`, p.FlowID).Scan(&updatedBy)
	_ = m.DB.QueryRow(ctx, `SELECT actor_id::text FROM jobs WHERE id::text=$1`, job).Scan(&user)
	return sharedvalues.Begin(ctx, job, sharedvalues.Consumer{Kind: "flow", ID: p.FlowID, Name: p.Name, Print: definitionPrint(p),
		User: platform.User{ID: user}, Editors: m.editors(ctx, Flow{ID: p.FlowID, UpdatedBy: updatedBy}, p)})
}

// definitionPrint is the print of what a plan does. Where nodes stand and
// what is written next to them does not count.
func definitionPrint(p plan) string {
	graphs := map[string]Graph{}
	for path, g := range p.SubGraphs {
		graphs[path] = bare(g)
	}
	var graph Graph
	if p.Graph != nil {
		graph = bare(*p.Graph)
	}
	return sharedvalues.Print(p.Root, p.Steps, p.Subflows, graph, graphs)
}

func bare(g Graph) Graph {
	g.Summary, g.Description, g.PinData, g.Notes, g.Groups = "", "", nil, nil, nil
	nodes := make([]Node, len(g.Nodes))
	for i, n := range g.Nodes {
		n.Position, n.Settings.Notes = [2]float64{}, ""
		nodes[i] = n
	}
	g.Nodes = nodes
	return g
}
