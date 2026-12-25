import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { AccessTable, RightsFields } from "./Access";
import {
  choicesOf,
  itself,
  placeText,
  rightsText,
  type Access,
  type Choices,
} from "./model";

const grant: Access = {
  id: "g1",
  secretId: "s1",
  secretName: "DB_PASSWORD",
  principalKind: "group",
  principalId: "g",
  principalName: "Web Team",
  rights: ["use", "bind"],
  appliesKind: "host_group",
  appliesRef: "edge",
  appliesName: "edge",
  state: "active",
  reason: "",
  createdBy: "ada",
  approver: "",
  createdAt: "2026-01-01T00:00:00Z",
  expiresAt: null,
  endedAt: null,
  endedBy: "",
  pending: [],
};
const nothing = () => {};

test("access says who may do what, where, and what can be ended", () => {
  const html = renderToStaticMarkup(
    <AccessTable
      list={[
        grant,
        { ...grant, id: "g2", state: "waiting" },
        { ...grant, id: "g3", state: "expired" },
      ]}
      onEnd={nothing}
    />,
  );
  for (const text of ["Web Team", "Use, Bind", "Host group edge", "No end"])
    assert.ok(html.includes(text), text);
  assert.equal(html.split(">End Access<").length, 2);
  assert.equal(html.split(">Withdraw<").length, 2);
  assert.ok(html.includes('aria-label="End access of Web Team"'));
  const late = [{ target: "server:e2", name: "edge-2" }];
  const joined = [{ ...grant, pending: late }];
  const waiting = renderToStaticMarkup(
    <AccessTable list={joined} onApproved={nothing} />,
  );
  assert.ok(waiting.includes("waits for approval: edge-2"));
  assert.ok(waiting.includes("Approve edge-2 for the access of Web Team"));
  assert.ok(
    !renderToStaticMarkup(<AccessTable list={joined} />).includes(">Approve<"),
  );
  const own = renderToStaticMarkup(<AccessTable list={[grant]} who={false} />);
  assert.ok(!own.includes("Web Team") && !own.includes("End Access"));
  assert.equal(placeText({ appliesKind: "any", appliesName: "" }), "Anywhere");
  assert.equal(rightsText({ rights: ["reveal"] }), "Reveal");
});

test("reveal and manage are about the secret, not a place", () => {
  assert.ok(itself(["bind", "reveal"]) && itself(["manage"]));
  assert.ok(!itself(["use", "bind"]));
  const html = renderToStaticMarkup(
    <RightsFields value={["bind"]} onChange={nothing} only={["use", "bind"]} />,
  );
  assert.ok(html.includes("Bind") && !html.includes("Reveal"));
});

test("the choices follow the kind", () => {
  const one = (name: string) => [{ id: name, name }];
  const c: Choices = {
    users: one("ann"),
    groups: one("Web Team"),
    workspaces: one("Default"),
    servers: one("edge-1"),
    hostGroups: one("edge"),
    stacks: one("shop"),
    projects: one("Shop"),
    tenants: one("Acme"),
  };
  assert.equal(choicesOf(c, "host_group")[0].name, "edge");
  assert.equal(choicesOf(c, "tenant")[0].name, "Acme");
  assert.deepEqual(choicesOf(c, "any"), []);
  assert.deepEqual(choicesOf(null, "user"), []);
});
