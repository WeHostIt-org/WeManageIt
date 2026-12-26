// The services of an open Stack: two lines each. The first has the service's
// name and, at the end, how long it is up and its state in words with a
// shape. The second has its container (a link to its page), image and ports
// and, at the end, what can be done to it. Where the list is narrow the
// buttons keep only their icons. Its containers show when it is opened.
import { useId, useState } from "react";
import {
  Box,
  ChevronDown,
  ChevronRight,
  Download,
  EyeOff,
  HeartPulse,
  Play,
  RotateCw,
  ScrollText,
  Square,
  SquareTerminal,
  Upload,
  type LucideIcon,
} from "lucide-react";
import type { Container } from "../../lib/api";
import { containerItem } from "../../lib/quickaccess";
import RowMenu from "../../components/RowMenu";
import { HelpTip } from "../../components/HelpTip";
import { Status, type Tone } from "../../components/workspace";
import { ErrorBox } from "../../components/ui";

export type Service = {
  name: string;
  state: string;
  ignored: boolean;
  containers: Container[];
};
export type ServiceAction = "deploy" | "start" | "restart" | "stop";

/** serviceStatus is a service's state in words, with its tone: Core says
 * unhealthy for anything not running, so what stopped is told apart. */
export function serviceStatus(s: Service): { tone: Tone; text: string } {
  const running = s.containers.filter((c) => c.State === "running").length;
  if (!running) return { tone: "neutral", text: "Stopped" };
  if (running < s.containers.length)
    return { tone: "warn", text: "Partly Running" };
  return healthStatus(s.state);
}

/** uptimeText is how long a service's containers are up, or since when they
 * are not, as the engine says it: the health in brackets is left out, which
 * the state says. Containers that differ are counted ("Up 2 hours +1"). */
export function uptimeText(containers: Pick<Container, "State" | "Status">[]) {
  const up = containers.filter((c) => c.State === "running");
  const said = [
    ...new Set(
      (up.length ? up : containers).map((c) =>
        (c.Status ?? "").replace(/ \((?:un)?healthy\)$| \(health: .*\)$/, ""),
      ),
    ),
  ].filter(Boolean);
  return (said[0] ?? "") + (said.length > 1 ? ` +${said.length - 1}` : "");
}

/** healthStatus is a health Core reports, in words. */
export function healthStatus(health: string): { tone: Tone; text: string } {
  if (health === "healthy") return { tone: "good", text: "Healthy" };
  if (health === "starting") return { tone: "unknown", text: "Starting" };
  if (health === "unhealthy") return { tone: "bad", text: "Unhealthy" };
  return { tone: "unknown", text: "Health Unknown" };
}

/** portsText lists published ports as host:container, once each (an engine
 * lists one per address), without the protocol unless it is not TCP. */
export function portsText(containers: Pick<Container, "Ports">[]) {
  const ports = containers
    .flatMap((c) => c.Ports ?? [])
    .filter((p) => p.PublicPort)
    .sort((a, b) => a.PublicPort! - b.PublicPort!)
    .map(
      (p) =>
        `${p.PublicPort}:${p.PrivatePort}` +
        (p.Type && p.Type !== "tcp" ? "/" + p.Type : ""),
    );
  return [...new Set(ports)];
}

/** shortImage leaves out the registry, which a line has no room for; the
 * whole reference is its tip and in the opened line. */
export function shortImage(image: string) {
  const [first, ...rest] = image.split("/");
  return rest.length && (/[.:]/.test(first) || first === "localhost")
    ? rest.join("/")
    : image;
}

const nameOf = (c: Container) =>
  c.Names?.[0]?.replace(/^\//, "") || c.Id.slice(0, 12);

// From this many services on, a search finds one.
const findFrom = 10;

export default function StackServices({
  services,
  health,
  error,
  busy,
  dirty,
  blocked,
  environment,
  onRefresh,
  onLogs,
  onAction,
  onPull,
  onIgnore,
  onTerminal,
}: {
  services: Service[];
  health: string;
  error: string;
  busy: boolean;
  dirty: boolean;
  /** blocked says why the Stack's Server cannot be used now. */
  blocked: string;
  /** environment is the Stack's Server, whose containers the lines link to. */
  environment: string;
  onRefresh: () => void;
  /** onLogs opens the logs of one service, or of all of them. */
  onLogs: (service?: string) => void;
  onAction: (action: ServiceAction, service: string) => void;
  onPull: (service: string) => void;
  onIgnore: (service: Service) => void;
  onTerminal: (container: Container, service: string) => void;
}) {
  const [open, setOpen] = useState<string[]>([]),
    [find, setFind] = useState("");
  const id = useId();
  const overall = healthStatus(health);
  const wanted = find.trim().toLowerCase();
  const shown = services.filter(
    (s) =>
      !wanted ||
      s.name.toLowerCase().includes(wanted) ||
      s.containers.some((c) => c.Image.toLowerCase().includes(wanted)),
  );
  // Why nothing can run on the Server now, said on each button.
  const reason = blocked || (dirty ? "Save or discard your changes first" : "");
  const toggle = (name: string) =>
    setOpen((o) =>
      o.includes(name) ? o.filter((n) => n !== name) : [...o, name],
    );
  return (
    <section className="stack-services" aria-label="Services">
      <div className="stack-subheading">
        <h3>Services{services.length > 0 ? ` (${services.length})` : ""}</h3>
        <Status tone={overall.tone}>{overall.text}</Status>
        <button type="button" disabled={busy} onClick={onRefresh}>
          Refresh Services
        </button>
        <button
          type="button"
          disabled={!!blocked}
          title={blocked || undefined}
          onClick={() => onLogs()}
        >
          <ScrollText size={16} aria-hidden="true" />
          All Logs
        </button>
      </div>
      <ErrorBox error={error} />
      {dirty && !blocked && services.length > 0 && (
        <p className="muted small">
          Save or discard your changes to act on a service.
        </p>
      )}
      <HelpTip doc="stacks" className="muted small">
        Health counts discovered containers, except one-off containers and
        ignored services.
      </HelpTip>
      {services.length > findFrom && (
        <input
          type="search"
          className="stack-services-find"
          aria-label="Find a Service"
          placeholder="Service or image…"
          value={find}
          onChange={(e) => setFind(e.target.value)}
        />
      )}
      {services.length === 0 ? (
        !error && <p>No service containers discovered.</p>
      ) : shown.length === 0 ? (
        <p role="status">No service matches.</p>
      ) : (
        <ul className="stack-service-list">
          {shown.map((s) => {
            const status = serviceStatus(s);
            const images = [...new Set(s.containers.map((c) => c.Image))];
            const ports = portsText(s.containers);
            const uptime = uptimeText(s.containers);
            const running = s.containers.some((c) => c.State === "running");
            const first = s.containers[0];
            const act = (
              label: string,
              Icon: LucideIcon,
              about: string,
              onSelect: () => void,
            ) => (
              <button
                type="button"
                aria-label={`${label} ${s.name}`}
                title={reason || about}
                disabled={busy || !!reason}
                onClick={onSelect}
              >
                <Icon size={16} aria-hidden="true" />
                <span className="button-label">{label}</span>
              </button>
            );
            const expanded = open.includes(s.name);
            const panel = `${id}-${s.name}`;
            const Chevron = expanded ? ChevronDown : ChevronRight;
            return (
              <li className="stack-service" key={s.name}>
                <div className="stack-service-line">
                  <button
                    type="button"
                    className="stack-service-name"
                    aria-expanded={expanded}
                    aria-controls={expanded ? panel : undefined}
                    title={s.name}
                    onClick={() => toggle(s.name)}
                  >
                    <Chevron size={16} aria-hidden="true" />
                    <span>{s.name}</span>
                  </button>
                  <span className="stack-service-state">
                    {uptime && <span>{uptime}</span>}
                    <Status tone={s.ignored ? "neutral" : status.tone}>
                      {status.text}
                      {s.ignored && " · Ignored"}
                    </Status>
                  </span>
                  <span className="stack-service-facts">
                    {first && (
                      <span title={s.containers.map(nameOf).join("\n")}>
                        <Box size={14} aria-hidden="true" />
                        <span className="sr-only">Container: </span>
                        {/* Leaving the page would lose what is not saved. */}
                        {dirty || !environment ? (
                          <span>{nameOf(first)}</span>
                        ) : (
                          <a
                            href={
                              containerItem(environment, nameOf(first)).href
                            }
                          >
                            {nameOf(first)}
                          </a>
                        )}
                        {s.containers.length > 1 && (
                          <b>+{s.containers.length - 1}</b>
                        )}
                      </span>
                    )}
                    <span className="mono" title={images.join("\n")}>
                      <span className="sr-only">Image: </span>
                      <span>{shortImage(images[0] ?? "")}</span>
                      {images.length > 1 && <b>+{images.length - 1}</b>}
                    </span>
                    <span
                      className="mono"
                      title={ports.join("\n") || undefined}
                    >
                      <span className="sr-only">Ports: </span>
                      <span>{ports[0] ?? "No Ports"}</span>
                      {ports.length > 1 && <b>+{ports.length - 1}</b>}
                    </span>
                  </span>
                  <div
                    className="stack-service-actions"
                    role="group"
                    aria-label={`Actions for ${s.name}`}
                  >
                    {act(
                      "Deploy",
                      Upload,
                      "Deploy: apply the saved definition to this service",
                      () => onAction("deploy", s.name),
                    )}
                    {act("Pull", Download, "Pull: get its image again", () =>
                      onPull(s.name),
                    )}
                    {running
                      ? act(
                          "Restart",
                          RotateCw,
                          "Restart its containers as they are",
                          () => onAction("restart", s.name),
                        )
                      : act("Start", Play, "Start its containers", () =>
                          onAction("start", s.name),
                        )}
                    {act("Stop", Square, "Stop its containers", () =>
                      onAction("stop", s.name),
                    )}
                    <RowMenu
                      label={"More actions for " + s.name}
                      text="More"
                      actions={[
                        {
                          label: s.ignored
                            ? "Include in Health"
                            : "Ignore for Health",
                          icon: s.ignored ? HeartPulse : EyeOff,
                          disabled: busy,
                          onSelect: () => onIgnore(s),
                        },
                        {
                          label: "Logs",
                          icon: ScrollText,
                          disabled: !!blocked,
                          reason: blocked || undefined,
                          onSelect: () => onLogs(s.name),
                        },
                      ]}
                    />
                  </div>
                </div>
                {expanded && (
                  <ul
                    id={panel}
                    className="stack-service-detail"
                    aria-label={`Containers of ${s.name}`}
                  >
                    {s.containers.map((c) => (
                      <li key={c.Id}>
                        <strong>{nameOf(c)}</strong>
                        <span>{c.Status}</span>
                        <span className="mono">{c.Image}</span>
                        <span className="mono">
                          {portsText([c]).join(", ") || "No published ports"}
                        </span>
                        {c.State === "running" && (
                          <button
                            type="button"
                            disabled={!!blocked}
                            title={blocked || undefined}
                            aria-label={`Terminal in ${nameOf(c)}`}
                            onClick={() => onTerminal(c, s.name)}
                          >
                            <SquareTerminal size={16} aria-hidden="true" />
                            Terminal
                          </button>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
