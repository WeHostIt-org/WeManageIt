import { assert, test } from "../observe/lib/testing";
import { openable, stackName, status, stepStatus } from "./types";

test("only http and https addresses open", () => {
  assert.deepEqual(
    openable("https://notes.example.com"),
    "https://notes.example.com/",
  );
  assert.deepEqual(
    openable("http://192.0.2.10:8080/x"),
    "http://192.0.2.10:8080/x",
  );
  for (const bad of [
    "javascript:alert(1)",
    " JaVaScRiPt:alert(1)",
    "data:text/html,x",
    "file:///etc/passwd",
    "notes.example.com",
    "",
  ])
    assert.deepEqual(openable(bad), undefined, bad);
});

test("a second install gets a free name", () => {
  assert.deepEqual(stackName("notes", []), "notes");
  assert.deepEqual(stackName("notes", ["notes", "notes-2"]), "notes-3");
});

test("states are words, never a guess", () => {
  const health = (state: string) => ({
    state,
    detail: "",
    running: 1,
    containers: 1,
  });
  assert.deepEqual(
    status({ state: "active", health: health("healthy") })[1],
    "Healthy",
  );
  assert.deepEqual(
    status({ state: "active", health: health("unknown") })[1],
    "Not Known",
  );
  assert.deepEqual(
    status({ state: "failed", health: health("healthy") })[1],
    "Failed",
  );
  assert.deepEqual(stepStatus("pending")[1], "Waiting");
});
