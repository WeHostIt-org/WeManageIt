import { assert, test } from "../observe/lib/testing";
import { runState } from "./AIEvaluations";
import {
  gpuShare,
  providerEndpoint,
  providerFor,
  pullProgress,
} from "./AILocalModels";
import { evalState } from "./AssistantEvals";
import { killSwitchText } from "./KillSwitchBanner";
import {
  badPattern,
  compact,
  isOverride,
  itemKindOf,
  nodeTitle,
  type Tree,
  effectsFor,
  keyState,
  nextEffect,
  pageEffect,
  tallyOf,
  tallyText,
  type Effect,
  parsePatterns,
  providerState,
  ruleKey,
  usd,
  type KeyInfo,
  type Provider,
} from "./model";
import {
  adminPages,
  areaIds,
  navTitle,
  pageAreas,
  pageKeywords,
  type Page,
} from "../../lib/workspaces";
import { pageModules } from "../../lib/edition";

const aiPages: Page[] = [
  "AI overview",
  "My AI",
  "Connect a client",
  "AI tools and access",
  "AI providers",
  "AI policy",
  "AI permissions",
  "AI usage",
  "AI evaluations",
  "AI local models",
  "AI knowledge",
];

test("AI pages live in the Artificial intelligence workspace", () => {
  assert.equal(areaIds["Artificial intelligence"], "ai");
  for (const p of aiPages) {
    assert.equal(
      pageAreas[p as Exclude<Page, "Settings">],
      "Artificial intelligence",
    );
    assert.ok(pageModules[p as Exclude<Page, "Settings">], p + " has a module");
    assert.ok(pageKeywords[p]?.length, p + " has search words");
    // Everyone opens them; the pages show what each person may do.
    assert.ok(!adminPages.includes(p));
  }
  assert.equal(navTitle("AI overview"), "Overview");
  assert.equal(navTitle("My AI"), "My AI");
});

test("a person's own rules only narrow", () => {
  assert.deepEqual(effectsFor("user"), ["inherit", "deny"]);
  assert.deepEqual(effectsFor("group"), ["inherit", "allow", "deny"]);
  assert.equal(nextEffect("user", "inherit"), "deny");
  assert.equal(nextEffect("user", "deny"), "inherit");
  assert.equal(nextEffect("instance", "inherit"), "allow");
  assert.equal(nextEffect("instance", "allow"), "deny");
  assert.equal(nextEffect("instance", "deny"), "inherit");
});

test("rule keys name node, capability and item", () => {
  assert.equal(
    ruleKey({ node: "infrastructure", capability: "logs" }),
    "infrastructure|logs||",
  );
  assert.equal(
    ruleKey({
      node: "a/b",
      capability: "logs",
      itemKind: "server",
      itemId: "x",
    }),
    "a/b|logs|server|x",
  );
});

const provider = (p: Partial<Provider>): Provider => ({
  name: "ai_ollama",
  title: "Ollama",
  adapter: "openai",
  chat: true,
  embeddings: true,
  locality: "local",
  localCapable: true,
  endpoint: "http://ollama:11434/v1",
  suggestedModels: [],
  enabledForMe: false,
  userKeys: 0,
  ...p,
});

test("provider state says why in words", () => {
  assert.equal(
    providerState(provider({ enabledForMe: true })).text,
    "Ready, Local",
  );
  assert.equal(
    providerState(
      provider({
        locality: "cloud",
        policy: {
          provider: "ai_openai",
          cloudMode: "none",
          groups: [],
          keyMode: "per_user",
          endpoint: "",
          endpointLocal: false,
          redaction: null,
          models: [],
          defaultModel: "",
          allowTenants: false,
          version: 1,
        },
      }),
    ).text,
    "Cloud Use Off",
  );
  assert.equal(providerState(provider({})).text, "Not Available to You");
});

test("key state never needs the key", () => {
  const k: KeyInfo = {
    id: "1",
    scope: "user",
    provider: "ai_ollama",
    createdAt: "2026-12-01T00:00:00Z",
    rotatedAt: null,
    testedAt: null,
    testOk: null,
    testMessage: "",
    stale: false,
  };
  assert.equal(keyState(k).text, "Not Tested");
  assert.equal(keyState({ ...k, testOk: true }).text, "Works");
  assert.equal(keyState({ ...k, testOk: false }).tone, "bad");
  assert.equal(keyState({ ...k, testOk: true, stale: true }).tone, "warn");
});

test("redaction patterns are checked before saving", () => {
  assert.deepEqual(parsePatterns(" a \n\n b\n"), ["a", "b"]);
  assert.equal(badPattern(["ok", "(broken"]), "(broken");
  assert.equal(badPattern(["^acct-[0-9]+$"]), "");
});

test("numbers read briefly", () => {
  assert.equal(compact(1234), "1.2K");
  assert.equal(compact(25000000), "25M");
  assert.equal(usd(3.5), "$3.50");
});

test("evaluation runs read in words", () => {
  assert.equal(runState(undefined).text, "Never Run");
  const run = { state: "done", startedAt: "", total: 4, passed: 4, score: 1 };
  assert.equal(runState(run).text, "All 4 Passed");
  assert.equal(runState({ ...run, passed: 3 }).tone, "warn");
  assert.equal(runState({ ...run, state: "failed" }).tone, "bad");
  assert.equal(runState({ ...run, state: "cancelled" }).text, "Cancelled");
});

test("overrides name a tab or an item", () => {
  assert.equal(itemKindOf("cloud_server"), "cloud-server");
  assert.equal(itemKindOf("Flow"), "flow");
  assert.equal(itemKindOf("1x"), "x");
  assert.ok(isOverride({ node: "infrastructure/cloud/servers" }));
  assert.ok(isOverride({ node: "infrastructure/hosts", itemKind: "host" }));
  assert.ok(!isOverride({ node: "infrastructure/hosts" }));
  const tree = {
    categories: [
      {
        key: "infrastructure",
        title: "Infrastructure",
        pages: [
          {
            key: "infrastructure/cloud",
            title: "Cloud",
            tabs: [{ key: "infrastructure/cloud/servers", title: "Servers" }],
          },
        ],
      },
    ],
  } as unknown as Tree;
  assert.equal(
    nodeTitle(tree, "infrastructure/cloud/servers"),
    "Infrastructure, Cloud, Servers",
  );
  assert.equal(nodeTitle(tree, "unknown"), "unknown");
});

test("the kill switch banner says who and why", () => {
  assert.equal(
    killSwitchText({ killBy: "admin", killReason: "Key leak" }),
    "All AI calls, Flows' AI nodes included, and AI access over MCP are stopped by admin: Key leak",
  );
  assert.ok(
    killSwitchText({ killBy: "", killReason: "" }).endsWith("stopped."),
  );
});

test("local model servers: provider, address and GPU share", () => {
  assert.equal(providerFor("ollama"), "ai_ollama");
  assert.equal(providerFor("vllm"), "ai_openai_compatible");
  assert.equal(providerFor("llamacpp"), "ai_openai_compatible");
  assert.equal(
    providerEndpoint("http://10.0.0.5:11434"),
    "http://10.0.0.5:11434/v1",
  );
  assert.equal(
    providerEndpoint("http://10.0.0.5:8000/v1/"),
    "http://10.0.0.5:8000/v1",
  );
  assert.equal(gpuShare({ vramUsed: 0, gpuMemoryMb: 0 }), null);
  assert.equal(
    gpuShare({ vramUsed: 12 * 1024 * 1024 * 1024, gpuMemoryMb: 16384 }),
    75,
  );
});

test("assistant evaluations: run state in words", () => {
  assert.equal(evalState(null).text, "Never Run");
  const run = {
    id: "r",
    runAs: "ana",
    startedAt: "",
    tokens: 0,
    results: [],
    error: "",
    evalVersion: 1,
    evalHash: "1a2b",
  };
  assert.equal(
    evalState({ ...run, state: "running", passed: 0, failed: 0 }).tone,
    "neutral",
  );
  assert.equal(
    evalState({ ...run, state: "passed", passed: 3, failed: 0 }).text,
    "All 3 Passed",
  );
  assert.equal(
    evalState({ ...run, state: "failed", passed: 1, failed: 2 }).text,
    "1 of 3 Passed",
  );
  assert.equal(
    evalState({ ...run, state: "stopped", passed: 0, failed: 0 }).tone,
    "bad",
  );
});

test("pullProgress shows Ollama's status and the share done", () => {
  assert.equal(pullProgress({ pullStatus: "", pullTotal: 0, pullDone: 0 }), "");
  assert.equal(
    pullProgress({ pullStatus: "pulling 1234", pullTotal: 200, pullDone: 50 }),
    "pulling 1234, 25%",
  );
  assert.equal(
    pullProgress({ pullStatus: "", pullTotal: 10, pullDone: 99 }),
    "100%",
  );
});

test("a page shows its workspace's rule until it has its own; a deny wins", () => {
  const cases: [Effect, Effect, Effect, boolean, boolean][] = [
    // own, workspace, shown, inherited, overruled
    ["inherit", "inherit", "inherit", false, false],
    ["inherit", "allow", "allow", true, false],
    ["inherit", "deny", "deny", true, false],
    ["allow", "inherit", "allow", false, false],
    ["allow", "deny", "deny", true, true],
    ["deny", "allow", "deny", false, false],
    ["deny", "deny", "deny", false, false],
  ];
  for (const [own, workspace, effect, inherited, overruled] of cases)
    assert.deepEqual(
      pageEffect(own, workspace),
      { effect, inherited, overruled },
      `${own} under ${workspace}`,
    );
});

test("a workspace's state follows its rule and its pages' own", () => {
  const cat = { key: "w", pages: ["a", "b", "c"].map((k) => ({ key: k })) };
  const caps = [{ id: "read" }, { id: "logs" }];
  const text = (rules: Record<string, Effect>) =>
    tallyText(tallyOf(cat, caps, (n, c) => rules[n + "|" + c] ?? "inherit"));
  assert.equal(text({}), "Not Set");
  const all: Record<string, Effect> = { "w|read": "allow", "w|logs": "allow" };
  assert.equal(text(all), "All Allowed");
  assert.equal(text({ ...all, "b|logs": "deny" }), "5 Allowed | 1 Denied");
  assert.equal(
    text({ "w|read": "deny", "w|logs": "deny", "a|read": "allow" }),
    "All Denied",
  );
  assert.equal(text({ "w|read": "allow" }), "3 Allowed | 3 Not Set");
});
