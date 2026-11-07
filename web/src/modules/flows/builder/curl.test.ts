import { assert, test } from "../../observe/lib/testing";
import { parseCurl, words } from "./curl";

test("words splits quotes, escapes and continued lines", () => {
  assert.deepEqual(words(`curl -H 'A: b c' "x\\"y" a\\ b`), [
    "curl",
    "-H",
    "A: b c",
    'x"y',
    "a b",
  ]);
  assert.deepEqual(words("curl \\\n  -X POST ^\r\n url `\n -s"), [
    "curl",
    "-X",
    "POST",
    "url",
    "-s",
  ]);
  assert.deepEqual(words("a $'x\\ny'"), ["a", "x\ny"]);
  assert.throws(() => words("curl 'open"), /not closed/);
});

test("a GET with query parameters and headers", () => {
  const { parameters: p, notices } = parseCurl(
    `curl -sSL 'https://api.example.com/orders?status=open&q=a%20b' -H 'Accept: application/json' -A wmi/1`,
  );
  assert.equal(p.method, "GET");
  assert.equal(p.url, "https://api.example.com/orders");
  assert.deepEqual(p.query, [
    { name: "status", value: "open" },
    { name: "q", value: "a b" },
  ]);
  assert.deepEqual(p.headers, [
    { name: "Accept", value: "application/json" },
    { name: "User-Agent", value: "wmi/1" },
  ]);
  assert.equal(p.bodyType, "none");
  assert.deepEqual(notices, []);
});

test("a JSON body sets POST and the JSON body", () => {
  const { parameters: p } = parseCurl(
    `curl https://x.test/a -H "Content-Type: application/json" -d '{"name":"web-1","tags":["a"]}'`,
  );
  assert.equal(p.method, "POST");
  assert.equal(p.bodyType, "json");
  assert.equal(p.json, '{\n  "name": "web-1",\n  "tags": [\n    "a"\n  ]\n}');
  assert.deepEqual(p.headers, []);
  const j = parseCurl(`curl --json '{"a":1}' -XPUT x.test`).parameters;
  assert.equal(j.method, "PUT");
  assert.equal(j.url, "https://x.test");
  assert.equal(j.bodyType, "json");
});

test("form data, raw bodies and multipart", () => {
  const f = parseCurl(`curl x.test -d a=1 -d 'b=two%20words'`).parameters;
  assert.equal(f.bodyType, "form");
  assert.deepEqual(f.bodyFields, [
    { name: "a", value: "1" },
    { name: "b", value: "two words" },
  ]);
  const r = parseCurl(
    `curl x.test -X PATCH -H 'Content-Type: text/csv' --data-raw 'a,b'`,
  ).parameters;
  assert.equal(r.bodyType, "raw");
  assert.equal(r.raw, "a,b");
  assert.equal(r.contentType, "text/csv");
  assert.deepEqual(r.headers, []);
  const m = parseCurl(`curl x.test -F name=report -F file=@out.pdf`);
  assert.equal(m.parameters.bodyType, "multipart");
  assert.deepEqual(m.parameters.bodyFields, [
    { name: "name", value: "report" },
  ]);
  assert.match(m.notices.join(" "), /file in the form field file/);
});

test("-G puts the data in the query", () => {
  const { parameters: p } = parseCurl(
    `curl -G x.test/s -d q=web --data-urlencode 'n=a b'`,
  );
  assert.equal(p.method, "GET");
  assert.deepEqual(p.query, [
    { name: "q", value: "web" },
    { name: "n", value: "a b" },
  ]);
  assert.equal(p.bodyType, "none");
});

test("credentials are left out, with a notice", () => {
  const { parameters: p, notices } = parseCurl(
    `curl https://x.test -u kyle:hunter2 -H 'Authorization: Bearer sk-live-123' -H 'X-API-Key: k' -b 'session=abc' -H 'X-Trace: 1'`,
  );
  assert.deepEqual(p.headers, [{ name: "X-Trace", value: "1" }]);
  const text = JSON.stringify(p) + notices.join(" ");
  for (const secret of ["hunter2", "sk-live-123", "abc", '"k"'])
    assert.ok(!text.includes(secret), secret + " is left out");
  assert.match(notices[0], /Authorization header/);
  assert.match(notices[0], /-u/);
  assert.match(notices[0], /Credential/);
});

test("odd commands", () => {
  assert.throws(() => parseCurl("curl"), /Paste a cURL command/);
  assert.throws(() => parseCurl("curl -s -H 'A: b'"), /no URL/);
  assert.throws(() => parseCurl("curl -H"), /needs a value/);
  const h = parseCurl("curl -I x.test --max-time 5 --weird");
  assert.equal(h.parameters.method, "HEAD");
  assert.match(h.notices.join(" "), /--max-time, --weird/);
  const g = parseCurl("curl x.test -X GET -d a=1");
  assert.equal(g.parameters.bodyType, "none");
  assert.match(g.notices.join(" "), /sends no body/);
});
