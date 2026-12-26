import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import {
  abilities,
  HealthCell,
  LeasesTable,
  movedText,
  type Lease,
} from "../connections/BackendUse";
import type { StoreChoice } from "./model";
import { AdoptView, MoveView } from "./Store";

const store: StoreChoice = {
  backend: "",
  prefix: "bao://",
  available: true,
  message: "",
  name: "bao",
  kind: "openbao",
  address: "https://bao.example.com:8200",
};
const move = (props: Partial<Parameters<typeof MoveView>[0]>) =>
  renderToStaticMarkup(
    <MoveView
      secret={{ name: "TOKEN", reference: false, detail: "" }}
      choices={[store]}
      message=""
      backend=""
      onBackend={() => {}}
      secondApprover={false}
      path=""
      onPath={() => {}}
      {...props}
    />,
  );

test("moving a secret out says who can then see it", () => {
  const html = move({});
  assert.ok(html.includes("can then see the value"));
  assert.ok(html.includes("Path in the Backend"));
  assert.ok(!html.includes("Another administrator"));
  assert.ok(move({ secondApprover: true }).includes("Another administrator"));
  const none = move({
    choices: [{ ...store, available: false, message: "There is no backend" }],
  });
  assert.ok(none.includes("There is no backend"));
  assert.ok(!none.includes("Path in the Backend"));
  assert.ok(move({ choices: [], message: "None" }).includes("None"));
  const azure = move({
    choices: [
      store,
      { ...store, backend: "main", name: "main", kind: "azure" },
    ],
    backend: "main",
  });
  assert.ok(azure.includes("Secret Name") && azure.includes("<select"));
  assert.ok(!html.includes("<select"));
  assert.ok(
    move({
      secret: { name: "T", reference: true, detail: "bao://secret/a#t" },
    }).includes("bao://secret/a#t"),
  );
});

test("a backend's abilities and health are named", () => {
  const no = { write: false, rotate: false, dynamic: false, transit: false };
  assert.equal(abilities({ read: true, ...no }), "Read");
  assert.equal(
    abilities({
      read: true,
      write: true,
      rotate: true,
      dynamic: true,
      transit: true,
    }),
    "Read, Write, Rotate, Database Accounts, Transit",
  );
  const html = renderToStaticMarkup(
    <HealthCell
      health={{
        state: "sealed",
        message: "Unseal it.",
        serverVersion: "",
        tokenExpiresAt: "2026-12-31T10:00:00Z",
        checkedAt: null,
      }}
    />,
  );
  assert.ok(html.includes("Sealed") && html.includes("Unseal it."));
  assert.ok(html.includes("Token ends"));
});

test("only active accounts can be revoked, and keys left behind are told", () => {
  const lease: Lease = {
    id: "l1",
    backend: "bao",
    role: "database/app",
    resourceName: "orders",
    jobId: "j1",
    state: "active",
    renewals: 0,
    issuedAt: "2026-12-22T10:00:00Z",
    expiresAt: "2026-12-22T11:00:00Z",
    endedAt: null,
    error: "",
  };
  const html = renderToStaticMarkup(
    <LeasesTable
      leases={[
        lease,
        { ...lease, id: "l2", state: "revoked", endedAt: lease.expiresAt },
      ]}
      onRevoke={() => {}}
    />,
  );
  assert.equal(html.split("<button").length - 1, 1);
  assert.ok(html.includes("Revoke the account of orders"));
  assert.equal(
    movedText({ moved: 1, left: 0, error: "" }),
    "1 workspace key moved.",
  );
  assert.ok(
    movedText({ moved: 2, left: 1, error: "Sealed." }).includes("1 could not"),
  );
});

test("letting Core change a value it did not create says what that means", () => {
  const html = renderToStaticMarkup(
    <AdoptView secret={{ name: "T", detail: "bao://secret/a#t" }} />,
  );
  assert.ok(html.includes("bao://secret/a#t"));
  assert.ok(html.includes("delete it") && html.includes("Another"));
});
