import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { fillPath, pathParts, TraceResult } from "./AccessTrace";
import { filterPermissions } from "./IdentityPermissions";
import { presetTools } from "../ai/AIPresets";

const op = (method: string, path: string) => ({ method, path, title: "" });

test("a path's parts are found, with the list each is picked from", () => {
  const ops = [op("GET", "/api/stacks")];
  const parts = pathParts(op("POST", "/api/stacks/{id}/{action}"), ops);
  assert(parts.length === 2 && parts[0].list === "/api/stacks");
  assert(parts[1].name === "action" && parts[1].list === "");
  assert(
    fillPath("/api/stacks/{id}/{action}", {
      "{id}": " a ",
      "{action}": "b",
    }) === "/api/stacks/a/b",
  );
});

test("a denied trace names the rule and what would allow it", () => {
  const html = renderToStaticMarkup(
    <TraceResult
      trace={{
        username: "vera",
        role: "viewer",
        allowed: false,
        rule: "none",
        reason: "It needs the admin role.",
        sources: ["default viewer role"],
        ways: ["The admin role"],
        notes: [],
      }}
    />,
  );
  assert(
    html.includes("vera is denied") && html.includes("No rule allows it."),
  );
  assert(html.includes("The admin role"));
});

test("permissions are narrowed by words, holder and kind", () => {
  const p = (principal: string, name: string, kind: string) => ({
    id: name,
    principal,
    principalName: name,
    kind,
    target: "*",
    targetName: "",
    level: "read",
    specific: [],
    note: "",
    expiresAt: null,
    createdBy: "ada",
  });
  const list = [p("user:1", "vera", "server"), p("group:2", "Ops", "stack")];
  const names = (query: string, who = "", kind = "") =>
    filterPermissions(list, { query, who, kind }, null)
      .map((x) => x.id)
      .join();
  assert(names("") === "vera,Ops" && names("ver READ") === "vera");
  assert(names("", "group") === "Ops" && names("", "", "server") === "vera");
  assert(names("vera", "group") === "");
});

test("a preset without AI turned on leaves no tools", () => {
  const tool = (capability: string) => ({ capability }) as never;
  const tools = [tool("read.state"), tool("act")];
  assert(presetTools(["available", "read.state"], tools) === 1);
  assert(presetTools([], tools) === 0 && presetTools(["act"], tools) === 0);
});
