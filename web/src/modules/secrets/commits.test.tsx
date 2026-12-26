import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import {
  CommitTable,
  repositoryState,
  type CommitFinding,
  type CommitRepository,
} from "./Commits";

const finding: CommitFinding = {
  id: "f1",
  repositoryId: "r1",
  repository: "infra",
  path: "prod/.env",
  line: 3,
  kind: "password",
  kindLabel: "Password",
  commit: "0123456789abcdef",
  commitAt: "2026-01-02T03:04:05Z",
  whole: false,
  url: "https://git.example.com/infra/-/commit/0123456789abcdef",
  status: "open",
  note: "",
  statusBy: "",
  statusAt: null,
  foundAt: "2026-01-02T03:05:00Z",
};

test("a finding in a commit names its place and links only to https", () => {
  const html = renderToStaticMarkup(
    <CommitTable
      items={[
        finding,
        {
          ...finding,
          id: "f2",
          url: "javascript:alert(1)",
          whole: true,
          status: "false_positive",
          statusBy: "ann",
          note: "A sample",
        },
      ]}
      onMark={() => undefined}
    />,
  );
  assert.ok(html.includes("prod/.env") && html.includes("0123456789"));
  assert.equal(html.split("<a ").length, 2);
  assert.ok(!html.includes("javascript:"));
  assert.ok(html.includes("Not a Secret") && html.includes("ann: A sample"));
  assert.ok(html.includes("There since this commit or before"));
});

test("a repository says how far it was read", () => {
  const r: CommitRepository = {
    id: "r1",
    name: "infra",
    branch: "main",
    excluded: false,
    head: "",
    commits: 0,
    partial: false,
    error: "",
    checkedAt: null,
    scannedAt: null,
    open: 0,
  };
  assert.equal(repositoryState(r, true).text, "Waiting for the first scan");
  assert.equal(repositoryState(r, false).text, "Not scanned");
  const read = { ...r, scannedAt: "2026-01-02T03:04:05Z" };
  assert.equal(repositoryState(read, true).tone, "good");
  assert.equal(repositoryState({ ...read, partial: true }, true).tone, "warn");
  assert.equal(repositoryState({ ...read, error: "x" }, true).tone, "bad");
  assert.equal(
    repositoryState({ ...read, error: "x", excluded: true }, true).text,
    "Left out",
  );
});
