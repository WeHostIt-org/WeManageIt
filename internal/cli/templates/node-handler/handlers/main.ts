// Handlers of a node operation. Types of ctx and the inputs are in
// wmi-plugin.d.ts, next to this file.
import type { NodeContext, NodeInput, NodeOutput, OptionsInput, OptionsOutput } from "./wmi-plugin.d.ts";

const api = "https://api.example.com/v1";

// projects fills the Project dropdown, searched as you type. Core adds the
// Credential to requests to api.example.com; this code never sees it.
export async function projects(input: OptionsInput, _ctx: NodeContext): Promise<OptionsOutput> {
  const r = await fetch(`${api}/projects?q=${encodeURIComponent(input.search)}`);
  if (!r.ok) throw new Error(`The service answered ${r.status}`);
  const body = (await r.json()) as { projects: { id: string; name: string }[] };
  return { options: body.projects.map((p) => ({ value: p.id, label: p.name })) };
}

// archive runs once per node run with up to 100 items, each with its own
// parameters.
export async function archive(input: NodeInput<{ project: string }>, _ctx: NodeContext): Promise<NodeOutput> {
  const items = [];
  for (const it of input.items) {
    const r = await fetch(`${api}/projects/${encodeURIComponent(it.parameters.project)}/archive`, { method: "POST" });
    if (!r.ok) throw new Error(`Archiving ${it.parameters.project}: the service answered ${r.status}`);
    items.push({ json: { project: it.parameters.project, archived: true }, pairedItem: it.index });
  }
  return { items };
}
