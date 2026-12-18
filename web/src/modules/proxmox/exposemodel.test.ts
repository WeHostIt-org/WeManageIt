import { assert, test } from "../observe/lib/testing";
import { exposeProblem, internalOnly } from "./exposemodel";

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
  assert.equal(
    exposeProblem({ ...base, mode: "private", authProvider: "sso" }),
    "",
  );
  assert.match(
    exposeProblem({ ...base, mode: "private", hostname: "not a host" }),
    /DNS name/,
  );
  assert.match(exposeProblem({ ...base, mode: "private", port: 0 }), /port/);
});
