import { LoadingPlaceholder } from "../../components/Skeleton";
import { Fragment, useEffect, useState } from "react";
import { ShieldCheck } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { Ago, MetricStrip, Status } from "../../components/workspace";
import { useSettingsCard } from "./shell";

type Server = {
  id: string;
  name: string;
  online: boolean;
  asleep: boolean;
  lastSeen: string;
  version: string;
  install: string;
  container: boolean;
  // What the agent reports; null for agents from before they reported it.
  restricted: boolean | null;
};
type Overview = {
  servers: Server[];
  restricted: number;
  unrestricted: number;
  unknown: number;
};
type Finding = {
  id: string;
  name: string;
  detail?: string;
  reasons?: string[];
  unchecked?: string;
};
type Findings = {
  containers: Finding[];
  services: Finding[];
  stacks: Finding[];
  checkedContainers: number;
  checkedServices: number;
  checkedStacks: number;
};
type Check = {
  server: Server;
  checkedAt: string;
  findings?: Findings;
  unchecked?: string;
};

const part = encodeURIComponent;

// count says "1 container" or "4 containers"; Stacks keep their capital.
const count = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;

// list joins the non-empty counts: "4 containers, 1 Stack".
function list(containers: number, services: number, stacks: number) {
  const parts = [
    containers > 0 && count(containers, "container"),
    services > 0 && count(services, "Swarm service"),
    stacks > 0 && count(stacks, "Stack"),
  ].filter(Boolean);
  if (parts.length < 2) return parts.join("");
  return parts.slice(0, -1).join(", ") + " and " + parts[parts.length - 1];
}

// refused are the findings with reasons; a Stack Core cannot check yet
// has unchecked instead.
const refused = (f: Finding[]) => f.filter((x) => x.reasons?.length);
const totals = (f: Findings) => ({
  containers: refused(f.containers).length,
  services: refused(f.services).length,
  stacks: refused(f.stacks).length,
});

// reasons reads a finding's restrictions as one phrase.
function reasons(r: string[]) {
  const text = r.join(r.some((x) => x.includes(",")) ? "; " : ", ");
  return text.charAt(0).toUpperCase() + text.slice(1);
}

// skipped says why a server cannot be checked now, before asking Core.
function skipped(s: Server) {
  if (!s.online) return "offline";
  if (s.asleep) return "asleep between check-ins";
  return "";
}

// DockerRestriction shows which Docker servers run their agent without
// -docker-restricted and, server by server, what it would refuse there
// (Security 18, follow-up of 2026-11-17; docs/AGENT-SETUP.md).
export function DockerRestriction() {
  const [o, setO] = useState<Overview | null>(null),
    [checks, setChecks] = useState<Record<string, Check>>({}),
    [checking, setChecking] = useState<Set<string>>(new Set()),
    [open, setOpen] = useState<Set<string>>(new Set()),
    [all, setAll] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const load = () => api<Overview>("/agents/docker-restriction").then(setO);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  // Checks are kept across reloads; nothing here is unsaved input.
  useSettingsCard("docker-restriction", ["api:/agents"], load, false);

  const toggle = (id: string, on: boolean) =>
    setOpen((was) => {
      const next = new Set(was);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });

  // check asks one server's Docker engine; it can take a few seconds.
  async function check(s: Server) {
    setChecking((was) => new Set(was).add(s.id));
    try {
      const c = await api<Check>(`/agents/${part(s.id)}/docker-restriction`);
      setChecks((was) => ({ ...was, [s.id]: c }));
      return c;
    } finally {
      setChecking((was) => {
        const next = new Set(was);
        next.delete(s.id);
        return next;
      });
    }
  }
  async function checkOne(s: Server) {
    setError("");
    setNotice("");
    try {
      const c = await check(s);
      if (c.findings) {
        const t = totals(c.findings);
        toggle(
          s.id,
          t.containers + t.services + t.stacks > 0 ||
            c.findings.stacks.some((f) => f.unchecked),
        );
      }
    } catch (e) {
      setError(message(e));
    }
  }
  async function checkAll(servers: Server[]) {
    setAll(true);
    setError("");
    setNotice("");
    const ready = servers.filter((s) => !skipped(s)),
      left = servers.filter((s) => skipped(s));
    const failed: string[] = [];
    // A few at a time: each asks a server's Docker engine.
    const queue = [...ready];
    await Promise.all(
      Array.from({ length: Math.min(3, queue.length) }, async () => {
        for (let s = queue.shift(); s; s = queue.shift()) {
          try {
            const c = await check(s);
            if (c.unchecked) failed.push(`${s.name} (${c.unchecked})`);
          } catch (e) {
            failed.push(`${s.name} (${message(e)})`);
          }
        }
      }),
    );
    setAll(false);
    const said = [
      `Checked ${count(ready.length - failed.length, "Server")}.`,
      left.length > 0 &&
        `Skipped ${left.map((s) => `${s.name} (${skipped(s)})`).join(", ")}.`,
      failed.length > 0 && `Not checked: ${failed.join(", ")}.`,
    ].filter(Boolean);
    setNotice(said.join(" "));
  }
  async function wake(s: Server) {
    setError("");
    setNotice("");
    try {
      const r = await api<{ next: string }>(
        `/agents/${part(s.id)}/wake`,
        "POST",
      );
      setNotice(
        `${s.name} will stay connected after its next check-in, expected by ${new Date(r.next).toLocaleTimeString()}. Check it then.`,
      );
    } catch (e) {
      setError(message(e));
    }
  }

  const heading = (
    <h3>
      <ShieldCheck size={20} />
      Docker Restriction
    </h3>
  );
  if (!o)
    return (
      <section
        className="panel docker-restriction"
        aria-label="Docker Restriction"
        id="docker-restriction"
      >
        {heading}
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" kind="card" />
        )}
      </section>
    );

  // Agents that do not report it run unrestricted unless set up by hand.
  const exposed = o.servers.filter((s) => s.restricted !== true),
    checked = exposed.filter((s) => checks[s.id]?.findings),
    found = checked.filter((s) => {
      const t = totals(checks[s.id].findings!);
      return t.containers + t.services + t.stacks > 0;
    });
  const sum = found.reduce(
    (a, s) => {
      const t = totals(checks[s.id].findings!);
      return {
        containers: a.containers + t.containers,
        services: a.services + t.services,
        stacks: a.stacks + t.stacks,
      };
    },
    { containers: 0, services: 0, stacks: 0 },
  );
  const core = window.location.origin;

  return (
    <section
      className="panel docker-restriction"
      aria-label="Docker Restriction"
      id="docker-restriction"
    >
      {heading}
      <p className="muted small">
        An agent started with <code>-docker-restricted</code> refuses, whatever
        Core sends, what would give Core the host through Docker: privileged
        containers, host paths, host namespaces, devices, added capabilities,
        Docker plugins and image builds. Git Stacks and repository projects
        still run; their Compose files are checked on the server. New installs
        turn it on unless the install command turns it off. Existing servers
        keep their options until you change them.
      </p>
      {o.servers.length === 0 ? (
        <p className="muted">No approved Docker servers.</p>
      ) : (
        <>
          <MetricStrip
            label="Agents by Docker restriction"
            items={[
              {
                label: "Restricted",
                value: o.restricted,
                detail: "Refuse host access through Docker",
              },
              {
                label: "Unrestricted",
                value: o.unrestricted,
                detail: "Started without the option",
              },
              {
                label: "Not Reported",
                value: o.unknown,
                detail: "Agents older than this release",
              },
              {
                label: "Checked",
                value: `${checked.length} of ${exposed.length}`,
                detail: "Unrestricted servers checked",
              },
            ]}
          />
          <p>
            {exposed.length === 0 ? (
              <Status tone="good">
                Every Docker server runs with the restriction.
              </Status>
            ) : (
              <Status tone="warn">
                {exposed.length === 1
                  ? `${exposed[0].name} runs without the restriction.`
                  : `${exposed.length} Servers run without the restriction.`}
                {checked.length > 0 &&
                  (found.length === 0
                    ? ` On ${checked.length === exposed.length ? (checked.length === 1 ? "it" : "all of them") : `the ${count(checked.length, "Server")} checked`}, nothing would be refused.`
                    : ` On ${found.length} of them, ${list(sum.containers, sum.services, sum.stacks)} would be refused if Core created or deployed them again.`)}
              </Status>
            )}
          </p>
          <ErrorBox error={error} />
          {notice && (
            <p className="success" role="status">
              {notice}
            </p>
          )}
          {exposed.length > 0 && (
            <div className="button-row">
              <button
                className="primary"
                disabled={all || checking.size > 0}
                onClick={() => void checkAll(exposed)}
              >
                {all ? "Checking…" : "Check Connected Servers"}
              </button>
              <span className="muted small">
                Asks each connected, unrestricted server&rsquo;s Docker engine.
                Servers that are offline or asleep are skipped and named.
              </span>
            </div>
          )}
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Docker restriction by Server">
              <thead>
                <tr>
                  <th scope="col">Server</th>
                  <th scope="col">Restriction</th>
                  <th scope="col">Would Be Refused</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {o.servers.map((s) => (
                  <Row
                    key={s.id}
                    s={s}
                    c={checks[s.id]}
                    busy={checking.has(s.id)}
                    expanded={open.has(s.id)}
                    onCheck={() => void checkOne(s)}
                    onWake={() => void wake(s)}
                    onToggle={(on) => toggle(s.id, on)}
                  />
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      <div className="note">
        <p className="muted small">
          To restrict a server, run the installer on it:{" "}
          <code>
            curl -fsSL {core}/agent/v1/install.sh | sudo sh -s --
            --update-options --docker-restricted
          </code>{" "}
          followed by the server&rsquo;s other options (such as{" "}
          <code>--host-management</code> or <code>--backups</code>), since{" "}
          <code>--update-options</code> sets exactly the options given. For an
          agent in a container, add <code>-docker-restricted</code> to its
          command in <code>/opt/wemanageit-agent/compose.yaml</code> and
          recreate it. Turning it on does not stop running containers; Core can
          no longer create the ones listed above, and image builds on that
          server stop. See <code>docs/AGENT-SETUP.md</code>, What the
          agent&rsquo;s options do and do not protect.
        </p>
        <p className="muted small">
          &ldquo;Not reported&rdquo; agents are older than this release; update
          them to see what they run with.
        </p>
      </div>
    </section>
  );
}

// Row is one server, with what a check found below it when shown.
function Row({
  s,
  c,
  busy,
  expanded,
  onCheck,
  onWake,
  onToggle,
}: {
  s: Server;
  c?: Check;
  busy: boolean;
  expanded: boolean;
  onCheck: () => void;
  onWake: () => void;
  onToggle: (on: boolean) => void;
}) {
  const how = s.container
    ? "Docker container"
    : s.install === "systemd"
      ? "systemd"
      : "";
  const state = !s.online ? (
    <>
      Offline, seen <Ago at={s.lastSeen} />
    </>
  ) : s.asleep ? (
    "Asleep (Edge Async)"
  ) : (
    "Connected"
  );
  const f = c?.findings,
    t = f && totals(f),
    later = f ? f.stacks.filter((x) => x.unchecked) : [],
    any = !!t && t.containers + t.services + t.stacks > 0,
    details = any || later.length > 0;
  const scope =
    f &&
    [
      count(f.checkedContainers, "container"),
      f.checkedServices > 0 && count(f.checkedServices, "Swarm service"),
      count(f.checkedStacks, "Stack"),
    ]
      .filter(Boolean)
      .join(", ");
  let result;
  if (s.restricted === true) result = <span className="muted">—</span>;
  else if (busy) result = <span className="muted">Checking…</span>;
  else if (f && t)
    result = (
      <>
        {any ? (
          list(t.containers, t.services, t.stacks)
        ) : (
          <Status tone="good">Nothing</Status>
        )}
        <small>
          Checked <Ago at={c!.checkedAt} /> · {scope}
          {later.length > 0 &&
            `. ${count(later.length, "Stack")} not checked yet: ${later[0].unchecked}`}
        </small>
      </>
    );
  else if (c?.unchecked)
    result = (
      <>
        <Status tone="unknown">Not checked</Status>
        <small>{c.unchecked}</small>
      </>
    );
  else
    result = (
      <Status tone="unknown">
        Not checked{skipped(s) && `: ${skipped(s)}`}
      </Status>
    );
  return (
    <Fragment>
      <tr className={expanded && details ? "expanded" : undefined}>
        <th scope="row">
          {s.name}
          <small>
            {[how, s.version].filter(Boolean).join(" · ")}
            {(how || s.version) && " · "}
            {state}
          </small>
        </th>
        <td>
          {s.restricted === true ? (
            <Status tone="good">Restricted</Status>
          ) : s.restricted === false ? (
            <Status tone="warn">Unrestricted</Status>
          ) : (
            <Status tone="unknown">Not reported</Status>
          )}
        </td>
        <td>{result}</td>
        <td>
          {s.restricted !== true && (
            <div className="toolbar">
              {s.online && s.asleep ? (
                <button onClick={onWake}>Wake</button>
              ) : (
                <button disabled={busy || !s.online} onClick={onCheck}>
                  {c ? "Check Again" : "Check Server"}
                </button>
              )}
              {details && (
                <button
                  className="text-button"
                  aria-expanded={expanded}
                  onClick={() => onToggle(!expanded)}
                >
                  {expanded ? "Hide Details" : "Show Details"}
                </button>
              )}
            </div>
          )}
        </td>
      </tr>
      {expanded && details && f && (
        <tr className="findings">
          <td colSpan={4}>
            <div className="restriction-findings">
              <Findings
                title="Containers"
                items={refused(f.containers)}
                href={(x) =>
                  `#container/${part(s.id)}/${part(x.name.split(",")[0])}`
                }
              />
              <Findings title="Swarm Services" items={refused(f.services)} />
              <Findings
                title="Stacks"
                items={f.stacks}
                href={(x) => `#stack/${part(x.id)}`}
              />
              {t!.containers > 0 && (
                <p className="muted small">
                  The agent&rsquo;s own container is not listed: Core never
                  creates it. Containers are checked as Docker inspects them;
                  they keep running under the restriction, but Core could not
                  create them again (for example on a redeploy or an update).
                </p>
              )}
            </div>
          </td>
        </tr>
      )}
    </Fragment>
  );
}

function Findings({
  title,
  items,
  href,
}: {
  title: string;
  items: Finding[];
  href?: (f: Finding) => string;
}) {
  if (items.length === 0) return null;
  return (
    <>
      <h5>{title}</h5>
      <ul>
        {items.map((x) => (
          <li key={x.id}>
            <span>
              {href ? <a href={href(x)}>{x.name}</a> : x.name}
              {x.detail && <small>{x.detail}</small>}
            </span>
            {x.reasons?.length ? (
              <span className="reasons">{reasons(x.reasons)}</span>
            ) : (
              <span className="reasons unknown">{x.unchecked}</span>
            )}
          </li>
        ))}
      </ul>
    </>
  );
}
