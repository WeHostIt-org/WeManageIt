import { assert, test } from "../observe/lib/testing";
import {
  connectionAddress,
  connectionProblem,
  connectionProtocolLabel,
  credentialText,
  credentialType,
  defaultPort,
  folderCrumbs,
  joinRemote,
  lastCheckText,
  savedByText,
  testText,
  usedByText,
  durationText,
  filesText,
  flowRunsLink,
  jobForm,
  jobInput,
  parseAt,
  runText,
  runsLabel,
  scheduleText,
  sharesEmpty,
  splitPatterns,
  transferBytes,
  whenText,
  type TransferJob,
} from "./model";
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
import { ftpsText, ipv4Problem, passivePorts, passiveRange } from "./model";
import {
  cidrList,
  connectorOptionText,
  connectorProblem,
  connectorProtocolLabel,
  connectorStateText,
  elsewhereLines,
  listenHost,
  listenLabel,
  type ConnectorState,
} from "./model";
import { pageHostText, sameSiteProblem, type FilePage } from "./model";

test("pageHostText words the File Share hostname", () => {
  const date = (at: string) => at.slice(0, 10);
  const p: FilePage = {
    path: "/files",
    hostname: "",
    state: "none",
    sameSite: false,
    title: "",
    helpText: "",
  };
  assert.equal(pageHostText(p, date), null);
  const host = { ...p, hostname: "files.example.com" };
  assert.deepEqual(pageHostText({ ...host, state: "pending" }, date), {
    tone: "warn",
    text: "Pending Verification",
  });
  assert.deepEqual(pageHostText({ ...host, state: "failed" }, date), {
    tone: "bad",
    text: "Verification Failed",
  });
  const ok = { ...host, state: "verified" as const };
  assert.deepEqual(pageHostText(ok, date), { tone: "good", text: "Verified" });
  const cert = (state: string, notAfter?: string) =>
    pageHostText(
      { ...ok, certificate: { mode: "acme", state, notAfter } },
      date,
    );
  assert.deepEqual(cert("valid", "2027-01-03T00:00:00Z"), {
    tone: "good",
    text: "Verified · certificate valid until 2027-01-03",
  });
  assert.equal(
    cert("internal", "2027-01-03T00:00:00Z")?.text,
    "Verified · certificate valid until 2027-01-03",
  );
  assert.equal(cert("waiting")?.text, "Verified · certificate pending");
  assert.equal(cert("proxy")?.text, "Verified · certificate from the proxy");
  assert.deepEqual(cert("failed"), {
    tone: "warn",
    text: "Verified · certificate failed",
  });
  assert.deepEqual(cert("unavailable"), {
    tone: "warn",
    text: "Verified · no certificate",
  });
  assert.ok(
    sameSiteProblem(
      "The name is on the same site as Core (core.example.com): pages there could send requests",
    ),
  );
  assert.ok(!sameSiteProblem("Hostname is not a valid DNS name"));
});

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
    "Read Only on This Server",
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
  assert.equal(listenerText(p).text, "Listening on :2222 · 1 Session");
  assert.equal(
    listenerText({ ...p, state: { ...p.state, sessions: 14 } }).text,
    "Listening on :2222 · 14 Sessions",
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

test("passivePorts reads a passive port range", () => {
  assert.deepEqual(passivePorts("50000–50099"), {
    start: 50000,
    end: 50099,
    problem: "",
  });
  assert.deepEqual(passivePorts(" 50000 - 50099 "), {
    start: 50000,
    end: 50099,
    problem: "",
  });
  assert.equal(passivePorts("50000-50000").problem, "");
  assert.ok(passivePorts("50000").problem);
  assert.ok(passivePorts("a-b").problem);
  assert.ok(passivePorts("1000-1100").problem);
  assert.ok(passivePorts("65000-65536").problem);
  assert.ok(passivePorts("50099-50000").problem);
  assert.equal(passivePorts("50000-50999").problem, "");
  assert.ok(passivePorts("50000-51000").problem);
  assert.equal(passiveRange(50000, 50099), "50000–50099");
  assert.equal(passiveRange(), "50000–50099");
});

test("ipv4Problem and ftpsText", () => {
  assert.equal(ipv4Problem(""), "");
  assert.equal(ipv4Problem("203.0.113.10"), "");
  assert.ok(ipv4Problem("203.0.113"));
  assert.ok(ipv4Problem("203.0.113.256"));
  assert.ok(ipv4Problem("::1"));
  assert.ok(ipv4Problem("files.example"));
  const p: FileProtocol = {
    protocol: "ftps",
    enabled: true,
    listen: ":2121",
    options: {
      scp: false,
      rsaKey: false,
      maxConnections: 256,
      maxPerAddress: 16,
      idleMinutes: 10,
    },
    state: {
      listening: true,
      address: ":2121",
      sessions: 2,
      error: "",
      role: "active",
    },
    available: true,
    updatedAt: "",
    version: 1,
  };
  assert.equal(ftpsText(p).text, "Listening on :2121 · 2 Sessions");
  assert.equal(ftpsText({ ...p, enabled: false }).text, "Off");
  assert.equal(
    ftpsText({
      ...p,
      state: { ...p.state, listening: false, role: "standby" },
    }).text,
    "Served by the Active Core",
  );
});

test("file connection labels, ports and addresses", () => {
  assert.equal(
    connectionProtocolLabel({ protocol: "sftp", options: {} }),
    "SFTP",
  );
  assert.equal(
    connectionProtocolLabel({ protocol: "webdav", options: {} }),
    "WebDAV",
  );
  assert.equal(
    connectionProtocolLabel({ protocol: "ftps", options: {} }),
    "FTPS (explicit)",
  );
  assert.equal(
    connectionProtocolLabel({ protocol: "ftps", options: { tls: "implicit" } }),
    "FTPS (implicit)",
  );
  assert.equal(defaultPort("sftp"), 22);
  assert.equal(defaultPort("ftps", "explicit"), 21);
  assert.equal(defaultPort("ftps", "implicit"), 990);
  assert.equal(defaultPort("webdav"), 443);
  assert.equal(credentialType("sftp"), "ssh");
  assert.equal(credentialType("webdav"), "basic_auth");
  assert.deepEqual(
    connectionAddress({
      protocol: "sftp",
      host: "transfer.example",
      port: 22,
      basePath: "/outbound",
    }),
    { address: "transfer.example:22", folder: "/outbound" },
  );
  assert.deepEqual(
    connectionAddress({
      protocol: "ftps",
      host: "fd00::1",
      port: 21,
      basePath: "/",
    }),
    { address: "[fd00::1]:21", folder: "" },
  );
  assert.deepEqual(
    connectionAddress({
      protocol: "webdav",
      host: "dav.example",
      port: 443,
      basePath: "/releases",
    }),
    { address: "https://dav.example/releases", folder: "" },
  );
  assert.equal(
    connectionAddress({
      protocol: "webdav",
      host: "dav.example",
      port: 8443,
      basePath: "",
    }).address,
    "https://dav.example:8443",
  );
});

test("file connection rows", () => {
  assert.equal(
    savedByText({ source: "ssh-server", adminSaved: true, savedBy: "" }),
    "From Infrastructure → SSH Servers",
  );
  assert.equal(
    savedByText({ source: "connection", adminSaved: true, savedBy: "root" }),
    "Saved by an administrator",
  );
  assert.equal(
    savedByText({ source: "connection", adminSaved: false, savedBy: "maya" }),
    "Saved by maya",
  );
  assert.equal(
    credentialText({ protocol: "sftp", credentialName: "k", options: {} }),
    "k (ssh)",
  );
  assert.equal(
    credentialText({
      protocol: "webdav",
      credentialName: "dav",
      options: { pinCertificate: true },
    }),
    "dav (password, pinned certificate)",
  );
  assert.equal(
    credentialText({ protocol: "ftps", credentialName: "", options: {} }),
    "None",
  );
  assert.equal(usedByText(null), "Not Used");
  assert.equal(usedByText(["A", "B"]), "Share “A” · Share “B”");
  const now = new Date(2026, 10, 18, 14, 0);
  assert.equal(
    lastCheckText({ lastCheck: null, lastOk: false, lastResult: "" }, now).text,
    "Not Checked",
  );
  const ok = lastCheckText(
    {
      lastCheck: new Date(2026, 10, 18, 6, 0).toISOString(),
      lastOk: true,
      lastResult: "3 entries",
    },
    now,
  );
  assert.equal(ok.tone, "good");
  assert.ok(ok.text.startsWith("OK · "));
  assert.equal(ok.title, "3 entries");
  const bad = lastCheckText(
    {
      lastCheck: new Date(2026, 10, 1, 2, 0).toISOString(),
      lastOk: false,
      lastResult: "the server certificate changed",
    },
    now,
  );
  assert.equal(bad.tone, "bad");
  assert.ok(bad.text.startsWith("Certificate Changed · "));
  assert.ok(
    lastCheckText(
      {
        lastCheck: now.toISOString(),
        lastOk: false,
        lastResult: "connection refused",
      },
      now,
    ).text.startsWith("Failed · "),
  );
  assert.equal(
    testText({ ok: true, message: "", entries: 3, seconds: 0.42 }),
    "Connected · 3 entries · 0.4 s",
  );
  assert.equal(
    testText({ ok: false, message: "refused", entries: 0, seconds: 1 }),
    "refused",
  );
});

test("file connection checks and paths", () => {
  const ok = {
    name: "N",
    host: "h.example",
    port: "22",
    basePath: "/x",
    credentialId: "c",
  };
  assert.equal(connectionProblem(ok), "");
  assert.equal(connectionProblem({ ...ok, basePath: "" }), "");
  assert.ok(connectionProblem({ ...ok, name: " " }));
  assert.ok(connectionProblem({ ...ok, host: "" }));
  assert.ok(connectionProblem({ ...ok, host: "https://h.example" }));
  assert.ok(connectionProblem({ ...ok, host: "h/x" }));
  assert.ok(connectionProblem({ ...ok, port: "0" }));
  assert.ok(connectionProblem({ ...ok, port: "x" }));
  assert.ok(connectionProblem({ ...ok, basePath: "x" }));
  assert.ok(connectionProblem({ ...ok, credentialId: "" }));
  assert.deepEqual(folderCrumbs("/"), [{ label: "/", path: "/" }]);
  assert.deepEqual(folderCrumbs("/a/b"), [
    { label: "/", path: "/" },
    { label: "a", path: "/a" },
    { label: "b", path: "/a/b" },
  ]);
  assert.equal(joinRemote("/", "f"), "/f");
  assert.equal(joinRemote("/a", "f"), "/a/f");
});

test("transfer job schedules, times and counts", () => {
  assert.equal(scheduleText({ kind: "daily", time: "06:00" }), "Daily 06:00");
  assert.equal(
    scheduleText({ kind: "daily", time: "06:00", timezone: "Europe/London" }),
    "Daily 06:00 Europe/London",
  );
  assert.equal(
    scheduleText({ kind: "minutes", every: 30 }),
    "Every 30 minutes",
  );
  assert.equal(
    scheduleText({ kind: "weekly", time: "02:00", weekdays: ["sun"] }),
    "Weekly, Sunday 02:00",
  );
  assert.equal(
    scheduleText({ kind: "weekly", time: "02:00", weekdays: ["sun", "mon"] }),
    "Weekly, Mon, Sun 02:00",
  );
  assert.equal(scheduleText({ kind: "manual" }), "Only When Run");
  assert.equal(
    scheduleText({ kind: "cron", expression: "0 2 * * *" }),
    "Cron 0 2 * * *",
  );
  const now = new Date(2026, 10, 18, 12, 0);
  assert.equal(whenText(new Date(2026, 10, 18, 14, 30), now), "14:30");
  assert.equal(whenText(new Date(2026, 10, 19, 6, 0), now), "Tomorrow 06:00");
  assert.equal(whenText(new Date(2026, 10, 17, 6, 0), now), "Yesterday 06:00");
  assert.equal(whenText(new Date(2026, 10, 22, 2, 0), now), "Sun 02:00");
  assert.equal(whenText(new Date(2026, 11, 1, 2, 5), now), "1 Dec 02:05");
  assert.equal(filesText(1), "1 file");
  assert.equal(filesText(1204), "1,204 files");
  assert.equal(transferBytes(318e6), "318 MB");
  assert.equal(transferBytes(1.5e9), "1.5 GB");
  assert.equal(transferBytes(12), "12 B");
  assert.equal(
    durationText("2026-11-18T06:00:00Z", "2026-11-18T06:03:12Z"),
    "3 min 12 s",
  );
  assert.equal(durationText("2026-11-18T06:00:00Z", null), "");
  assert.deepEqual(splitPatterns(" *.pdf, ,*.xml "), ["*.pdf", "*.xml"]);
  assert.equal(flowRunsLink("f1"), "#Executions?q=resource%3Aflow%3Af1");
});

test("transfer job runs read as the table shows them", () => {
  const run = {
    runId: "r",
    state: "succeeded",
    startedAt: "2026-11-18T06:00:00Z",
    finishedAt: "2026-11-18T06:03:12Z",
    actor: "maya",
    copied: 42,
    bytes: 318e6,
    skipped: 116,
    moved: 0,
    trashed: 0,
    failed: 0,
  };
  assert.deepEqual(runText(run), {
    tone: "good",
    text: "Done · 42 files · 318 MB",
    title: "",
  });
  assert.equal(runText(undefined).text, "Never Run");
  assert.equal(
    runText({ ...run, state: "failed", firstFailure: "certificate changed" })
      .text,
    "Failed · certificate changed",
  );
  assert.equal(runText({ ...run, failed: 2 }).tone, "warn");
  assert.equal(runText({ ...run, state: "running" }).text, "Running");
  assert.equal(
    runsLabel([run, { ...run, state: "failed" }]),
    "Last 2 runs: 1 succeeded, 1 failed",
  );
});

test("transfer job form round-trips and checks", () => {
  const f = {
    ...jobForm(undefined, "Europe/London"),
    name: " Nightly ",
    workspaceId: "w",
    sourceId: "s",
    targetId: "t",
    include: "*.pdf, *.xml",
    newerThan: "2 days",
  };
  assert.equal(f.at, "06:00 Europe/London");
  const r = jobInput(f);
  assert.ok(!r.problem);
  if (r.problem === undefined) {
    assert.equal(r.input.name, "Nightly");
    assert.deepEqual(r.input.options.include, ["*.pdf", "*.xml"]);
    assert.equal(r.input.options.newerThanDays, 2);
    assert.deepEqual(r.input.schedule, {
      kind: "daily",
      time: "06:00",
      timezone: "Europe/London",
    });
    assert.deepEqual(r.input.alerters, []);
    assert.equal(r.input.version, undefined);
  }
  assert.ok(jobInput({ ...f, name: "" }).problem);
  assert.ok(jobInput({ ...f, sourceId: "" }).problem);
  assert.ok(jobInput({ ...f, sourcePath: "x" }).problem);
  assert.ok(jobInput({ ...f, newerThan: "soon" }).problem);
  assert.ok(jobInput({ ...f, at: "25:00" }).problem);
  assert.ok(jobInput({ ...f, runs: "minutes", every: "60" }).problem);
  assert.ok(jobInput({ ...f, runs: "weekly", weekdays: [] }).problem);
  assert.ok(jobInput({ ...f, runs: "cron", expression: " " }).problem);
  assert.ok(jobInput({ ...f, alert: true, alerters: [] }).problem);
  const weekly = jobInput(
    { ...f, runs: "weekly", at: "2:05", weekdays: ["sun"] },
    3,
  );
  assert.ok(!weekly.problem);
  if (weekly.problem === undefined) {
    assert.deepEqual(weekly.input.schedule, {
      kind: "weekly",
      time: "02:05",
      timezone: "Europe/London",
      weekdays: ["sun"],
    });
    assert.equal(weekly.input.version, 3);
  }
  const copy = jobInput({ ...f, mirrorDeletions: true });
  assert.equal(
    copy.problem === undefined && copy.input.options.mirrorDeletions,
    false,
  );
  assert.deepEqual(parseAt("06:00", "UTC"), { time: "06:00", timezone: "UTC" });
  assert.equal(parseAt("6pm", "UTC"), null);
  const job: TransferJob = {
    id: "j",
    name: "N",
    workspaceId: "w",
    flowId: "f",
    editedInFlowBuilder: false,
    mode: "sync",
    source: { kind: "share", id: "s", path: "/a", name: "S" },
    target: { kind: "connection", id: "t", path: "/b", name: "T" },
    options: {
      include: ["*.pdf"],
      exclude: [],
      newerThanDays: 0,
      largerThan: 0,
      overwrite: "never",
      verify: "size",
      mirrorDeletions: true,
    },
    schedule: { kind: "minutes", every: 15, timezone: "UTC" },
    alerters: ["a"],
    ownerId: "u",
    owner: "maya",
    createdAt: "",
    updatedAt: "",
    version: 2,
    nextRun: null,
    runs: [],
  };
  const back = jobInput(jobForm(job, "Europe/London"), job.version);
  assert.ok(!back.problem);
  if (back.problem === undefined) {
    assert.deepEqual(back.input.options, job.options);
    assert.deepEqual(back.input.schedule, job.schedule);
    assert.deepEqual(back.input.alerters, ["a"]);
    assert.equal(back.input.source.path, "/a");
  }
});

test("connectorStateText says each connector state", () => {
  const s = (state: ConnectorState, stateDetail = "") =>
    connectorStateText({ state, stateDetail, protocol: "nfs" });
  assert.deepEqual(s("listening"), {
    tone: "good",
    text: "Listening",
    sub: "",
    code: "",
  });
  assert.equal(s("starting").text, "Starting");
  assert.equal(s("off").tone, "neutral");
  const missing = s("option-missing", "ignored");
  assert.equal(missing.text, "Agent Option Missing");
  assert.equal(missing.tone, "warn");
  assert.equal(missing.sub, "Reinstall with");
  assert.equal(missing.code, "--file-connector nfs");
  assert.equal(s("agent-too-old").sub, "Upgrade the agent");
  assert.equal(s("port-in-use", "2049 is taken").tone, "bad");
  assert.equal(s("port-in-use", "2049 is taken").sub, "2049 is taken");
  assert.equal(s("offline").text, "Offline");
  assert.equal(s("error", "boom").text, "Error");
  assert.equal(s("error", "boom").sub, "boom");
});

test("listenHost, listenLabel and cidrList read connector addresses", () => {
  assert.equal(listenHost("10.0.0.5:2049"), "10.0.0.5");
  assert.equal(listenHost("[fd00::1]:2049"), "fd00::1");
  assert.equal(listenHost("10.0.0.5"), "10.0.0.5");
  assert.equal(listenHost("fd00::1"), "fd00::1");
  assert.equal(
    listenLabel(["10.0.0.5:2049", "10.0.1.5:2049"]),
    "10.0.0.5:2049, 10.0.1.5:2049",
  );
  assert.deepEqual(cidrList(" 10.0.0.0/8, 192.168.1.0/24  10.0.0.0/8"), [
    "10.0.0.0/8",
    "192.168.1.0/24",
  ]);
  assert.deepEqual(cidrList(""), []);
});

test("connectorOptionText, elsewhereLines and connectorProtocolLabel", () => {
  assert.equal(connectorOptionText(null), "checking…");
  assert.equal(
    connectorOptionText({ protocols: ["nfs"], interfaces: [] }),
    "connector option: nfs",
  );
  assert.equal(
    connectorOptionText({ protocols: [], interfaces: [] }),
    "connector option: none",
  );
  assert.equal(
    connectorOptionText({ protocols: [], interfaces: [], problem: "Too old" }),
    "Too old",
  );
  assert.deepEqual(
    elsewhereLines({
      server: "gw",
      shares: [
        { id: "1", name: "A", slug: "a", server: "gw", elsewhere: false },
        { id: "2", name: "B", slug: "b", server: "media", elsewhere: true },
      ],
    }),
    ["B lives on media: its traffic passes through gw"],
  );
  assert.equal(connectorProtocolLabel("nfs"), "NFS v3");
});

test("connectorProblem checks the Add Connector form", () => {
  const f = {
    environmentId: "e",
    listen: ["10.0.0.5"],
    allowCidrs: "10.0.0.0/24",
    shares: ["s"],
    identityId: "u",
    enabled: true,
  };
  assert.equal(connectorProblem(f), "");
  assert.ok(connectorProblem({ ...f, environmentId: "" }));
  assert.ok(connectorProblem({ ...f, listen: [] }));
  assert.ok(connectorProblem({ ...f, allowCidrs: " " }));
  assert.ok(connectorProblem({ ...f, allowCidrs: "nope" }));
  assert.ok(connectorProblem({ ...f, identityId: "" }));
  assert.equal(
    connectorProblem({ ...f, identityId: "", shares: [], enabled: false }),
    "",
  );
});

test("an empty Shares list names its state and offers archived shares", () => {
  assert.deepEqual(sharesEmpty("active", false, 2), {
    title: "No Active Shares",
    archived: true,
  });
  assert.equal(sharesEmpty("active", false, 0).archived, false);
  assert.equal(sharesEmpty("active", false).archived, true);
  assert.deepEqual(sharesEmpty("archived", false, 0), {
    title: "No Archived Shares",
    archived: false,
  });
  assert.equal(sharesEmpty("all", false, 0).title, "No Shares Yet");
  assert.deepEqual(sharesEmpty("active", true, 2), {
    title: "No Share Matches",
    archived: false,
  });
});
