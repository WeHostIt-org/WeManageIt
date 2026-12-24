// The welcome page (docs/ONBOARDING.md). It opens by itself once, at an
// account's first sign-in, and stays at /welcome and under Help. An
// administrator's helps set the install up; everyone else's (Invited.tsx)
// says what their role can do.
import { useEffect, useState } from "react";
import {
  AlertTriangle,
  ArrowRight,
  Bell,
  CheckCircle2,
  Circle,
  CircleHelp,
  GitBranch,
  HeartPulse,
  LayoutTemplate,
  Server,
  UserPlus,
} from "lucide-react";
import { api, message, type User } from "../../lib/api";
import {
  dateTimePrefs,
  savedDateTimePrefs,
  timeZones,
  zoneLabel,
  browserZone,
} from "../../lib/datetime";
import {
  loadDateTimePrefs,
  saveOwnDateTimePrefs,
} from "../../lib/datetime-sync";
import { useEdition } from "../../lib/edition";
import { settingsHash } from "../../lib/settings-catalog";
import { pageHash, type Page } from "../../lib/workspaces";
import { useAppearance } from "../../components/AccessibilityPanel";
import { ErrorBox, Field } from "../../components/ui";
import { SetupChecklist } from "./Checklist";
import { quickCards } from "./items";
import Invited from "./Invited";
import {
  byGoals,
  changeOnboarding,
  goals,
  safeLink,
  startTour,
  useOnboarding,
  type HealthCheck,
} from "./model";
import SampleDataSwitch from "./SampleData";

export type WelcomeProps = {
  user: User;
  /** Whether the person's navigation offers a page (role, edition and
   * Sections): what it does not offer is not mentioned here. */
  shown: (page: Page) => boolean;
  /** Opens the add server form. */
  onAddServer: () => void;
  /** Leaves for the person's start page. */
  onHome: () => void;
};

export const roleNames: Record<string, string> = {
  admin: "Administrator",
  operator: "Operator",
  viewer: "Viewer",
};

export default function Welcome(props: WelcomeProps) {
  const s = useOnboarding();
  const seen = !s || !s.showWelcome;
  // Opening the page is enough: it does not open by itself again.
  useEffect(() => {
    if (!seen) void changeOnboarding({ welcomeSeen: true }).catch(() => {});
  }, [seen]);
  return props.user.role === "admin" ? (
    <Setup {...props} />
  ) : (
    <Invited {...props} />
  );
}

/** The page's first line: who is signed in, and the way out. */
export function WelcomeBar({
  user,
  onHome,
}: {
  user: User;
  onHome: () => void;
}) {
  return (
    <div className="ob-bar">
      <span>
        Signed in as <strong>{user.displayName || user.username}</strong> ·{" "}
        {roleNames[user.role] ?? user.role}
      </span>
      <button type="button" onClick={onHome}>
        Skip For Now
      </button>
    </div>
  );
}

function Setup({ user, shown, onAddServer, onHome }: WelcomeProps) {
  const s = useOnboarding();
  const edition = useEdition();
  const hidden = (card: string) => !!s?.hiddenCards.includes(card);
  const cards = byGoals(quickCards, s?.goals ?? []).filter((c) =>
    shown(c.page),
  );
  return (
    <div className="ob-page">
      <WelcomeBar user={user} onHome={onHome} />
      <div className="ob-columns">
        <div className="ob-main">
          <section className="panel ob-hero" aria-labelledby="ob-title">
            <p className="ob-ready">
              <CheckCircle2 size={18} aria-hidden="true" />
              Setup complete. Your administrator account is ready.
            </p>
            <h1 id="ob-title">
              Welcome to {edition.product}, {user.displayName || user.username}
            </h1>
            <p>
              Add your servers and see them in one place. A small agent on each
              server connects out to this one, so you open no ports on them.
            </p>
            <div className="ob-actions">
              <button
                type="button"
                className="primary"
                onClick={() => startTour()}
              >
                Take The 2-Minute Tour
              </button>
              {shown("Environments") && (
                <button type="button" onClick={onAddServer}>
                  Add Your First Server
                </button>
              )}
            </div>
            {!hidden("sample-data") && <SampleDataSwitch />}
          </section>
          <AdministratorNote />
          {!hidden("health") && <Health />}
          {!hidden("goals") && <Goals />}
          {!hidden("quick-start") && cards.length > 0 && (
            <section aria-labelledby="ob-quick">
              <h2 id="ob-quick">Quick Start</h2>
              <ul className="ob-cards">
                {cards.map((c) => {
                  const Icon = cardIcons[c.id];
                  const inner = (
                    <>
                      <Icon size={20} aria-hidden="true" />
                      <strong>{c.title}</strong>
                      <span>{c.text}</span>
                    </>
                  );
                  return (
                    <li key={c.id}>
                      {c.id === "server" ? (
                        <button type="button" onClick={onAddServer}>
                          {inner}
                        </button>
                      ) : (
                        <a
                          className="ob-card"
                          href={c.hash ?? pageHash(c.page)}
                        >
                          {inner}
                        </a>
                      )}
                    </li>
                  );
                })}
              </ul>
            </section>
          )}
          {!hidden("preferences") && <Preferences />}
        </div>
        <div className="ob-side">
          <SetupChecklist shown={shown} onAddServer={onAddServer} />
          {s?.checklist.dismissed && <BringBack />}
          {!hidden("find-again") && <FindAgain />}
          <Footnote />
        </div>
      </div>
    </div>
  );
}

const cardIcons: Record<string, typeof Server> = {
  server: Server,
  monitor: HeartPulse,
  channel: Bell,
  invite: UserPlus,
  git: GitBranch,
  app: LayoutTemplate,
};

export function BringBack() {
  const [error, setError] = useState("");
  return (
    <section className="panel ob-aside" aria-label="Setup Checklist">
      <h2>Setup Checklist</h2>
      <p>You put the checklist away.</p>
      <ErrorBox error={error} />
      <button
        type="button"
        onClick={() =>
          void changeOnboarding({ checklistDismissed: false }).catch((e) =>
            setError(message(e)),
          )
        }
      >
        Show The Checklist
      </button>
    </section>
  );
}

/** The administrator's own words and links. They are plain text: nothing in
 * them is read as markup, and Core only keeps http and https links. */
export function AdministratorNote({ side = false }: { side?: boolean }) {
  const s = useOnboarding();
  if (!s || (!s.message && s.links.length === 0)) return null;
  return (
    <section
      className={"panel ob-note" + (side ? " ob-aside" : "")}
      aria-labelledby="ob-note"
    >
      <h2 id="ob-note">A Note From Your Administrator</h2>
      {s.message && <p className="ob-note-text">{s.message}</p>}
      {s.links.length > 0 && (
        <ul>
          {s.links.map((l) => (
            <SafeLink key={l.url + l.label} {...l} />
          ))}
        </ul>
      )}
    </section>
  );
}

function SafeLink({ label, url }: { label: string; url: string }) {
  const href = safeLink(url);
  if (!href) return null;
  return (
    <li>
      <a href={href} target="_blank" rel="noopener noreferrer nofollow">
        {label}
      </a>{" "}
      <small>{new URL(href).host}</small>
    </li>
  );
}

export function FindAgain() {
  return (
    <section className="panel ob-aside" aria-labelledby="ob-again">
      <h2 id="ob-again">Find This Again</h2>
      <p>Nothing is lost if you skip. Come back any time:</p>
      <ul className="ob-again">
        <li>
          <CircleHelp size={16} aria-hidden="true" /> Help, then Welcome Page
        </li>
        <li>
          <CircleHelp size={16} aria-hidden="true" /> Help, then Take The Tour
        </li>
        <li>
          <kbd>Ctrl</kbd> <kbd>K</kbd> and type “tour”
        </li>
      </ul>
    </section>
  );
}

export const Footnote = () => (
  <p className="ob-foot">
    Your onboarding progress is stored on this server, for your account only.
    Nothing about it is sent anywhere else.
  </p>
);

export function Goals() {
  const s = useOnboarding();
  const [error, setError] = useState("");
  if (!s) return null;
  return (
    <section aria-labelledby="ob-goals">
      <h2 id="ob-goals">What Do You Want To Do First?</h2>
      <p id="ob-goals-help">
        Choose any. This puts what you chose first and hides nothing.
      </p>
      <ErrorBox error={error} />
      <div
        className="ob-goals"
        role="group"
        aria-labelledby="ob-goals"
        aria-describedby="ob-goals-help"
      >
        {goals.map(([id, label]) => {
          const on = s.goals.includes(id);
          return (
            <button
              key={id}
              type="button"
              aria-pressed={on}
              onClick={() =>
                void changeOnboarding({
                  goals: on
                    ? s.goals.filter((g) => g !== id)
                    : [...s.goals, id],
                }).catch((e) => setError(message(e)))
              }
            >
              {on && <CheckCircle2 size={16} aria-hidden="true" />}
              {label}
            </button>
          );
        })}
      </div>
    </section>
  );
}

const healthTexts: Record<string, { title: string; hash?: string }> = {
  database: { title: "Database" },
  cache: { title: "Cache", hash: settingsHash("platform", "performance") },
  address: { title: "Web Address", hash: settingsHash("security", "https") },
  "time-zone": {
    title: "Time Zone",
    hash: settingsHash("general", "datetime-defaults"),
  },
  email: { title: "Email", hash: settingsHash("notifications", "mail") },
  "core-backup": { title: "Core Backup", hash: pageHash("Schedules") },
};
const healthWords = {
  ready: "Ready",
  setup: "Needs Setup",
  problem: "Problem",
};
const healthIcons = {
  ready: CheckCircle2,
  setup: Circle,
  problem: AlertTriangle,
};

function Health() {
  const [checks, setChecks] = useState<HealthCheck[] | null>(null),
    [error, setError] = useState("");
  const load = () => {
    setError("");
    api<{ checks: HealthCheck[] }>("/onboarding/health")
      .then((r) => setChecks(r.checks))
      .catch((e) => setError(message(e)));
  };
  useEffect(load, []);
  return (
    <section aria-labelledby="ob-health">
      <h2 id="ob-health">Is This Install Healthy?</h2>
      {error && (
        <>
          <ErrorBox error={error} />
          <button type="button" onClick={load}>
            Retry
          </button>
        </>
      )}
      {!checks && !error && <p role="status">Checking…</p>}
      {checks && (
        <ul className="ob-health">
          {checks.map((c) => {
            const text = healthTexts[c.key] ?? { title: c.key };
            const Icon = healthIcons[c.state];
            return (
              <li key={c.key} data-state={c.state}>
                <Icon size={18} aria-hidden="true" />
                <strong>{text.title}</strong>
                <span className="ob-health-state">{healthWords[c.state]}</span>
                <span className="ob-health-detail">{c.detail}</span>
                {c.state !== "ready" && text.hash && (
                  <a href={text.hash} aria-label={`Set Up ${text.title}`}>
                    Set Up <ArrowRight size={14} aria-hidden="true" />
                  </a>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

export function Preferences() {
  const [look, choose] = useAppearance();
  const [own, setOwn] = useState(() => savedDateTimePrefs().own);
  const [error, setError] = useState("");
  useEffect(() => {
    void loadDateTimePrefs().then((r) => r && setOwn(r.own));
  }, []);
  return (
    <section aria-labelledby="ob-prefs">
      <h2 id="ob-prefs">Make It Yours</h2>
      <ErrorBox error={error} />
      <div className="ob-prefs">
        <Field label="Theme">
          <select
            value={look.theme}
            onChange={(e) =>
              choose({ theme: e.target.value as typeof look.theme })
            }
          >
            <option value="system">Same As My Device</option>
            <option value="light">Light</option>
            <option value="dark">Dark</option>
          </select>
        </Field>
        <Field label="Spacing">
          <select
            value={look.density}
            onChange={(e) =>
              choose({ density: e.target.value as typeof look.density })
            }
          >
            <option value="compact">Compact</option>
            <option value="comfortable">Comfortable</option>
            <option value="roomy">Roomy</option>
          </select>
        </Field>
        <Field label="Time Zone">
          <select
            value={own.timeZone}
            onChange={(e) => {
              const next = { ...own, timeZone: e.target.value };
              setOwn(next);
              setError("");
              saveOwnDateTimePrefs(next)
                .then((r) => setOwn(r.own))
                .catch((err) => setError(message(err)));
            }}
          >
            <option value="auto">
              Automatic (
              {dateTimePrefs().timeZone === "auto" || own.timeZone !== "auto"
                ? browserZone()
                : dateTimePrefs().timeZone}
              )
            </option>
            {timeZones().map((z) => (
              <option key={z} value={z}>
                {zoneLabel(z)}
              </option>
            ))}
          </select>
        </Field>
      </div>
    </section>
  );
}
