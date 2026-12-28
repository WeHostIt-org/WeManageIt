import { useRef, useState, type FormEvent } from "react";
import { Download, Plus, Upload } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { targetTitle } from "../../lib/target";
import {
  dayFrom,
  justifications,
  vexLabels,
  vexTones,
  type VEX,
  type VEXStatus,
} from "./model";

// VexPanel holds statements about whether a vulnerability matters for an
// image. "Not affected" and "fixed" hide the findings, through the
// exceptions of Vulnerabilities and their approval.
export default function VexPanel({
  admin,
  onChanged,
}: {
  admin: boolean;
  onChanged: () => void;
}) {
  const read = useList<VEX[]>("/supply-chain/vex");
  const [adding, setAdding] = useState(false),
    [old, setOld] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const file = useRef<HTMLInputElement>(null);
  async function act(fn: () => Promise<unknown>, done = "") {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const said = await fn();
      setNotice(typeof said === "string" ? said : done);
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy(false);
      void read.retry();
      onChanged();
    }
  }
  const take = (f: File) =>
    act(async () => {
      const r = await api<{ added: number; known: number; skipped: number }>(
        "/supply-chain/vex/import",
        "POST",
        { content: await f.text() },
      );
      return `${r.added} added, ${r.known} known already, ${r.skipped} left out because they name no image.`;
    });
  const list = read.data?.filter((v) => old || v.current);
  const add = admin && (
    <button
      type="button"
      onClick={() => {
        setError("");
        setAdding(true);
      }}
    >
      <Plus size={16} aria-hidden="true" />
      Add Statement
    </button>
  );
  return (
    <>
      {!adding && <ErrorBox error={error} />}
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {adding && (
        <StatementDialog
          busy={busy}
          error={error}
          onClose={() => setAdding(false)}
          onSave={async (body) => {
            if (
              await act(
                () => api("/supply-chain/vex", "POST", body),
                "Statement added.",
              )
            )
              setAdding(false);
          }}
        />
      )}
      <HelpTip doc="supplychain" section="VEX Statements">
        A statement says whether a vulnerability matters for an image. "Not
        affected" and "fixed" suppress the findings as an exception, which may
        need an approval first.
      </HelpTip>
      <div className="toolbar">
        <label className="check">
          <input
            type="checkbox"
            checked={old}
            onChange={(e) => setOld(e.target.checked)}
          />
          Show replaced statements
        </label>
        {!!read.data?.length && add}
        {admin && (
          <>
            <button
              type="button"
              disabled={busy}
              onClick={() => file.current?.click()}
            >
              <Upload size={16} aria-hidden="true" />
              Import
            </button>
            <input
              ref={file}
              type="file"
              hidden
              accept=".json,application/json"
              aria-label="VEX document"
              onChange={(e) => {
                const f = e.target.files?.[0];
                e.target.value = "";
                if (f) void take(f);
              }}
            />
          </>
        )}
        <a className="button" href="/api/supply-chain/vex/export" download>
          <Download size={16} aria-hidden="true" />
          Export
        </a>
      </div>
      <ListState
        read={read}
        loading="Loading statements"
        empty={
          <Empty title="No Statements" action={add || undefined}>
            Say why a vulnerability does not matter for an image, or import what
            its publisher says.
          </Empty>
        }
      >
        <TableWrap>
          <table aria-label="VEX statements">
            <thead>
              <tr>
                <th>Vulnerability</th>
                <th>Image</th>
                <th>Status</th>
                <th>Covers</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {list?.map((v) => (
                <tr key={v.id}>
                  <td>
                    <strong>{v.vulnerability}</strong>
                    <small>
                      {v.author || v.createdBy}, {formatDate(v.statedAt)}
                    </small>
                  </td>
                  <td>
                    <span className="mono">{v.product}</span>
                    {v.package && <small className="mono">{v.package}</small>}
                  </td>
                  <td>
                    <Badge tone={v.current ? vexTones[v.status] : "neutral"}>
                      {vexLabels[v.status]}
                    </Badge>
                    {!v.current && <small>Replaced by a newer one</small>}
                    <small>
                      {justifications.find(
                        ([j]) => j === v.justification,
                      )?.[1] ?? ""}
                      {v.justification && v.detail && ". "}
                      {v.detail}
                    </small>
                  </td>
                  <td>
                    {v.applied} {v.applied === 1 ? "image" : "images"}
                    {v.pending > 0 && (
                      <small>{v.pending} waiting for approval</small>
                    )}
                    {v.lapsed && (
                      <small>
                        not applied: {v.createdBy} is no longer an administrator
                      </small>
                    )}
                    <small>until {formatDate(v.expiresAt)}</small>
                  </td>
                  <td>
                    {admin && (
                      <ActionGroup
                        target={v.vulnerability}
                        main={[
                          {
                            label: "Remove",
                            danger: true,
                            disabled: busy,
                            onSelect: async () => {
                              if (
                                await confirmAction({
                                  title: targetTitle("Remove", {
                                    kind: "Statement",
                                    names: [v.vulnerability],
                                  }),
                                  body: "Findings it suppressed show again, unless an older statement covers them.",
                                  confirmLabel: "Remove Statement",
                                  danger: true,
                                })
                              )
                                void act(
                                  () =>
                                    api("/supply-chain/vex/" + v.id, "DELETE"),
                                  "Statement removed.",
                                );
                            },
                          },
                        ]}
                      />
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </>
  );
}

function StatementDialog({
  busy,
  error,
  onClose,
  onSave,
}: {
  busy: boolean;
  error: string;
  onClose: () => void;
  onSave: (b: Record<string, string>) => void;
}) {
  const [b, setBody] = useState({
    vulnerability: "",
    product: "",
    package: "",
    status: "not_affected" as VEXStatus,
    justification: "",
    detail: "",
    until: dayFrom(180),
  });
  const set = (p: Partial<typeof b>) => setBody((x) => ({ ...x, ...p }));
  return (
    <Modal title="Add VEX Statement" onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          const { until, ...body } = b;
          onSave({
            ...body,
            expiresAt: new Date(until + "T23:59:59").toISOString(),
          });
        }}
      >
        <ErrorBox error={error} />
        <Field label="Vulnerability">
          <input
            required
            maxLength={128}
            placeholder="CVE-2026-1234"
            value={b.vulnerability}
            onChange={(e) => set({ vulnerability: e.target.value })}
          />
        </Field>
        <Field
          label="Image"
          hint="Every version of it, or one when you add its digest."
        >
          <input
            required
            className="mono"
            maxLength={500}
            placeholder="registry.example.com/team/web"
            value={b.product}
            onChange={(e) => set({ product: e.target.value })}
          />
        </Field>
        <Field
          label="Package"
          hint="A name or package URL. Leave empty for the whole image."
        >
          <input
            className="mono"
            maxLength={500}
            value={b.package}
            onChange={(e) => set({ package: e.target.value })}
          />
        </Field>
        <Field label="Status">
          <select
            value={b.status}
            onChange={(e) => set({ status: e.target.value as VEXStatus })}
          >
            {Object.entries(vexLabels).map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        </Field>
        {b.status === "not_affected" && (
          <Field label="Why">
            <select
              value={b.justification}
              onChange={(e) => set({ justification: e.target.value })}
            >
              <option value="">Explained Below</option>
              {justifications.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Details">
          <textarea
            rows={3}
            maxLength={2000}
            required={b.status === "not_affected" && !b.justification}
            value={b.detail}
            onChange={(e) => set({ detail: e.target.value })}
          />
        </Field>
        <Field label="Look Again On" hint="At most a year from now.">
          <input
            required
            type="date"
            min={dayFrom(1)}
            max={dayFrom(364)}
            value={b.until}
            onChange={(e) => set({ until: e.target.value })}
          />
        </Field>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Add Statement
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
