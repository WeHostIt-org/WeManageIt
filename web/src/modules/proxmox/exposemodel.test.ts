import { assert, test } from "../observe/lib/testing";
import {
  exposeProblem,
  exposureState,
  internalOnly,
  mayChange,
  mayRemove,
} from "./exposemodel";

test("internal needs nothing more", () => {
  assert.equal(exposeProblem(internalOnly), "");
});

test("public needs a reason and private a sign-in", () => {
  const base = {
    ...internalOnly,
    plugin: "example.proxy",
    hostname: "app.example.com",
    port: 8080,
  };
  assert.match(exposeProblem({ ...base, mode: "public" }), /reason/);
  assert.equal(
    exposeProblem({ ...base, mode: "public", note: "Public website" }),
    "",
  );
  assert.match(exposeProblem({ ...base, mode: "private" }), /sign-in/);
  assert.match(
    exposeProblem({ ...base, mode: "private", authProvider: "sso" }),
    /confirm/,
  );
  assert.equal(
    exposeProblem({
      ...base,
      mode: "private",
      authProvider: "sso",
      groups: ["ops"],
    }),
    "",
  );
  assert.equal(
    exposeProblem({
      ...base,
      mode: "private",
      authProvider: "sso",
      confirmNoGroups: true,
    }),
    "",
  );
  assert.match(
    exposeProblem({
      ...base,
      mode: "public",
      note: "Public website",
      hostname: "*.example.com",
    }),
    /wildcards/,
  );
  assert.match(
    exposeProblem({ ...base, mode: "private", hostname: "not a host" }),
    /DNS name/,
  );
  assert.match(exposeProblem({ ...base, mode: "private", port: 0 }), /port/);
});

test("an exposure that may be live never reads as internal", () => {
  assert.equal(exposureState("unknown")[1], "warn");
  assert.match(exposureState("unknown")[0], /Unknown/);
  assert.match(exposureState("orphaned")[0], /Orphaned/);
  assert.equal(mayChange("unknown"), true);
  assert.equal(mayChange("failed"), false);
  assert.equal(mayRemove("orphaned"), true);
  assert.equal(mayRemove("removed"), false);
});
