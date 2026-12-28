// The Compose Stacks landing: a list, never a new Stack's editor.
// tests/browse-first.mjs opens the editor from it in a browser.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import type { Environment } from "../../lib/api";
import { deployText, stateText } from "./landing";
import type { StackStatus } from "./filters";
import Stacks from "./Stacks";

(globalThis as { location?: unknown }).location ??= { hash: "" };
const edge = {
  id: "s1",
  name: "edge",
  endpoint: "agent://s1",
  tags: [],
  kind: "docker",
} as unknown as Environment;
const page = (only?: string) =>
  renderToStaticMarkup(
    <Stacks environments={[edge]} onTerminal={() => {}} only={only} />,
  );

test("Compose Stacks opens on the list, without an editor", () => {
  const out = page();
  assert.match(out, /aria-label="Saved Stacks"/);
  assert.match(out, /Loading Stacks…/);
  assert.match(out, /New Compose Stack/);
  assert.doesNotMatch(out, /Compose YAML|nginx|Save Definition|No Stacks Yet/);
});

test("Compose Stacks tells Git drift and image updates apart", () => {
  const out = page();
  assert.match(out, /Drifted From Git means/);
  assert.match(out, /Image Update Available means/);
});

test("a Stack's own page waits for the Stack", () => {
  const out = page("k1");
  assert.match(out, /Loading Stack…/);
  assert.doesNotMatch(out, /Compose YAML|nginx|Save Definition/);
});

const status = (over: Partial<StackStatus>): StackStatus => ({
  id: "k1",
  state: "running",
  health: "unknown",
  running: 1,
  containers: 1,
  ...over,
});

test("a row says the state, and the health when it is known", () => {
  assert.equal(stateText(status({})), "Running");
  assert.equal(stateText(status({ health: "healthy" })), "Running · Healthy");
  assert.equal(
    stateText(status({ state: "partial", health: "unhealthy" })),
    "Partly Running · Unhealthy",
  );
});

test("a row says when it was last deployed, once that is known", () => {
  assert.equal(deployText(undefined), "");
  assert.equal(deployText(status({})), "Never Deployed");
  const finished = "2026-12-02T12:00:00Z";
  assert.match(
    deployText(status({ lastDeploy: { state: "failed", finished } })),
    /^Deploy Failed .*2026/,
  );
  assert.match(
    deployText(status({ lastDeploy: { state: "succeeded", finished } })),
    /^Deployed .*2026/,
  );
});
