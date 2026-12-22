import { renderToStaticMarkup as html } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import {
  TenantRequests,
  TenantSecretsTable,
  type TenantSecret,
  type TenantSecretRequest,
} from "./TenantSecrets";
import { RevealView } from "../secrets/RevealDialog";

const secret: TenantSecret = {
  id: "s1",
  name: "DB_PASSWORD",
  purpose: "The shop's database",
  version: 1,
  changedAt: "2026-12-01T10:00:00Z",
  changedBy: "ann",
  usedAt: null,
  stacks: ["shop"],
};
const none = () => {};

test("a member sees names and uses, and only managers see actions", () => {
  const table = (manage: boolean) =>
    html(
      <TenantSecretsTable
        items={[secret]}
        manage={manage}
        onReveal={none}
        onEdit={none}
        onDelete={none}
      />,
    );
  const seen = table(false);
  assert.ok(/DB_PASSWORD/.test(seen));
  assert.ok(/shop/.test(seen));
  assert.ok(/Never/.test(seen));
  assert.ok(!/<button/.test(seen));
  assert.ok(/Reveal/.test(table(true)));
});

test("the person who asked cannot answer, and only they can open", () => {
  const request: TenantSecretRequest = {
    id: "r1",
    kind: "reveal",
    secretId: "s1",
    secretName: "DB_PASSWORD",
    username: "ann",
    reason: "Checking a sign-in",
    state: "waiting",
    approver: "",
    createdAt: "2026-12-01T10:00:00Z",
    mine: true,
  };
  const row = (r: TenantSecretRequest) =>
    html(<TenantRequests requests={[r]} onAnswer={none} onOpen={none} />);
  assert.ok(!/<button/.test(row(request)));
  assert.ok(/Approve.*Reject/s.test(row({ ...request, mine: false })));
  assert.ok(/Open Value/.test(row({ ...request, state: "approved" })));
  assert.ok(
    !/<button/.test(row({ ...request, state: "approved", mine: false })),
  );
  assert.ok(!/<button/.test(row({ ...request, state: "done" })));
  const off = row({
    ...request,
    kind: "settings",
    secretId: "",
    secretName: "",
    mine: false,
  });
  assert.ok(/Stop requiring a second Admin.*Approve/s.test(off));
});

test("a tenant's waiting reveal points at its own tab", () => {
  const out = html(
    <RevealView
      name="DB_PASSWORD"
      state={{ step: "waiting" }}
      secondApprover
      tenant
      reason=""
      onReason={none}
      onSend={none}
      onHide={none}
      onCopy={none}
      onClose={none}
    />,
  );
  assert.ok(/another Owner or Admin/.test(out));
  assert.ok(!/under Approvals/.test(out));
});
