import { assert, test } from "../observe/lib/testing";
import {
  classLabels,
  classTone,
  findingLabels,
  intentText,
} from "./pathsmodel";

test("every path class and finding has a label", () => {
  for (const c of [
    "proxy-public",
    "proxy-auth",
    "mesh",
    "direct",
    "tunnel",
    "internal",
  ])
    assert.ok(classLabels[c], c);
  for (const f of [
    "private_exposed",
    "public_not_proxied",
    "public_no_route",
    "docker_bypass",
    "class_mismatch",
    "no_outbound",
  ])
    assert.ok(findingLabels[f], f);
});

test("direct paths stand out, protected ones do not", () => {
  assert.equal(classTone("direct"), "warn");
  assert.equal(classTone("proxy-auth"), "good");
  assert.equal(classTone("proxy-public"), "neutral");
});

test("intent text names where the intent came from", () => {
  assert.equal(intentText("undeclared", ""), "Not declared");
  assert.equal(intentText("mesh", "tag:production"), "mesh, by tag production");
  assert.equal(intentText("public", "server"), "public, for the Server");
  assert.equal(intentText("private", "service"), "private");
});
