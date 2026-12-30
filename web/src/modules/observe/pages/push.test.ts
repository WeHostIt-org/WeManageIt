import { assert, test } from "../lib/testing";
import {
  defaultConfig,
  droppedWords,
  hostPort,
  protocols,
  sampleFor,
  slugFrom,
  snippets,
  summary,
} from "./push";

test("every protocol has snippets that use Core's address", () => {
  for (const p of protocols) {
    const list = snippets(p.id, "https://wmi.example.com/", {
      slug: "builds",
      gatewayHost: "10.0.0.5",
    });
    assert.ok(list.length >= 2, p.id);
    for (const s of list) {
      assert.ok(s.text.length > 0, `${p.id} ${s.client}`);
      if (p.gateway) assert.match(s.text, /10\.0\.0\.5/);
      else assert.match(s.text, /wmi\.example\.com/);
      // Snippets never hold a real token, only the placeholder.
      assert.doesNotMatch(s.text, /wmi_ingest_[A-Za-z0-9]/);
    }
  }
});

test("snippets point at the protocol's endpoint", () => {
  const core = "https://wmi.example.com";
  assert.match(snippets("loki", core)[0].text, /\/loki\/api\/v1\/push/);
  assert.match(snippets("influx", core)[0].text, /\/ingest\/influx"/);
  assert.match(snippets("elastic", core)[0].text, /Path\s+\/ingest\/elastic/);
  assert.match(
    snippets("datadog", core)[0].text,
    /dd_url: https:\/\/wmi\.example\.com\/ingest\/datadog\n/,
  );
  assert.match(
    snippets("http", core, { slug: "builds" })[0].text,
    /\/ingest\/v1\/http\/builds/,
  );
  assert.match(snippets("statsd", core, { port: "9000" })[0].text, / 9000$/);
});

test("hostPort reads ports and TLS", () => {
  assert.deepEqual(hostPort("https://a.example"), {
    host: "a.example",
    port: "443",
    tls: true,
  });
  assert.deepEqual(hostPort("http://a.example:8080"), {
    host: "a.example",
    port: "8080",
    tls: false,
  });
  assert.equal(hostPort("not a url").host, "<core host>");
});

test("reports read as words", () => {
  assert.equal(
    summary({
      accepted: 3,
      rejected: 1,
      rejections: [],
      dropped: { "string field": 2 },
    }),
    "3 accepted, 1 rejected, 2 dropped",
  );
  assert.equal(
    summary({ accepted: 0, rejected: 0, rejections: [] }),
    "0 accepted, 0 rejected",
  );
  assert.equal(
    droppedWords({ "string field": 1, "boolean field": 2 }),
    "2 boolean fields, 1 string field",
  );
});

test("samples and defaults", () => {
  const now = new Date("2026-12-10T09:00:00Z");
  assert.match(sampleFor("influx", now), /1796893200000000000/);
  assert.equal(JSON.parse(sampleFor("loki", now)).streams.length, 1);
  assert.equal(sampleFor("http", now), "");
  assert.deepEqual(defaultConfig("graphite"), {
    templates: [],
    flushSeconds: 15,
  });
  assert.equal(slugFrom("  Build Events!  "), "build-events");
});
