import { assert, test } from "../observe/lib/testing";
import {
  addressProblem,
  keyProblem,
  listenerText,
  listenProblem,
  lastUsedText,
  protocolSecrets,
  shareUserState,
  signsInWith,
  type ShareUser,
  outcomeText,
  outcomeTone,
  parseSize,
  shareState,
  sizeText,
  slugOf,
  soon,
  usagePercent,
  validSlug,
  type Share,
} from "./model";

test("slugOf proposes a slug the server accepts", () => {
  assert.equal(slugOf("Accounts Payable Drop"), "accounts-payable-drop");
  assert.equal(slugOf("  Café Exports!! "), "cafe-exports");
  assert.equal(slugOf("---"), "");
  assert.ok(validSlug(slugOf("x".repeat(80) + " y")));
  assert.ok(validSlug("ap-drop"));
  assert.ok(!validSlug("Ap Drop"));
  assert.ok(!validSlug("-ap"));
  assert.ok(!validSlug("ap-"));
});

test("parseSize reads sizes people type", () => {
  assert.equal(parseSize(""), null);
  assert.equal(parseSize("500 GB"), 500e9);
  assert.equal(parseSize("20GiB"), 20 * 2 ** 30);
  assert.equal(parseSize("1048576"), 1048576);
  assert.equal(parseSize("1.5 tb"), 1.5e12);
  assert.ok(Number.isNaN(parseSize("lots")));
  assert.ok(Number.isNaN(parseSize("0")));
  assert.ok(Number.isNaN(parseSize("5 parsecs")));
  assert.equal(sizeText(500e9), "500 GB");
  assert.equal(sizeText(null), "");
  assert.equal(sizeText(1230000), "1.23 MB");
  assert.equal(sizeText(1234567), "1234567");
  assert.equal(sizeText(1001), "1001");
});

test("addressProblem accepts addresses and ranges only", () => {
  assert.equal(addressProblem(""), "");
  assert.equal(addressProblem("10.0.0.0/8, 198.51.100.24 2001:db8::/32"), "");
  assert.notEqual(addressProblem("10.0.0.0/33"), "");
  assert.notEqual(addressProblem("300.1.1.1"), "");
  assert.notEqual(addressProblem("example.com"), "");
  assert.notEqual(addressProblem("10.0.0.0/8/1"), "");
});

test("shareState and usage", () => {
  const s = {
    state: "active",
    mountChanged: false,
    source: "folder",
    hostManagement: true,
    usedBytes: 95,
    quotaBytes: 100,
  } as Share;
  assert.equal(usagePercent(s), 95);
  assert.deepEqual(shareState(s), { tone: "warn", text: "Quota 95%" });
  assert.equal(usagePercent({ usedBytes: 5, quotaBytes: null }), null);
  assert.equal(shareState({ ...s, mountChanged: true }).text, "Mount Changed");
  assert.equal(shareState({ ...s, state: "archived" }).text, "Archived");
  assert.equal(
    shareState({ ...s, hostManagement: false }).text,
    "Host Management Off",
  );
  assert.equal(
    shareState({ ...s, quotaBytes: null, source: "volume" }).text,
    "Read Only On This Server",
  );
});

test("Activity outcomes and expiry", () => {
  assert.equal(outcomeText("success"), "Done");
  assert.equal(
    outcomeText("refused: level is Read"),
    "Refused · level is Read",
  );
  assert.equal(outcomeTone("refused: x"), "bad");
  assert.equal(outcomeTone("partial: x"), "warn");
  const now = Date.parse("2026-11-18T00:00:00Z");
  assert.ok(soon("2026-11-20T00:00:00Z", now));
  assert.ok(!soon("2026-12-20T00:00:00Z", now));
  assert.ok(!soon("2026-11-10T00:00:00Z", now));
  assert.ok(!soon(null, now));
});

test("Share Users", () => {
  const u = {
    source: "local",
    hasPassword: true,
    twoFactor: false,
    fileAccessPassword: false,
    sshKeys: 2,
    provider: "",
    state: "active",
    statusReason: "",
  } as unknown as ShareUser;
  assert.equal(signsInWith(u), "Local password");
  assert.equal(protocolSecrets(u), "2 SSH keys");
  assert.equal(protocolSecrets({ ...u, sshKeys: 0 }), "Account password");
  assert.equal(
    protocolSecrets({ ...u, sshKeys: 0, source: "ldap" }),
    "Directory password (live)",
  );
  assert.equal(
    signsInWith({ ...u, source: "sso", provider: "Google" }),
    "SSO · Google",
  );
  assert.equal(
    shareUserState({ ...u, state: "expired" }).text,
    "Suspended (Expired)",
  );
  assert.equal(lastUsedText(null, ""), "Never");
  assert.equal(keyProblem(""), "");
  assert.ok(
    keyProblem("-----BEGIN OPENSSH PRIVATE KEY-----").includes("private"),
  );
  assert.equal(keyProblem("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA laptop"), "");
  assert.ok(keyProblem("hello").length > 0);
});

test("listenerText and listenProblem", () => {
  const p = {
    protocol: "sftp",
    enabled: true,
    listen: ":2222",
    options: {
      scp: true,
      rsaKey: false,
      maxConnections: 256,
      maxPerAddress: 16,
      idleMinutes: 10,
    },
    state: {
      listening: true,
      address: ":2222",
      sessions: 1,
      error: "",
      role: "active",
    },
    available: true,
    updatedAt: "",
    version: 1,
  };
  assert.equal(listenerText(p).text, "Listening On :2222 · 1 Session");
  assert.equal(
    listenerText({ ...p, state: { ...p.state, sessions: 14 } }).text,
    "Listening On :2222 · 14 Sessions",
  );
  assert.equal(listenerText({ ...p, enabled: false }).text, "Off");
  assert.equal(
    listenerText({
      ...p,
      state: { ...p.state, listening: false, error: "Cannot listen" },
    }).tone,
    "bad",
  );
  assert.ok(
    listenerText({
      ...p,
      state: { ...p.state, role: "standby" },
    }).text.includes("Forwarding"),
  );
  assert.equal(listenProblem(":2222"), "");
  assert.equal(listenProblem("0.0.0.0:22"), "");
  assert.equal(listenProblem("[::1]:2222"), "");
  assert.ok(listenProblem("2222"));
  assert.ok(listenProblem(":99999"));
  assert.ok(listenProblem("host:x"));
});
