import { assert, test } from "../observe/lib/testing";
import {
  filterCatalog,
  hubActions,
  hubState,
  kindText,
  templateValid,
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
