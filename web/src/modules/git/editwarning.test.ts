import { assert, test } from "../observe/lib/testing";
import { editWarning, waitingJobs } from "./editwarning";

test("only a repository with a snapshot or pending work warns", () => {
  assert.equal(editWarning(undefined, 0), "");
  assert.equal(editWarning({ lastCommit: "" }, 0), "");
  assert.equal(
    editWarning({ lastCommit: "abc" }, 0),
    "Saving changes clears the previous snapshot.",
  );
  assert.equal(
    editWarning({ lastCommit: "" }, 1),
    "Pending jobs with the old configuration will fail for review.",
  );
  assert.ok(editWarning({ lastCommit: "abc" }, 2).includes(". Pending jobs"));
});

test("waitingJobs counts the repository's own git jobs", () => {
  const job = (kind: string, label: string) => ({ kind, label });
  assert.equal(
    waitingJobs("services", [
      job("git.sync", "services"),
      job("git.deploy", "services · webhook"),
      job("git.sync", "services-two"),
      job("compose.deploy", "services"),
    ]),
    2,
  );
});
