import { assert, test } from "../observe/lib/testing";
import {
  askedFor,
  openable,
  registrable,
  servers,
  stackName,
  status,
  stepStatus,
  type Manifest,
  type Wiring,
} from "./types";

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

test("a setting the identity provider fills in is not asked for", () => {
  const app = {
    variables: [{ name: "PORT" }, { name: "SSO" }, { name: "ID" }],
    sso: {
      protocol: "oidc",
      note: "",
      redirectUris: ["${APP_URL}/callback"],
      fills: {
        enabled: "SSO",
        issuer: "",
        discovery: "",
        clientId: "ID",
        clientSecret: "SECRET",
      },
    },
  } as unknown as Manifest;
  const names = (provider: string) =>
    askedFor(app, provider, "").map((v) => v.name);
  assert.deepEqual(names(""), ["PORT", "SSO", "ID"]);
  assert.deepEqual(names("idp|1"), ["PORT"]);
  assert.deepEqual(registrable(app), true);
  assert.deepEqual(
    registrable({ ...app, sso: { ...app.sso!, protocol: "saml" } }),
    false,
  );
});

test("a shared database server replaces the app's own and its settings", () => {
  const app = {
    variables: [{ name: "PORT" }, { name: "DB_PASSWORD" }, { name: "DB_ROOT" }],
    database: { engine: "mariadb", unused: ["DB_ROOT"] },
  } as unknown as Manifest;
  const names = (server: string) =>
    askedFor(app, "", server).map((v) => v.name);
  assert.deepEqual(names(""), ["PORT", "DB_PASSWORD", "DB_ROOT"]);
  assert.deepEqual(names("s"), ["PORT", "DB_PASSWORD"]);
  const wiring = {
    databases: [
      { id: "a", engine: "mariadb" },
      { id: "b", engine: "postgres" },
    ],
  } as unknown as Wiring;
  assert.deepEqual(
    servers(app, wiring).map((d) => d.id),
    ["a"],
  );
  assert.deepEqual(
    servers({ variables: [] } as unknown as Manifest, wiring),
    [],
  );
});
