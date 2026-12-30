// AI Knowledge inside a tenant (docs/AI-ASSISTANT.md, "Inside a Tenant"):
// a search by meaning over the tenant's own Docs pages, Runbooks and
// incidents. Members find only what they may open; Owners and Admins turn
// it on or off and index it again.
import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw, Search } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field } from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import { docsHash } from "../docs/model";

export type Knowledge = {
  on: boolean;
  state: "idle" | "running" | "done" | "failed";
  finishedAt?: string | null;
  error: string;
  stored: Record<string, number>;
  skipped: number;
  limit: number;
};
type Hit = { source: string; ref: string; title: string; text: string };
type Found = Hit & { href: string };

const base = "/tenant/knowledge";
const kinds: Record<string, string> = {
  docs: "Docs Page",
  runbook: "Runbook",
  incident: "Incident",
};

/** stateText says how the store stands. */
export function stateText(k: Knowledge): string {
  if (k.state === "running")
    return "Reading your Docs, Runbooks and incidents…";
  if (k.state === "failed") return `Indexing failed: ${k.error}`;
  const n = Object.values(k.stored).reduce((a, b) => a + b, 0);
  const of = n === 1 ? "1 passage" : `${n.toLocaleString()} passages`;
  return k.skipped > 0
    ? `${of}, the most it holds. ${k.skipped === 1 ? "1 item was" : `${k.skipped} items were`} left out.`
    : of;
}

/** hrefOf is where a passage's item opens. A Docs page's address holds its
 * space and path, so it is asked for first. */
async function hrefOf(h: Hit): Promise<string> {
  if (h.source === "runbook") return "#runbook/" + encodeURIComponent(h.ref);
  if (h.source === "incident") return "#incident/" + encodeURIComponent(h.ref);
  const p = await api<{ spaceKey: string; path: string }>(
    "/docs/pages/" + encodeURIComponent(h.ref),
  );
  return docsHash(p.spaceKey, p.path);
}

export default function TenantKnowledge({ manage }: { manage: boolean }) {
  const [k, setK] = useState<Knowledge | null>(null),
    [error, setError] = useState(""),
    [q, setQ] = useState(""),
    [found, setFound] = useState<{ q: string; hits: Found[] } | null>(null),
    [busy, setBusy] = useState("");
  const load = () =>
    api<Knowledge>(base)
      .then(setK)
      .catch((e) => setError(message(e)));
  useEffect(() => void load(), []);
  useLive(["api:/tenant/knowledge"], load);
  // Indexing takes seconds and ends in the background.
  const running = k?.state === "running";
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => void load(), 2000);
    return () => clearInterval(t);
  }, [running]);

  async function act(name: string, work: () => Promise<void>) {
    setBusy(name);
    setError("");
    try {
      await work();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  const turn = (on: boolean) =>
    act("switch", async () => {
      setK(await api<Knowledge>(base, "PUT", { on }));
      setFound(null);
    });
  const search = (e: FormEvent) => {
    e.preventDefault();
    const term = q.trim();
    if (term.length < 2) return;
    void act("search", async () => {
      const hits = await api<Hit[]>(
        `${base}/search?` + new URLSearchParams({ q: term }),
      );
      const open = await Promise.all(
        hits.map((h) =>
          hrefOf(h)
            .then((href) => ({ ...h, href }))
            .catch(() => null),
        ),
      );
      setFound({ q: term, hits: open.filter((h): h is Found => !!h) });
    });
  };

  if (!k)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p role="status">Loading AI Knowledge</p>
    );
  if (!k.on)
    return (
      <>
        <ErrorBox error={error} />
        <Empty
          title="AI Knowledge Is Off"
          action={
            manage && (
              <Button
                type="button"
                className="primary"
                busy={busy === "switch"}
                busyLabel="Turning On…"
                onClick={() => void turn(true)}
              >
                Turn On AI Knowledge
              </Button>
            )
          }
        >
          {manage
            ? "Find Docs pages, Runbooks and past incidents by what they mean, not only by their words. Everything stays on this server; no AI provider reads it."
            : "A Tenant Owner or Admin can turn it on."}
        </Empty>
      </>
    );
  return (
    <>
      <ErrorBox error={error} />
      <section className="panel" aria-labelledby="knowledge-search">
        <h2 id="knowledge-search">Search by Meaning</h2>
        <form className="tenancy-ask" role="search" onSubmit={search}>
          <Field label="What Are You Looking For?">
            <input
              type="search"
              value={q}
              maxLength={200}
              placeholder="How do we bring the shop back after an outage?"
              onChange={(e) => setQ(e.target.value)}
            />
          </Field>
          <Button
            type="submit"
            className="primary"
            busy={busy === "search"}
            busyLabel="Searching…"
          >
            <Search size={16} aria-hidden="true" /> Search
          </Button>
        </form>
        <div role="status">
          {found && found.hits.length === 0 && (
            <p className="muted">
              Nothing you may open is close to “{found.q}”.
            </p>
          )}
        </div>
        {found && found.hits.length > 0 && (
          <ol className="tenancy-found" aria-label="Results">
            {found.hits.map((h) => (
              <li key={h.source + h.ref}>
                <a href={h.href}>{h.title}</a>
                <span className="muted">{kinds[h.source] ?? h.source}</span>
                <p>{h.text}</p>
              </li>
            ))}
          </ol>
        )}
      </section>
      <section className="panel" aria-labelledby="knowledge-store">
        <h2 id="knowledge-store">What It Knows</h2>
        <p role="status">{stateText(k)}</p>
        <dl className="facts">
          {Object.entries({
            docs: "Docs Pages",
            runbook: "Runbooks",
            incident: "Incidents",
          }).map(([key, label]) => (
            <div key={key}>
              <dt>{label}</dt>
              <dd>
                {k.stored[key] ?? 0}{" "}
                {k.stored[key] === 1 ? "passage" : "passages"}
              </dd>
            </div>
          ))}
          {k.finishedAt && (
            <div>
              <dt>Last Read in Full</dt>
              <dd>{formatDateTime(k.finishedAt)}</dd>
            </div>
          )}
        </dl>
        <p className="muted tenancy-after">
          Changes are picked up within five minutes. Everything stays on this
          server.
        </p>
        {manage && (
          <div className="tenancy-actions">
            <Button
              type="button"
              busy={busy === "index" || running}
              busyLabel="Indexing…"
              onClick={() =>
                void act("index", async () =>
                  setK(await api<Knowledge>(base + "/index", "POST")),
                )
              }
            >
              <RefreshCw size={16} aria-hidden="true" /> Index Again
            </Button>
            <button
              type="button"
              disabled={busy !== ""}
              onClick={async () => {
                if (
                  await confirmAction({
                    title: "Turn Off AI Knowledge?",
                    body: "Its passages are removed. Your Docs, Runbooks and incidents stay as they are.",
                    confirmLabel: "Turn Off",
                  })
                )
                  await turn(false);
              }}
            >
              Turn Off
            </button>
          </div>
        )}
      </section>
    </>
  );
}
