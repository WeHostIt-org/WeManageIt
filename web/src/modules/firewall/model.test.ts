import { assert, test } from "../observe/lib/testing";
import {
  confirmMatches,
  exposureGraph,
  holdUntil,
  parsePorts,
  portStatusText,
  type ExposureView,
  type ScanPlan,
} from "./model";
import {
  collectChanges,
  directionLabel,
  maxScrub,
  remoteLabel,
  scrubEnd,
  trafficSources,
  trafficStateText,
  type Collect,
  type TrafficHost,
  engineStateText,
  filterRules,
  freshness,
  cloudflareStateText,
  proxyStateText,
  ruleMatch,
  share,
  stateText,
  validProxyPath,
  type ProxyHost,
  storedInterval,
  storeInterval,
  type FirewallRule,
} from "./model";

test("freshness is fresh within the live maximum and says why it is stale", () => {
  const now = Date.parse("2026-12-01T12:00:10Z");
  assert.deepEqual(freshness("2026-12-01T12:00:07Z", now), {
    fresh: true,
    ageSeconds: 3,
    text: "Updated 3 s ago",
  });
  const old = freshness("2026-12-01T11:58:10Z", now, 5, "The agent is offline");
  assert.equal(old.fresh, false);
  assert.equal(old.text, "Updated 2 min ago. The agent is offline");
  assert.equal(freshness(null, now).text, "Not read yet");
  assert.equal(freshness("2026-12-01T12:00:04Z", now, 5).fresh, false);
});

test("states are words with a tone, never colour alone", () => {
  assert.equal(stateText("ok").text, "Read");
  assert.equal(
    stateText("unavailable", "Run it with host networking").text,
    "Run it with host networking",
  );
  assert.equal(stateText("error").tone, "bad");
  assert.equal(engineStateText("inactive").text, "Inactive");
});

test("the refresh interval is one of the choices, 2 s by default", () => {
  const store = new Map<string, string>();
  const s = {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => void store.set(k, v),
  };
  assert.equal(storedInterval(s), 2);
  storeInterval(5, s);
  assert.equal(storedInterval(s), 5);
  storeInterval(30, s);
  assert.equal(storedInterval(s), 5);
  store.set("wmi.firewall.interval", "0");
  assert.equal(storedInterval(s), 2);
});

const rules: FirewallRule[] = [
  {
    engine: "ufw",
    chain: "ufw-user-input",
    action: "accept",
    proto: "tcp",
    ports: "22",
    expressed: true,
    native: "-A ufw-user-input -p tcp --dport 22 -j ACCEPT",
  },
  {
    engine: "nftables",
    chain: "input",
    action: "drop",
    set: "blocklist",
    expressed: true,
  },
  {
    engine: "nftables",
    chain: "input",
    action: "accept",
    state: "ESTABLISHED,RELATED",
    expressed: true,
  },
];

test("ruleMatch words a rule's match", () => {
  assert.equal(ruleMatch(rules[0]), "TCP, port 22");
  assert.equal(ruleMatch(rules[1]), "from set blocklist");
  assert.equal(
    ruleMatch({ engine: "ufw", action: "drop", expressed: true }),
    "Everything",
  );
});

test("filterRules searches words and native text, per engine", () => {
  assert.equal(filterRules(rules, "dport 22").length, 1);
  assert.equal(filterRules(rules, "", "nftables").length, 2);
  assert.equal(filterRules(rules, "blocklist", "ufw").length, 0);
  assert.equal(filterRules(rules, "established").length, 1);
});

test("an access log path is a log file under /var/log, /opt or /srv", () => {
  assert.equal(validProxyPath(""), true);
  assert.equal(validProxyPath("/var/log/traefik/access.log"), true);
  assert.equal(validProxyPath("/opt/pangolin/config/logs/access.json"), true);
  for (const bad of [
    "/etc/shadow",
    "/var/log/../etc/passwd.log",
    "/var/log/a b.log",
    "/var/log/a;rm.log",
    "var/log/x.log",
    "/var/log//x.log",
    "/srv/x.txt",
  ])
    assert.equal(validProxyPath(bad), false, bad);
});

test("proxy and Cloudflare states are words", () => {
  const h = {
    state: "ok",
    pangolin: true,
    collect: { proxyLog: true },
  } as unknown as ProxyHost;
  assert.equal(proxyStateText(h).text, "Reading Pangolin's Traefik");
  assert.equal(
    proxyStateText({ ...h, collect: { ...h.collect, proxyLog: false } }).text,
    "Turned off",
  );
  assert.equal(
    proxyStateText({ ...h, state: "not_found" }).text,
    "No proxy found",
  );
  assert.equal(cloudflareStateText("warning").tone, "warn");
  assert.equal(cloudflareStateText("").text, "Not read yet");
});

test("share is a whole percentage", () => {
  assert.equal(share(1, 0), "-");
  assert.equal(share(1, 400), "<1%");
  assert.equal(share(25, 100), "25%");
});

test("collectChanges lists traffic changes in sentences", () => {
  const before: Collect = {
    environmentId: "e1",
    proxyLog: true,
    proxyPath: "",
    traffic: false,
    trafficSeconds: 15,
    trafficDns: false,
    ids: true,
    idsFlows: false,
    idsPackets: false,
    version: 1,
  };
  assert.deepEqual(collectChanges(before, before), []);
  assert.deepEqual(collectChanges(before, { ...before, traffic: true }), [
    "Start sampling traffic every 15 seconds",
  ]);
  const on = { ...before, traffic: true };
  assert.deepEqual(
    collectChanges(on, { ...on, trafficSeconds: 5, trafficDns: true }),
    ["Sample traffic every 5 seconds", "Start noting names from DNS answers"],
  );
  assert.deepEqual(collectChanges(before, { ...before, trafficDns: true }), []);
  assert.deepEqual(collectChanges(on, { ...on, traffic: false }), [
    "Stop sampling traffic; records already kept stay until they expire",
  ]);
  assert.deepEqual(
    collectChanges(before, { ...before, idsFlows: true, idsPackets: true }),
    ["Use Suricata's flows for Traffic", "Keep the packet behind each alert"],
  );
});

test("traffic words state, direction, sources and remotes", () => {
  const h = {
    state: "ok",
    conntrack: "procfs",
    sockets: true,
    dns: "on",
  } as TrafficHost;
  assert.deepEqual(trafficStateText(h), { tone: "good", text: "Sampling" });
  assert.equal(trafficStateText({ ...h, state: "off" }).text, "Not collected");
  assert.equal(trafficStateText({ ...h, state: "unavailable" }).tone, "warn");
  assert.equal(trafficSources(h), "Connection tracking, sockets, DNS answers");
  assert.equal(
    trafficSources({ ...h, conntrack: "", sockets: false, dns: "" }),
    "-",
  );
  assert.equal(directionLabel("out"), "Outgoing");
  assert.equal(directionLabel("forward"), "Forwarded");
  assert.equal(remoteLabel({ address: "192.0.2.1", names: [] }), "192.0.2.1");
  assert.equal(
    remoteLabel({ remote: "192.0.2.1", names: ["a.example"] }),
    "a.example (192.0.2.1)",
  );
});

test("the scrubber moves back whole windows within 31 days", () => {
  const now = Date.parse("2026-12-10T12:00:00Z");
  assert.equal(scrubEnd(now, 24, 2), "2026-12-08T12:00:00.000Z");
  for (const h of [1, 24, 168])
    assert.ok(maxScrub(h) * h <= 31 * 24, `hours ${h}`);
});

const exposure: ExposureView = {
  servers: [
    {
      environmentId: "e1",
      name: "web-1",
      state: "ok",
      message: "",
      checkedAt: null,
      proxy: true,
      addresses: [{ address: "100.24.0.10", proofs: ["connection"], seen: "" }],
      ports: [
        {
          proto: "tcp",
          port: 22,
          binds: ["0.0.0.0"],
          process: "sshd",
          container: "",
          published: false,
          observed: ["Listening"],
          declared: [],
          status: "observed",
          scan: "",
          scanAt: null,
          exposed: true,
        },
        {
          proto: "tcp",
          port: 80,
          binds: [],
          process: "",
          container: "",
          published: false,
          observed: [],
          declared: ["Proxy entry"],
          status: "declared",
          scan: "",
          scanAt: null,
          exposed: false,
        },
        {
          proto: "tcp",
          port: 6379,
          binds: ["127.0.0.1"],
          process: "redis",
          container: "",
          published: false,
          observed: ["Listening"],
          declared: [],
          status: "observed",
          scan: "",
          scanAt: null,
          exposed: false,
        },
        {
          proto: "tcp",
          port: 8080,
          binds: ["0.0.0.0"],
          process: "",
          container: "app",
          published: true,
          observed: ["Published"],
          declared: ["Expected"],
          status: "both",
          scan: "",
          scanAt: null,
          exposed: true,
        },
      ],
      routers: [],
      routes: [
        {
          container: "app",
          level: "authenticated",
          detail: "",
          source: "pangolin",
        },
      ],
      expected: [],
      lastScanAt: null,
      mayReview: true,
    },
  ],
  records: [
    {
      name: "www.example.com",
      type: "A",
      content: "100.24.0.10",
      proxied: true,
      zone: "example.com",
      environmentId: "e1",
      server: "web-1",
    },
  ],
  dnsProblems: [],
  open: 1,
  high: 0,
  scans: {
    enabled: false,
    vantage: "",
    vantageName: "",
    vantageScanner: false,
    mayScan: false,
    approval: "broad",
    rate: 10,
    concurrency: 4,
    busy: false,
  },
  mayReview: true,
  checkedAt: "",
};

test("the exposure map says each port's status in words and leaves out loopback", () => {
  const g = exposureGraph(exposure);
  const port = (p: number) => g.nodes.find((n) => n.id === "port:e1:tcp/" + p);
  assert.equal(port(22)?.badge, "Unexpected");
  assert.equal(port(80)?.badge, "Not Seen");
  assert.equal(port(80)?.outlined, true);
  assert.equal(port(8080)?.badge, "Expected");
  assert.equal(port(6379), undefined);
  assert.ok(
    g.edges.some(
      (e) => e.from === "internet" && e.to === "dns:www.example.com",
    ),
  );
  assert.ok(
    g.edges.some(
      (e) => e.from === "dns:www.example.com" && e.to === "addr:100.24.0.10",
    ),
  );
  assert.ok(
    g.edges.some((e) => e.to === "ct:e1:app" && e.from === "port:e1:tcp/8080"),
  );
  assert.equal(new Set(g.nodes.map((n) => n.id)).size, g.nodes.length);
  assert.equal(exposureGraph(exposure, "other").nodes.length, 1);
  assert.equal(portStatusText("both"), "Declared and Observed");
});

test("parsePorts reads lists and ranges and holds to 1,024 ports", () => {
  assert.deepEqual(
    parsePorts("443, 22 8000-8002").ports,
    [22, 443, 8000, 8001, 8002],
  );
  assert.ok(parsePorts("70000").error);
  assert.ok(parsePorts("10-5").error);
  assert.ok(parsePorts("ssh").error);
  assert.ok(parsePorts("1-2000").error);
});

test("a scan is confirmed by typing exactly its target addresses", () => {
  const plan = {
    targets: [{ address: "100.24.0.10" }, { address: "100.24.0.11" }],
  } as unknown as ScanPlan;
  assert.equal(confirmMatches("100.24.0.11, 100.24.0.10", plan), true);
  assert.equal(confirmMatches("100.24.0.10", plan), false);
  assert.equal(
    confirmMatches("100.24.0.10 100.24.0.11 100.24.0.12", plan),
    false,
  );
});

test("holds end at most a year ahead", () => {
  const now = Date.parse("2026-12-01T00:00:00Z");
  assert.equal(holdUntil(7, now), "2026-12-08T00:00:00.000Z");
  assert.equal(
    holdUntil(9999, now),
    new Date(now + 365 * 86400_000).toISOString(),
  );
});
