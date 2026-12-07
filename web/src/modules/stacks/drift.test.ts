import { assert, test } from "../observe/lib/testing";
import { behindText, diffPath, differsText, fixPlan } from "./drift";

test("drift headlines", () => {
  assert.equal(
    behindText({ behind: 3, behindUnknown: false }),
    "Behind origin by 3 commits",
  );
  assert.equal(
    behindText({ behind: 1, behindUnknown: false }),
    "Behind origin by 1 commit",
  );
  assert.equal(
    behindText({ behind: 0, behindUnknown: true }),
    "Behind origin by more than 500 commits, or not on the branch",
  );
  assert.equal(
    differsText({ files: 2, images: 1, behind: 1 }),
    "Running config differs from Git: 2 files, 1 image",
  );
  assert.equal(
    differsText({ env: 1, services: 3 }),
    "Running config differs from Git: 1 env key, 3 services",
  );
  assert.equal(differsText({ behind: 1 }), "");
});

test("diff paths of drift items", () => {
  const git = (key: string) => diffPath({ key, detector: "git-stack" });
  assert.equal(git("file deploy/compose.yaml"), "deploy/compose.yaml");
  assert.equal(git("env deploy/.env: DB_PASSWORD"), "deploy/.env");
  assert.equal(git("env deploy/.env"), "deploy/.env");
  assert.equal(git("file (more)"), "");
  assert.equal(git("behind"), "");
  assert.equal(diffPath({ key: "service web: image", detector: "stack" }), "");
});

test("Deploy From Git's plan", () => {
  const item = (category: string, key: string, kind: string, actual = "") => ({
    id: key,
    detector: "git-stack",
    key,
    kind,
    desired: "",
    actual,
    diff: "",
    firstSeen: "",
    category,
    pending: false,
  });
  const items = [
    item("files", "file deploy/compose.yaml", "changed", "modified"),
    item("files", "file deploy/nginx.conf", "changed", "modified"),
    item("files", "file deploy/site", "changed", "a directory on the Server"),
    item("files", "file deploy/logo.png", "missing", "not on the Server"),
    item(
      "files",
      "file deploy/secret.key",
      "unknown",
      "could not be read: denied",
    ),
    item("env", "env deploy/.env: TOKEN", "changed"),
    item("behind", "behind", "behind"),
  ];
  const head = "b".repeat(40);
  const away = fixPlan({ items, head }, false);
  assert.equal(
    away.line,
    "Deploy From Git overwrites 3 changed files, restores 1 missing file and resets 1 env key. Files Git does not track, such as data and uploads, are kept.",
  );
  assert.deepEqual(away.keepable, ["deploy/compose.yaml", "deploy/nginx.conf"]);
  assert.deepEqual(
    away.attention.map((a) => a.key),
    ["file deploy/secret.key"],
  );
  assert.ok(away.overwritten.includes("The directory moved to bbbbbbbbbbbb"));
  // In a working directory, a directory where Git has a file is not replaced.
  const inPlace = fixPlan({ items, head }, true);
  assert.deepEqual(
    inPlace.attention.map((a) => a.key),
    ["file deploy/site", "file deploy/secret.key"],
  );
  assert.equal(
    fixPlan(
      {
        items: [item("unchecked", "unchecked", "unknown", "no WMI_PROJECTS")],
        head,
      },
      false,
    ).attention[0].reason,
    "no WMI_PROJECTS",
  );
  assert.equal(
    fixPlan({ items: [], head }, false).line,
    "Deploy From Git writes the commit's files again. Files Git does not track, such as data and uploads, are kept.",
  );
});
