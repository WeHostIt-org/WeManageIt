import { assert, test } from "../modules/observe/lib/testing";
import { releaseNotes, repoPath, wikiText } from "./release-notes";

const hash = "0123456789abcdef0123456789abcdef01234567";
const changelog = `# Changelog

How versions are chosen. See internal/release for the rules.

## 1.2.0 — 2026-01-02

### Features

- Add a thing ([\`01234567\`](https://git.example.com/a/b/-/commit/${hash}))
- Read [the guide](https://example.com) (again)
`;

test("release notes keep every change and drop the commit links", () => {
  const text = releaseNotes(changelog);
  assert.ok(text.startsWith("# Release Notes\n"));
  assert.ok(
    text.endsWith(
      "## 1.2.0 — 2026-01-02\n\n### Features\n\n- Add a thing\n- Read [the guide](https://example.com) (again)\n",
    ),
    text,
  );
  assert.ok(!text.includes("internal/release"));
  assert.equal(releaseNotes(changelog.replace(/\n/g, "\r\n")), text);
});

test("a changelog without a release yet is only the opening", () => {
  assert.ok(releaseNotes("# Changelog\n").startsWith("# Release Notes\n"));
});

test("only the changelog is rewritten, and root documents keep their path", () => {
  assert.equal(wikiText("GIT.md", changelog), changelog);
  assert.equal(repoPath("CHANGELOG.md"), "CHANGELOG.md");
  assert.equal(repoPath("GIT.md"), "docs/GIT.md");
});
