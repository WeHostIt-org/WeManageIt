import { assert, test } from "../observe/lib/testing";
import { pulling, recreatable, short, summary, type PullResult } from "./pull";

const result = (over: Partial<PullResult> = {}): PullResult => ({
  jobId: "j",
  stackId: "s",
  pulledAt: "2026-11-02T08:00:00Z",
  services: [
    {
      service: "web",
      image: "nginx:latest",
      running: { id: "sha256:old", digest: "sha256:aaaaaaaaaaaaaaaa" },
      before: { id: "sha256:old" },
      after: { id: "sha256:new", digest: "sha256:bbbbbbbbbbbbbbbb" },
      state: "updated",
      recreate: true,
    },
    {
      service: "db",
      image: "postgres:16",
      running: { id: "sha256:pg" },
      before: { id: "sha256:pg" },
      after: { id: "sha256:pg" },
      state: "current",
      recreate: false,
    },
  ],
  ...over,
});

test("pulling reads the services' states from progress", () => {
  assert.deepEqual(
    pulling({
      data: {
        images: [
          { service: "web", image: "nginx", state: "pulling" },
          null,
          { image: "x" },
        ],
      },
    }),
    [{ service: "web", image: "nginx", state: "pulling" }],
  );
  assert.deepEqual(pulling(undefined), []);
  assert.deepEqual(pulling({ data: { images: "no" } }), []);
});

test("recreatable lists services running an older image", () => {
  assert.deepEqual(recreatable(result()), ["web"]);
  assert.deepEqual(recreatable(null), []);
});

test("short prefers the digest and drops sha256", () => {
  assert.equal(
    short({ id: "sha256:0123456789abcdef", digest: "sha256:fedcba9876543210" }),
    "fedcba987654",
  );
  assert.equal(short({ id: "sha256:0123456789abcdef" }), "0123456789ab");
  assert.equal(short({}), "—");
});

test("summary says what the pull found", () => {
  assert.equal(
    summary(result()),
    "1 newer image was pulled. 1 service runs an older image until recreated.",
  );
  const current = result();
  current.services = [current.services[1]];
  assert.equal(summary(current), "Every image is already the latest.");
  const skipped = result();
  skipped.services = [{ ...current.services[0], state: "skipped" }];
  assert.equal(
    summary(skipped),
    "Compose skipped 1 image, so it was not checked for a newer one.",
  );
  assert.equal(
    summary({ ...current, failed: "Compose pull failed" }),
    "The pull failed before any newer image arrived.",
  );
  const pulledOnly = result();
  pulledOnly.services[0].recreate = false;
  assert.equal(
    summary(pulledOnly),
    "1 newer image was pulled. Every service already runs it.",
  );
});
