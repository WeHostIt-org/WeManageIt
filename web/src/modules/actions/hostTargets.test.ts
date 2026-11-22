import { assert, test } from "../observe/lib/testing";
import {
  hostCapable,
  hostLabel,
  statusTone,
  targetsSummary,
  toggled,
  waiverNote,
} from "./hostTargets";

test("only host languages, labelled for hosts", () => {
  assert.deepEqual(
    ["sh", "bash", "python", "perl", "powershell", "ruby", "deno"].map(
      hostCapable,
    ),
    [true, true, true, true, true, false, false],
  );
  assert.equal(hostLabel("bash"), "Bash (Host)");
  assert.equal(hostLabel("sh"), "POSIX Shell (Host)");
});

test("the picker summary counts runs and skips by reason", () => {
  assert.equal(
    targetsSummary({}, null),
    "Choose Servers, tags or Fleet groups.",
  );
  assert.equal(targetsSummary({ tags: ["web"] }, null), "Finding the Servers…");
  assert.equal(
    targetsSummary(
      { tags: ["web"] },
      { run: [{ id: "a", name: "web-01" }], skipped: [] },
    ),
    "Runs on 1 Server.",
  );
  assert.equal(
    targetsSummary(
      { fleets: ["g"], servers: ["d"] },
      {
        run: [
          { id: "a", name: "web-01" },
          { id: "b", name: "web-02" },
        ],
        skipped: [
          { id: "c", name: "media-02", reason: "Host Scripts Not Enabled" },
          { id: "d", name: "edge", reason: "Agent Runs in a Container" },
          { id: "e", name: "media-03", reason: "Host Scripts Not Enabled" },
        ],
      },
    ),
    "Runs on 2 Servers. Skips 3: 2 Host Scripts Not Enabled, 1 Agent Runs in a Container.",
  );
  assert.equal(
    targetsSummary({ tags: ["x"] }, { run: [], skipped: [] }),
    "Runs on no Server.",
  );
});

test("the waiver names the deployed version it applies to", () => {
  assert.equal(
    waiverNote(4),
    "Applies to deployed version 4 only. Deploying a new version turns this off.",
  );
});

test("chips toggle and statuses have tones", () => {
  assert.deepEqual(toggled(["a"], "b"), ["a", "b"]);
  assert.deepEqual(toggled(["a", "b"], "a"), ["b"]);
  assert.deepEqual(toggled(undefined, "a"), ["a"]);
  assert.equal(statusTone("succeeded"), "good");
  assert.equal(statusTone("failed"), "bad");
  assert.equal(statusTone("offline"), "warn");
  assert.equal(statusTone("running"), "neutral");
});
