import { useState, type FormEvent } from "react";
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
import { Ago } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import {
  outcomeLabels,
  outcomeTones,
  shortName,
  startsText,
  type AllowedImage,
  type RefusedImage,
  type StartServer,
  type Starts,
} from "./model";

// StartsPanel shows what the agents do about containers that start outside
// a deployment, and which images may start all the same.
export default function StartsPanel({ admin }: { admin: boolean }) {
  const read = useList<Starts>("/supply-chain/starts", {
    isEmpty: (v) => v.servers.length === 0,
  });
  const [allowing, setAllowing] = useState<{
      server: StartServer;
      image: RefusedImage;
    } | null>(null),
    [error, setError] = useState("");
  async function end(server: StartServer, a: AllowedImage) {
    if (
      !(await confirmAction({
        title: `Stop Allowing ${shortName(a.reference)}?`,
        body: `On ${server.name}, the rules hold for it again from its next start. Running containers keep running.`,
        confirmLabel: "Stop Allowing",
      }))
    )
      return;
    setError("");
    try {
      await api(
        `/supply-chain/starts/allowed/${a.environmentId}/${encodeURIComponent(a.imageId)}`,
        "DELETE",
      );
      void read.retry();
    } catch (e) {
      setError(message(e));
    }
  }
  const mode = read.data?.mode ?? "allow";
  return (
    <section className="panel" aria-label="Starts outside a deployment">
      <h2>
        Starts Outside a Deployment{" "}
        <HelpTip doc="supplychain">
          A container someone starts by hand, or that comes back after a reboot,
          is checked by the Server's agent against the same rules.
        </HelpTip>
      </h2>
      <p className="muted">
        {startsText(mode)}
        {admin && mode === "allow" && " Change this under Settings."}
      </p>
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading="Loading the Servers"
        empty={<Empty title="No Images Yet">No Server runs a container.</Empty>}
      >
        {read.data && (
          <TableWrap>
            <table aria-label="Starts outside a deployment, by Server">
              <thead>
                <tr>
                  <th>Server</th>
                  <th>Agent</th>
                  <th>Images the Rules Do Not Accept</th>
                  <th>Allowed All the Same</th>
                </tr>
              </thead>
              <tbody>
                {read.data.servers.map((s) => (
                  <tr key={s.environmentId}>
                    <td>{s.name}</td>
                    <td>
                      {mode === "allow" ? (
                        <span className="muted">Not asked to watch</span>
                      ) : s.watching ? (
                        <Badge tone="good">Watching</Badge>
                      ) : (
                        <Badge tone="warn">Not Watching</Badge>
                      )}
                      {s.error && <div className="muted">{s.error}</div>}
                      {s.sentAt && (
                        <div className="muted">
                          <Ago at={s.sentAt} prefix="rules sent " />
                        </div>
                      )}
                    </td>
                    <td>
                      {s.images.length === 0 && (
                        <span className="muted">None</span>
                      )}
                      {s.images.map((i) => (
                        <div key={i.imageId}>
                          <code>{i.references[0] ?? i.imageId}</code>{" "}
                          <Badge tone={outcomeTones[i.outcome]}>
                            {outcomeLabels[i.outcome] ?? i.outcome}
                          </Badge>
                          <div className="muted">{i.reasons.join(" ")}</div>
                          {admin && (
                            <button
                              className="text-button"
                              onClick={() =>
                                setAllowing({ server: s, image: i })
                              }
                            >
                              Allow on This Server
                            </button>
                          )}
                        </div>
                      ))}
                    </td>
                    <td>
                      {s.allowed.length === 0 && (
                        <span className="muted">None</span>
                      )}
                      {s.allowed.map((a) => (
                        <div key={a.imageId}>
                          <code>{a.reference}</code>
                          <div className="muted">
                            {a.reason} ({a.createdBy})
                          </div>
                          {admin && (
                            <button
                              className="text-button"
                              onClick={() => void end(s, a)}
                            >
                              Stop Allowing
                            </button>
                          )}
                        </div>
                      ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </ListState>
      {allowing && (
        <AllowDialog
          {...allowing}
          onClose={() => setAllowing(null)}
          onSaved={() => {
            setAllowing(null);
            void read.retry();
          }}
        />
      )}
    </section>
  );
}

function AllowDialog({
  server,
  image,
  onClose,
  onSaved,
}: {
  server: StartServer;
  image: RefusedImage;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [reason, setReason] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/supply-chain/starts/allowed", "POST", {
        environmentId: server.environmentId,
        imageId: image.imageId,
        reason: reason.trim(),
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Allow an Image" onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <p>
          <code>{image.references[0] ?? image.imageId}</code> may start on{" "}
          {server.name} whatever the rules say. A newer build of it is checked
          again, and deployments still follow the rules.
        </p>
        <Field label="Reason" required>
          <input
            value={reason}
            maxLength={500}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !reason.trim()}
          >
            {busy ? "Saving…" : "Allow Image"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
