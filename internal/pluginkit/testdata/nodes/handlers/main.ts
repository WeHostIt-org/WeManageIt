// The handlers of the example node plugin pluginkit's API 7 tests use.

export async function projects(args: { search?: string }) {
  const all = [{ value: "p1", label: "Platform" }, { value: "p2", label: "Billing" }];
  const q = (args.search ?? "").toLowerCase();
  return { options: all.filter((o) => o.label.toLowerCase().includes(q)) };
}

export async function close(input: { items: { json: unknown; parameters: { id: string }; index: number }[] }) {
  return { items: input.items.map((it) => ({ json: { id: it.parameters.id, closed: true }, pairedItem: it.index })) };
}

export async function poll(input: { state?: { seen?: number } }) {
  const seen = input.state?.seen ?? 0;
  return { items: [{ json: { n: seen + 1 } }], state: { seen: seen + 1 } };
}
