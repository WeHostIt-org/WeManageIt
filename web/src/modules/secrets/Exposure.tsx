// Exposure: where a secret's value was found outside the place it is kept
// in. It names places and lines, never a value.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Button } from "../../components/Button";
import { ErrorBox } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { Commits } from "./Commits";
import { Loaded } from "./Loaded";

export type Exposure = {
  secretId: string;
  secretName: string;
  kind: "env" | "file" | "git" | "stack" | "log";
  serverId: string;
  place: string;
  detail: string;
  bound: boolean;
  firstSeen: string;
  seenAt: string;
  /** Your account may not reveal it alone: no detail, and days for times. */
  coarse: boolean;
};
export type Exposures = {
  items: Exposure[];
  searchedAt: string | null;
  searching: boolean;
  skipped: string[];
};
type Inspected = {
  key: string;
  serverId: string;
  place: string;
  names: string[];
};

const kinds: Record<Exposure["kind"], string> = {
  env: "Container Environment",
  file: "Mounted File",
  git: "Git Repository",
  stack: "Stack",
  log: "Observe Logs",
};

/** split keeps what docker inspect shows, one entry a container, apart from
 * values that somebody wrote where they do not belong. */
export function split(items: Exposure[]): {
  outside: Exposure[];
  inspect: Inspected[];
} {
  const inspect = new Map<string, Inspected>();
  for (const x of items) {
    if (x.kind !== "env") continue;
    const key = x.serverId + "/" + x.place;
    const c = inspect.get(key) ?? {
      key,
      serverId: x.serverId,
      place: x.place,
      names: [],
    };
    if (x.detail && !c.names.includes(x.detail)) c.names.push(x.detail);
    inspect.set(key, c);
  }
  return {
    outside: items.filter((x) => !x.bound),
    inspect: [...inspect.values()],
  };
}

export function ExposureTab({
  environments,
  onOpen,
}: {
  environments: { id: string; name: string }[];
  onOpen: (id: string) => void;
}) {
  const read = useList<Exposures>("/secret-exposures");
  const [error, setError] = useState("");
  const [started, setStarted] = useState(false);
  const { reload } = read;
  const waiting = started || !!read.data?.searching;
  useEffect(() => {
    if (!waiting) return;
    const t = setInterval(() => {
      setStarted(false);
      void reload();
    }, 3000);
    return () => clearInterval(t);
  }, [waiting, reload]);
  const server = (id: string) =>
    environments.find((e) => e.id === id)?.name ?? id;
  async function search() {
    setError("");
    try {
      await api("/secret-exposures/search", "POST", {});
      setStarted(true);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Loaded read={read} label="Loading exposed values…">
      {(data) => {
        const { outside, inspect } = split(data.items);
        return (
          <>
            <ErrorBox error={error} />
            <div className="form-actions">
              <span role="status">
                {waiting
                  ? "Searching"
                  : data.searchedAt
                    ? `Last search: ${formatDateTime(data.searchedAt)}`
                    : "Not searched yet"}
              </span>
              <Button type="button" onClick={search} disabled={waiting}>
                Search Now
              </Button>
            </div>
            {data.skipped.length > 0 && (
              <p className="notice warning" role="status">
                Could not read: {data.skipped.map(server).join(", ")}
              </p>
            )}
            <Panel title="Found Outside">
              <p className="help-text">
                These values are written where they do not belong. Replace each
                with a reference, then rotate the secret.
              </p>
              {outside.some((x) => x.coarse) && (
                <p className="help-text">
                  Lines and exact times are left out for secrets that you cannot
                  reveal alone, because they could show that two secrets have
                  the same value.
                </p>
              )}
              {outside.length === 0 ? (
                <Status tone="good">None Found</Status>
              ) : (
                <div className="table-scroll">
                  <table aria-label="Secrets found outside">
                    <thead>
                      <tr>
                        <th>SECRET</th>
                        <th>FOUND IN</th>
                        <th>PLACE</th>
                        <th>SINCE</th>
                      </tr>
                    </thead>
                    <tbody>
                      {outside.map((x) => (
                        <tr
                          key={[
                            x.secretId,
                            x.kind,
                            x.serverId,
                            x.place,
                            x.detail,
                          ].join("|")}
                        >
                          <td>
                            <button
                              type="button"
                              className="link"
                              onClick={() => onOpen(x.secretId)}
                            >
                              {x.secretName}
                            </button>
                          </td>
                          <td>{kinds[x.kind]}</td>
                          <td>
                            {x.place}
                            {x.serverId && ` on ${server(x.serverId)}`}
                            {x.detail && (
                              <div className="muted">{x.detail}</div>
                            )}
                          </td>
                          <td>
                            {x.coarse
                              ? formatDate(x.firstSeen, { timeZone: "UTC" })
                              : formatDateTime(x.firstSeen)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Panel>
            <Panel title="Visible to Docker Inspect">
              <p className="help-text">
                Anyone who may inspect these containers can read these
                variables.
              </p>
              {inspect.length === 0 ? (
                <Status tone="good">None Found</Status>
              ) : (
                <ul className="secret-findings">
                  {inspect.map((c) => (
                    <li key={c.key}>
                      <Status tone="warn">
                        {c.place} on {server(c.serverId)}
                      </Status>{" "}
                      {c.names.join(", ")}
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
            <Commits />
          </>
        );
      }}
    </Loaded>
  );
}
