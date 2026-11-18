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
import {
  anonymousText,
  attemptsText,
  defaultLinkExpiry,
  downloadsLeftText,
  limitProblem,
  linkExpiryAt,
  linkHint,
  linkKind,
  linkPageTitle,
  linkProblem,
  linkProtection,
  linkState,
  linkUse,
  mbpsText,
  webdavText,
  type FileProtocol,
} from "./model";

test("linkState words every state a link has", () => {
  assert.deepEqual(linkState("active"), { tone: "good", text: "Active" });
  assert.equal(linkState("limit").text, "Limit Reached");
  assert.equal(linkState("locked").tone, "bad");
  assert.equal(linkState("revoked").text, "Revoked");
  assert.equal(linkState("expired").text, "Expired");
  assert.equal(linkState("unavailable").text, "Unavailable");
});

test("linkKind, linkProtection and linkUse match the Links table", () => {
  const base = {
    kind: "files" as "files" | "dropbox",
    target: "folder" as "folder" | "file",
    allowUpload: false,
    protected: true,
    maxUploadBytes: null as number | null,
    downloads: 3,
    maxDownloads: 10 as number | null,
    uploads: 0,
  };
  assert.equal(linkKind(base), "Files");
  assert.equal(linkKind({ ...base, target: "file" }), "Files (One File)");
  assert.equal(linkKind({ ...base, allowUpload: true }), "Files + Upload");
  assert.equal(linkKind({ ...base, kind: "dropbox" }), "Drop Box");
  assert.equal(linkProtection(base), "Password");
  assert.equal(
    linkProtection({
      ...base,
      protected: false,
      kind: "dropbox",
      maxUploadBytes: 2e9,
    }),
    "None · 2 GB per upload",
  );
  assert.equal(linkProtection({ ...base, maxUploadBytes: 2e9 }), "Password");
  assert.equal(linkUse(base), "3 of 10");
  assert.equal(linkUse({ ...base, maxDownloads: null }), "3");
  assert.equal(
    linkUse({ ...base, kind: "dropbox", uploads: 17 }),
    "17 uploads",
  );
  assert.equal(
    linkUse({ ...base, allowUpload: true, uploads: 1 }),
    "3 of 10 · 1 upload",
  );
  assert.equal(linkHint("k3Q9"), "…/s/…k3Q9");
});

test("link expiry defaults to 7 days and stays within 365", () => {
  const now = new Date(2026, 10, 18, 10, 0, 0);
  assert.equal(defaultLinkExpiry(now), "2026-11-25");
  const ok = {
    path: "/2026/10",
    expires: "2026-11-25",
    password: "",
    maxDownloads: "",
    maxUploadBytes: null as number | null,
  };
  assert.equal(linkProblem(ok, now), "");
  assert.match(linkProblem({ ...ok, path: "2026" }, now), /path/);
  assert.match(linkProblem({ ...ok, expires: "" }, now), /expires/);
  assert.match(linkProblem({ ...ok, expires: "2026-11-17" }, now), /future/);
  assert.match(linkProblem({ ...ok, expires: "2027-12-01" }, now), /365/);
  assert.match(linkProblem({ ...ok, password: "short" }, now), /8 to 72/);
  assert.equal(linkProblem({ ...ok, password: "correct-horse" }, now), "");
  assert.match(linkProblem({ ...ok, maxDownloads: "0" }, now), /download/);
  assert.match(linkProblem({ ...ok, maxUploadBytes: NaN }, now), /upload/);
  const at = new Date(linkExpiryAt("2026-11-25", now));
  assert.equal(at.getDate(), 25);
  assert.equal(at.getHours(), 23);
  assert.ok(
    new Date(linkExpiryAt("2027-11-18", now)).getTime() <=
      now.getTime() + 365 * 86400_000,
  );
});

test("anonymous and visitor wording", () => {
  assert.equal(anonymousText([]), "Off");
  assert.equal(anonymousText(["sftp", "webdav"]), "Read over SFTP, WebDAV");
  assert.equal(mbpsText(0), "No Limit");
  assert.equal(mbpsText(50), "50 Mbit/s");
  assert.equal(limitProblem("10", 100000), "");
  assert.equal(limitProblem("0", 100000), "");
  assert.match(limitProblem("-1", 100000), /0/);
  assert.match(limitProblem("", 100000), /0/);
  assert.match(limitProblem("1.5", 100000), /whole/);
  assert.equal(downloadsLeftText(null), "");
  assert.equal(downloadsLeftText(1), "1 download left");
  assert.equal(downloadsLeftText(7), "7 downloads left");
  assert.match(attemptsText(7), /7 attempts left/);
  assert.match(attemptsText(1), /1 attempt left/);
  assert.equal(
    linkPageTitle("Invoices", "Contoso File Exchange"),
    "Invoices · Contoso File Exchange",
  );
  assert.equal(linkPageTitle("", ""), "File Share");
});

test("webdavText says whether WebDAV serves", () => {
  const p = {
    enabled: false,
    state: { listening: false, address: "", sessions: 0, error: "", role: "" },
  } as FileProtocol;
  assert.equal(webdavText(p).text, "Off");
  assert.equal(webdavText({ ...p, enabled: true }).tone, "good");
  assert.equal(
    webdavText({ ...p, enabled: true, state: { ...p.state, error: "x" } }).tone,
    "bad",
  );
});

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
