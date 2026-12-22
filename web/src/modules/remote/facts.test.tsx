// A remote connection shows whether its Server can be reached, who it signs
// in as and its approval state, and cannot be opened while unreachable.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import type { RemoteConnection } from "./api";
import {
  Approval,
  OpenButton,
  Reachability,
  identityText,
  openBlock,
  serverBlock,
} from "./facts";

const seen = "2026-12-22T10:00:00.000Z";
const c = (patch: Partial<RemoteConnection> = {}): RemoteConnection => ({
  id: "1",
  source: "saved",
  name: "db",
  protocol: "ssh",
  environmentId: "e1",
  environment: "web-1",
  port: 22,
  tags: [],
  favourite: false,
  launchable: true,
  online: true,
  lastSeen: seen,
  ...patch,
});

test("an unreachable Server blocks Open with the reason", () => {
  assert.equal(openBlock(c()), "");
  assert.ok(
    openBlock(c({ online: false })).includes("web-1 cannot be reached"),
  );
  assert.ok(serverBlock(c({ online: false })));
  // Not known is not unreachable: Core decides at launch.
  assert.equal(openBlock(c({ online: undefined })), "");
});

test("Open is off with the reason while the Server is unreachable", () => {
  const show = (x: RemoteConnection) =>
    renderToStaticMarkup(
      <OpenButton connection={x} blockId="why" onOpen={() => {}} />,
    );
  assert.ok(!show(c()).includes("disabled"), show(c()));
  const off = show(c({ online: false }));
  assert.ok(off.includes("disabled") && off.includes("cannot be reached"), off);
  assert.ok(off.includes('aria-describedby="why"'), off);
});

test("what a policy or the protocol says comes before reachability", () => {
  assert.equal(
    openBlock(c({ online: false, access: "closed", accessNote: "Hours" })),
    "Hours",
  );
  assert.ok(openBlock(c({ access: "request" })).includes("access request"));
  assert.equal(openBlock(c({ launchable: false, reason: "Later" })), "Later");
});

test("the identity and its privilege are named", () => {
  assert.ok(identityText(c()).includes("root"));
  assert.ok(identityText(c({ login: "deploy" })).includes("as deploy"));
  const behind = { host: "10.0.0.5" };
  assert.ok(
    identityText(c({ ...behind, credentialName: "ops" })).includes(
      "Credential ops",
    ),
  );
  // Core hides the Credential's name from people who do not manage it.
  assert.ok(identityText(c(behind)).includes("a saved Credential"));
  assert.ok(identityText(c({ ...behind, protocol: "tcp" })).includes("nobody"));
  assert.ok(
    identityText(c({ ...behind, protocol: "vnc" })).includes("you sign"),
  );
});

test("reachability has its time, and claims nothing of the host behind", () => {
  const show = (x: RemoteConnection) =>
    renderToStaticMarkup(<Reachability connection={x} />);
  assert.ok(show(c()).includes("connected") && show(c()).includes(seen));
  assert.ok(show(c({ online: false })).includes("unreachable"));
  assert.ok(show(c({ online: undefined })).includes("connection unknown"));
  assert.ok(show(c({ host: "10.0.0.5" })).includes("tried when you open it"));
});

test("the approval state is always said", () => {
  const show = (x: Partial<RemoteConnection>) =>
    renderToStaticMarkup(<Approval connection={c(x)} />);
  assert.ok(show({}).includes("No approval needed"));
  assert.ok(show({ access: "request" }).includes("Approval needed"));
  assert.ok(show({ access: "closed" }).includes("Closed now"));
  assert.ok(show({ grantUntil: seen }).includes("Approved until"));
  assert.ok(
    show({ grantUntil: seen, breakGlassActive: true }).includes("Break-glass"),
  );
});
