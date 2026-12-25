import { assert, test } from "../observe/lib/testing";
import { formatDate } from "../../lib/datetime";
import {
  baseState,
  builtFrom,
  day,
  dayFrom,
  parseReleases,
  releaseLines,
  ruleText,
  searchPath,
  signature,
  type Base,
  type Check,
  type Root,
  type Rule,
} from "./model";

const check = (over: Partial<Check> = {}): Check => ({
  repository: "registry.example.com/team/web",
  digest: "sha256:a",
  state: "verified",
  signers: [],
  attestations: [],
  problems: [],
  checkedAt: "2026-12-01T00:00:00Z",
  ...over,
});
const key = { kind: "key" as const, root: "r1", name: "Release Key" };

test("an image nobody checked is not called unsigned", () => {
  assert.equal(
    signature({ check: null, digest: "sha256:a" }).label,
    "Not Checked",
  );
  assert.equal(
    signature({ check: null, digest: "" }).detail,
    "Not pulled from a registry",
  );
  assert.equal(
    signature({ check: check({ state: "unsigned" }), digest: "x" }).label,
    "Unsigned",
  );
  const bad = signature({
    check: check({ state: "unverified", problems: ["No trusted key."] }),
    digest: "x",
  });
  assert.equal(bad.tone, "bad");
  assert.equal(bad.detail, "No trusted key.");
  assert.equal(
    signature({ check: check({ signers: [key, key] }), digest: "x" }).detail,
    "Release Key",
  );
});

test("provenance names the source repository", () => {
  assert.equal(builtFrom(null), "");
  assert.equal(
    builtFrom(
      check({
        signers: [{ ...key, repository: "https://git.example.com/b" }],
        attestations: [
          { type: "x", signer: key },
          { type: "y", signer: key, repository: "https://git.example.com/a" },
        ],
      }),
    ),
    "https://git.example.com/a",
  );
});

test("a base that ended counts more than a newer build", () => {
  const b: Base = {
    name: "",
    outdated: false,
    error: "",
    system: "",
    ends: "",
    retired: false,
    proposalId: "",
    proposal: "",
  };
  assert.equal(baseState(b), null);
  assert.equal(
    baseState({ ...b, outdated: true, retired: true })?.label,
    "No More Updates",
  );
  assert.equal(baseState({ ...b, outdated: true })?.label, "Newer Build");
  assert.equal(
    baseState({ ...b, name: "debian:12", error: "Down." })?.label,
    "Not Checked",
  );
  assert.equal(baseState({ ...b, name: "debian:12" })?.label, "Current");
});

test("rules read as a sentence", () => {
  const rule: Rule = {
    id: "",
    name: "Ours",
    enabled: true,
    mode: "block",
    images: ["*"],
    environmentIds: [],
    signers: [],
    repositories: [],
  };
  const roots = [{ id: "r1", name: "Release Key" }] as Root[];
  assert.equal(ruleText(rule, roots), "Signed by any trusted key");
  assert.equal(
    ruleText(
      {
        ...rule,
        signers: [{ root: "r1", subject: "", issuer: "" }],
        repositories: ["https://git.example.com/team/*"],
      },
      roots,
    ),
    "Signed by Release Key, built from https://git.example.com/team/*",
  );
});

test("releases are read as they are written", () => {
  const list = [
    { system: "debian 12", ends: "2028-06-30" },
    { system: "alpine 3.18", ends: "2025-05-09" },
  ];
  assert.deepEqual(parseReleases(releaseLines(list) + "\n\n"), list);
  assert.equal(typeof parseReleases("debian 12"), "string");
  assert.equal(typeof parseReleases("debian 12 2028-13-40"), "string");
});

test("a package URL is searched as one", () => {
  assert.ok(
    searchPath(" pkg:npm/a@1 ", "", 0).includes("purl=pkg%3Anpm%2Fa%401"),
  );
  assert.ok(searchPath("openssl", "GPL", 50).endsWith("q=openssl&licence=GPL"));
  assert.equal(dayFrom(1, new Date("2026-12-31T12:00:00Z")), "2027-01-01");
});

test("an end date is the same day in every time zone", () => {
  assert.equal(
    day("2028-06-30"),
    formatDate(new Date(2028, 5, 30).toISOString()),
  );
});
