// Moving what uses a repository to another saved repository: the chosen
// Git Stacks (Change Repository on Compose Stacks), or everything that uses
// one repository (Move Everything To Another Repository, Merge Into on Git
// Repositories). A preview checks each Git Stack's files in the target and
// lets its branch and run directory be changed; applying redeploys nothing.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Status } from "../../components/workspace";
import { DeleteDialog } from "./GitIntegration";
import {
  KIND_LABELS,
  commitWords,
  stateWords,
  type MoveItem,
  type MovePlan,
} from "./move";
import { HelpTip } from "../../components/HelpTip";

export type MoveRepo = { id: string; name: string; remote?: string };
type Override = { id: string; branch: string; runDirectory: string };
export default function RepositoryMove({
  from,
  stacks,
  target: initialTarget = "",
  onClose,
  onMoved,
}: {
  /** from moves everything that uses this repository. */
  from?: MoveRepo;
  /** stacks moves these Git Stacks. */
  stacks?: { id: string; name: string }[];
  target?: string;
  onClose: () => void;
  onMoved: () => void;
}) {
  const [repos, setRepos] = useState<MoveRepo[] | null>(null),
    [target, setTarget] = useState(initialTarget),
    [plan, setPlan] = useState<MovePlan | null>(null),
    [overrides, setOverrides] = useState<Record<string, Override>>({}),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [removing, setRemoving] = useState<{ id: string; name: string } | null>(
      null,
    ),
    [removed, setRemoved] = useState<string[]>([]);
  useEffect(() => {
    api<MoveRepo[]>("/git/repositories")
      .then(setRepos)
      .catch((e) => setError(message(e)));
  }, []);
  const choices = (repos ?? []).filter((r) => r.id !== from?.id);
  const fromRemote = repos?.find((r) => r.id === from?.id)?.remote;
  async function preview(apply = false) {
    setBusy(true);
    try {
      const v = await api<MovePlan>("/git/repository-moves", "POST", {
        target,
        ...(from ? { from: from.id } : { stacks: stacks?.map((s) => s.id) }),
        overrides: Object.values(overrides),
        apply,
      });
      setPlan(v);
      setError("");
      if (apply) onMoved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function edit(it: MoveItem, change: Partial<Override>) {
    setOverrides((o) => ({
      ...o,
      [it.id]: {
        id: it.id,
        branch: o[it.id]?.branch ?? it.branch ?? "",
        runDirectory: o[it.id]?.runDirectory ?? it.runDirectory,
        ...change,
      },
    }));
  }
  const ready = plan?.items.filter((i) => i.state === "ready").length ?? 0;
  const targetName =
    plan?.targetName ?? repos?.find((r) => r.id === target)?.name ?? "";
  const title = from
    ? "Move Everything From " + from.name
    : "Change Repository for " +
      (stacks?.length === 1 ? stacks[0].name : `${stacks?.length} Stacks`);
  return (
    <>
      <Modal title={title} onClose={onClose} wide>
        <Field label="Move To">
          <select
            value={target}
            disabled={busy || !!plan?.applied}
            onChange={(e) => {
              setTarget(e.target.value);
              setPlan(null);
              setOverrides({});
            }}
          >
            <option value="">Choose a repository</option>
            {choices.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
                {fromRemote && r.remote === fromRemote ? " (same remote)" : ""}
              </option>
            ))}
          </select>
        </Field>
        <p className="notice">
          Nothing is redeployed: everything keeps running as it is. A Stack
          keeps its deployed commit when {targetName || "the new repository"}{" "}
          has it; otherwise it shows as needing a deploy. Credentials are not
          copied: moved items use the new repository's own account.
        </p>
        {plan && (
          <div className="table-wrap">
            <table className="move-plan">
              <caption className="sr-only">What moves</caption>
              <thead>
                <tr>
                  <th scope="col">Item</th>
                  <th scope="col">State</th>
                  <th scope="col">Branch and Path</th>
                  <th scope="col">What Happens</th>
                </tr>
              </thead>
              <tbody>
                {plan.items.map((it) => {
                  const s = stateWords(it),
                    editable =
                      !plan.applied &&
                      it.kind === "stack" &&
                      !it.sameRemote &&
                      (it.state === "adjust" ||
                        it.state === "ready" ||
                        !!overrides[it.id]),
                    o = overrides[it.id];
                  return (
                    <tr key={it.kind + it.id}>
                      <th scope="row">
                        {it.name}
                        <HelpTip as="small" doc="git">
                          {KIND_LABELS[it.kind] ?? it.kind}
                          {it.fromName ? " · from " + it.fromName : ""}
                        </HelpTip>
                      </th>
                      <td>
                        <Status tone={s.tone}>{s.text}</Status>
                        {it.sameRemote && (
                          <HelpTip as="small" doc="git">
                            Same remote
                          </HelpTip>
                        )}
                      </td>
                      <td>
                        {editable ? (
                          <div className="move-paths">
                            <Field label={"Branch for " + it.name}>
                              <input
                                value={o?.branch ?? it.branch ?? ""}
                                onChange={(e) =>
                                  edit(it, { branch: e.target.value })
                                }
                              />
                            </Field>
                            <Field label={"Run Directory for " + it.name}>
                              <input
                                value={o?.runDirectory ?? it.runDirectory}
                                placeholder="Repository root"
                                onChange={(e) =>
                                  edit(it, { runDirectory: e.target.value })
                                }
                              />
                            </Field>
                          </div>
                        ) : it.kind === "stack" ? (
                          <span className="mono">
                            {(it.branch || "default branch") +
                              " · " +
                              (it.runDirectory || "/")}
                          </span>
                        ) : (
                          it.detail || ""
                        )}
                      </td>
                      <td>
                        {it.missing && it.missing.length > 0 && (
                          <p>
                            Missing in {plan.targetName}:{" "}
                            <span className="mono">
                              {it.missing.join(", ")}
                            </span>
                          </p>
                        )}
                        {it.reason && <p>{it.reason}</p>}
                        {commitWords(it) && <p>{commitWords(it)}</p>}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
            {plan.items.length === 0 && <p>Nothing uses this repository.</p>}
            {plan.hidden > 0 && (
              <p>
                {plan.hidden} more you may not change will stay where they are.
              </p>
            )}
          </div>
        )}
        {plan?.applied &&
          plan.unused
            .filter((u) => !removed.includes(u.id))
            .map((u) => (
              <div className="notice" key={u.id}>
                <p>
                  Nothing uses <strong>{u.name}</strong> now. It stays until you
                  delete it.
                </p>
                <button type="button" onClick={() => setRemoving(u)}>
                  Delete {u.name}
                </button>
              </div>
            ))}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            {plan?.applied ? "Close" : "Cancel"}
          </button>
          {!plan?.applied && (
            <button
              type="button"
              disabled={busy || !target}
              onClick={() => preview(false)}
            >
              {plan ? "Check Again" : "Preview"}
            </button>
          )}
          {plan && !plan.applied && (
            <button
              type="button"
              className="primary"
              disabled={busy || ready === 0}
              onClick={() => preview(true)}
            >
              {busy
                ? "Working…"
                : `Move ${ready} ${ready === 1 ? "Item" : "Items"}`}
            </button>
          )}
        </div>
      </Modal>
      {removing && (
        <DeleteDialog
          of="repositories"
          id={removing.id}
          name={removing.name}
          onClose={() => setRemoving(null)}
          onDeleted={() => {
            setRemoved((r) => [...r, removing.id]);
            setRemoving(null);
            onMoved();
          }}
        />
      )}
    </>
  );
}
