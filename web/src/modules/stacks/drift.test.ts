import { assert, test } from "../observe/lib/testing";
import { behindText, diffPath, differsText } from "./drift";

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
