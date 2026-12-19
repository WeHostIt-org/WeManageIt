import { assert, test } from "../observe/lib/testing";
import {
  filterCatalog,
  hubActions,
  hubState,
  externalText,
  kindText,
  notificationName,
  templateValid,
  type Backup,
  type HubEntry,
} from "./hub";

const item = (over: Partial<HubEntry>): HubEntry => ({
  kind: "collections",
  name: "crowdsecurity/sshd",
  installed: true,
  upToDate: true,
  ...over,
});

test("hubActions offers what a plan may do with an item", () => {
  assert.deepEqual(hubActions(item({ installed: false }), false), ["install"]);
  assert.deepEqual(hubActions(item({ upToDate: false }), false), [
    "upgrade",
    "remove",
  ]);
  assert.deepEqual(hubActions(item({ upToDate: false }), true), ["remove"]);
  assert.deepEqual(hubActions(item({ local: true }), false), []);
  assert.deepEqual(hubActions(item({ name: "mine" }), false), []);
});

test("hubState says an item's state in words", () => {
  assert.equal(hubState(item({ installed: false }), false), "Not installed");
  assert.equal(
    hubState(item({ upToDate: false, tainted: true }), true),
    "Update available · Changed locally · Held",
  );
  assert.equal(kindText("appsec-rules"), "AppSec Rule");
});

test("filterCatalog narrows by kind, state and text", () => {
  const list = [
    item({}),
    item({ name: "crowdsecurity/nginx", installed: false, description: "web" }),
    item({ kind: "scenarios", name: "crowdsecurity/ssh-bf", upToDate: false }),
  ];
  assert.equal(filterCatalog(list, "", "all", "").length, 3);
  assert.equal(filterCatalog(list, "", "installed", "").length, 2);
  assert.equal(filterCatalog(list, "", "updates", "").length, 1);
  assert.equal(filterCatalog(list, "collections", "all", "web").length, 1);
});

test("templateValid refuses paths outside /var/log and odd names", () => {
  assert.ok(
    templateValid({
      kind: "acquisition-file",
      name: "nginx",
      type: "nginx",
      paths: ["/var/log/nginx/*.log"],
    }),
  );
  assert.ok(
    !templateValid({
      kind: "acquisition-file",
      name: "nginx",
      type: "nginx",
      paths: ["/etc/shadow"],
    }),
  );
  assert.ok(
    !templateValid({
      kind: "acquisition-file",
      name: "x",
      type: "nginx",
      paths: ["/var/log/../etc/x"],
    }),
  );
  assert.ok(
    templateValid({
      kind: "acquisition-journald",
      name: "ssh",
      type: "syslog",
      unit: "ssh.service",
    }),
  );
  assert.ok(!templateValid({ kind: "acquisition-remove", name: "Bad Name" }));
});

test("notification templates name secret Shared Values only", () => {
  assert(
    templateValid({
      kind: "notification-http",
      name: "ops",
      secretValue: "CROWDSEC_HOOK",
      headerValue: "AUTH",
    }),
    "http with header",
  );
  assert(
    templateValid({
      kind: "notification-slack",
      name: "ops",
      secretValue: "H",
    }),
    "slack",
  );
  assert(
    !templateValid({
      kind: "notification-slack",
      name: "ops",
      secretValue: "H",
      headerValue: "A",
    }),
    "slack takes no header",
  );
  assert(
    !templateValid({
      kind: "notification-http",
      name: "ops",
      secretValue: "https://x",
    }),
    "an address instead of a name",
  );
  assert(notificationName("notifications/wmi-ops.yaml") === "ops", "own");
  assert(notificationName("notifications/slack.yaml") === "", "not own");
  assert(
    notificationName("acquis.d/wmi-ops.yaml") === "",
    "not a notification",
  );
});

test("externalText says where a backup's copy is", () => {
  const b = { external: "only" } as Backup;
  assert(externalText(b).includes("only"), "only");
  assert(externalText({} as Backup) === "", "none");
});
