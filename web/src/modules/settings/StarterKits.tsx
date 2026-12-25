// Starter kits (docs/STARTER-KITS.md): a dashboard, alert rules and a
// template to begin with, for three common setups. Everything a kit adds is
// ordinary afterwards: the person's own dashboard, rules and Stack.
import { useEffect, useState } from "react";
import { PackageOpen } from "lucide-react";
import { api, message } from "../../lib/api";
import { pageHash } from "../../lib/workspaces";
import { ErrorBox } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { createDashboard } from "../dashboard/model";
import type { Starter } from "../hosthealth/model";
import { useSettingsCard } from "./shell";
import "./starter-kits.css";

export type StarterKit = {
  key: string;
  name: string;
  text: string;
  /** dashboard is a dashboard template's key. */
  dashboard: string;
  /** rules are keys of starter alert rules. */
  rules: string[];
  /** template is the title of a built-in app template. */
  template?: string;
};

export const starterKits: StarterKit[] = [
  {
    key: "docker-host",
    name: "Docker Host",
    text: "Servers that run containers: usage, restarts and full disks.",
    dashboard: "docker-host",
    rules: [
      "container-restarting",
      "container-memory",
      "cpu-high",
      "memory-high",
      "disk-full",
      "out-of-memory",
      "service-failed",
    ],
  },
  {
    key: "game-host",
    name: "Game Host",
    text: "Game servers in containers: CPU and memory of each, network and restarts.",
    dashboard: "game-host",
    rules: [
      "container-restarting",
      "container-memory",
      "cpu-high",
      "memory-high",
      "disk-full",
      "thermal-throttling",
    ],
    template: "Minecraft Java Server",
  },
  {
    key: "small-business",
    name: "Small Business",
    text: "An office's own services: whether they answer, and whether backups run.",
    dashboard: "small-business",
    rules: [
      "backup-failed",
      "backup-late",
      "disk-full",
      "certificate-expiring",
      "restart-needed",
    ],
    template: "Nextcloud",
  },
];

/** missingRules are the kit's rules that nobody added yet. */
export const missingRules = (kit: StarterKit, made: Starter[]) =>
  kit.rules.filter((k) => made.some((s) => s.key === k && !s.ruleUid));

export function StarterKits() {
  const [rules, setRules] = useState<Starter[] | null>(null),
    [added, setAdded] = useState<Record<string, string>>({}),
    [error, setError] = useState(""),
    [busy, setBusy] = useState("");
  const load = () =>
    api<Starter[]>("/observe/rules/host-starters").then(setRules);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  useSettingsCard("starter-kits", ["api:/observe/rules"], load, false);
  async function act(what: string, fn: () => Promise<void>) {
    setBusy(what);
    try {
      await fn();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <section className="panel" aria-label="Starter kits">
      <h3>
        <PackageOpen size={20} />
        Starter Kits
      </h3>
      <p className="muted help-text">
        A dashboard, alert rules and a template to begin with. What you add is
        yours to change or delete.{" "}
        <HelpTip as="span" doc="settings.starter-kits">
          The alert rules cover every server you can see.
        </HelpTip>
      </p>
      <ErrorBox error={error} />
      <ul className="starter-kits">
        {starterKits.map((kit) => (
          <KitRow
            key={kit.key}
            kit={kit}
            missing={rules && missingRules(kit, rules)}
            dashboard={added[kit.key]}
            busy={!!busy}
            onDashboard={() =>
              void act(kit.key, async () => {
                const d = await createDashboard({ template: kit.dashboard });
                setAdded((a) => ({ ...a, [kit.key]: d.id }));
              })
            }
            onRules={(keys) =>
              void act(kit.key, async () =>
                setRules(
                  await api<Starter[]>("/observe/rules/host-starters", "POST", {
                    keys,
                  }),
                ),
              )
            }
          />
        ))}
      </ul>
    </section>
  );
}

/** KitRow is one kit with what can still be added from it. */
export function KitRow({
  kit,
  missing,
  dashboard,
  busy,
  onDashboard,
  onRules,
}: {
  kit: StarterKit;
  missing: string[] | null;
  dashboard?: string;
  busy: boolean;
  onDashboard: () => void;
  onRules: (keys: string[]) => void;
}) {
  return (
    <li>
      <strong>{kit.name}</strong>
      <p>{kit.text}</p>
      <div className="button-row">
        {dashboard ? (
          <a href={`#dashboard/${dashboard}`}>Open Dashboard</a>
        ) : (
          <button
            type="button"
            disabled={busy}
            aria-label={`Add the ${kit.name} dashboard`}
            onClick={onDashboard}
          >
            Add Dashboard
          </button>
        )}
        {missing?.length === 0 ? (
          <span role="status">Alert rules are in place.</span>
        ) : (
          <button
            type="button"
            disabled={busy || !missing}
            aria-label={`Add ${missing?.length ?? ""} ${kit.name} alert rules`}
            onClick={() => missing && onRules(missing)}
          >
            Add {missing?.length ?? ""} Alert Rules
          </button>
        )}
        {kit.template && (
          <a href={pageHash("App templates")}>{kit.template} Template</a>
        )}
      </div>
    </li>
  );
}
