// Settings' two Onboarding cards (docs/ONBOARDING.md): a person's own, under
// Your Account, and the administrator's, under General. A tenant's admins
// have the same form for their tenant (its Welcome tab).
import { useEffect, useState, type FormEvent } from "react";
import { Hand, Plus, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ErrorBox, Field } from "../../components/ui";
import { itemTexts } from "../onboarding/items";
import {
  changeOnboarding,
  loadOnboarding,
  openWhatsNew,
  resetOnboarding,
  safeLink,
  startTour,
  useOnboarding,
  type OnboardingSettings,
} from "../onboarding/model";

/** OnboardingPreferences is the person's own card. */
export function OnboardingPreferences() {
  const s = useOnboarding();
  const [error, setError] = useState(""),
    [said, setSaid] = useState("");
  async function run(work: () => Promise<unknown>, done: string) {
    setError("");
    setSaid("");
    try {
      await work();
      setSaid(done);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel" aria-labelledby="own-onboarding">
      <h3 id="own-onboarding">
        <Hand size={20} aria-hidden="true" /> Onboarding
      </h3>
      <HelpTip doc="onboarding">
        The welcome page, tours and your setup checklist. Your progress is
        stored on this server for your account only.
      </HelpTip>
      <ErrorBox error={error} />
      {!s ? (
        <p className="muted">Loading…</p>
      ) : (
        <>
          <fieldset className="ob-choices">
            <legend className="sr-only">What Shows</legend>
            <label>
              <input
                type="checkbox"
                checked={s.hints}
                onChange={(e) =>
                  void run(
                    () => changeOnboarding({ hints: e.target.checked }),
                    "Saved.",
                  )
                }
              />
              Offer A Page&apos;s Tour On The Page
            </label>
            <label>
              <input
                type="checkbox"
                checked={!s.checklist.dismissed}
                onChange={(e) =>
                  void run(
                    () =>
                      changeOnboarding({
                        checklistDismissed: !e.target.checked,
                      }),
                    "Saved.",
                  )
                }
              />
              Show the Setup Checklist
            </label>
          </fieldset>
          <div className="ob-actions">
            <a className="button" href="#Welcome">
              Open the Welcome Page
            </a>
            <button type="button" onClick={() => startTour()}>
              Take the Tour
            </button>
            <button type="button" onClick={() => startTour("pages")}>
              Tour the Main Pages
            </button>
            <button type="button" onClick={openWhatsNew}>
              What&apos;s New
            </button>
            <button
              type="button"
              onClick={async () => {
                if (
                  await confirmAction({
                    title: "Start Your Onboarding Again?",
                    body: "Finished tours, your goals and the items you marked are forgotten, and the welcome page opens at your next sign-in.",
                    confirmLabel: "Start Again",
                  })
                )
                  void run(resetOnboarding, "Your onboarding starts again.");
              }}
            >
              Start Again
            </button>
          </div>
        </>
      )}
      <p role="status">{said}</p>
    </section>
  );
}

const cards: [string, string][] = [
  ["health", "Is This Install Healthy?"],
  ["goals", "What Do You Want to Do First?"],
  ["quick-start", "Quick Start"],
  ["preferences", "Make It Yours"],
  ["sample-data", "Sample Data"],
  ["find-again", "Find This Again"],
];

/** OnboardingSettingsCard is the administrator's card: base is where the
 * settings are, reset where everyone's onboarding is started again. */
export function OnboardingSettingsCard({
  base = "/onboarding/settings",
  reset = "/onboarding/reset",
  people = "/users",
  tenant = false,
  readOnly = false,
}: {
  base?: string;
  reset?: string;
  /** Who one person's reset can choose from; empty offers everyone only. */
  people?: string;
  /** A tenant has no platform checklist or What's New to set. */
  tenant?: boolean;
  readOnly?: boolean;
}) {
  const [s, setS] = useState<OnboardingSettings | null>(null),
    [users, setUsers] = useState<{ id: string; username: string }[]>([]),
    [who, setWho] = useState(""),
    [error, setError] = useState(""),
    [said, setSaid] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<OnboardingSettings>(base)
      .then(setS)
      .catch((e) => setError(message(e)));
    if (people)
      api<{ id: string; username: string }[]>(people)
        .then((list) => setUsers(Array.isArray(list) ? list : []))
        .catch(() => setUsers([]));
  }, [base, people]);
  const change = (patch: Partial<OnboardingSettings>) => {
    setS((now) => now && { ...now, ...patch });
    setSaid("");
  };
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!s) return;
    setBusy(true);
    setError("");
    try {
      setS(await api<OnboardingSettings>(base, "PUT", s));
      setSaid("Saved.");
      void loadOnboarding().catch(() => {});
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function startAgain(userId: string) {
    const name = users.find((u) => u.id === userId)?.username;
    if (
      !(await confirmAction({
        title: name
          ? `Start ${name}'s Onboarding Again?`
          : "Start Everyone's Onboarding Again?",
        body: name
          ? "The welcome page opens at their next sign-in, and tours are offered again."
          : "The welcome page opens at each person's next sign-in, and tours are offered again. This is recorded in Activity.",
        confirmLabel: "Start Again",
      }))
    )
      return;
    setError("");
    try {
      const r = await api<{ people: number }>(
        reset,
        "POST",
        userId ? { scope: "user", userId } : { scope: "everyone" },
      );
      setSaid(
        r.people === 1
          ? "Onboarding starts again for 1 person."
          : `Onboarding starts again for ${r.people} people.`,
      );
      void loadOnboarding().catch(() => {});
    } catch (e) {
      setError(message(e));
    }
  }
  const toggle = (
    key: "hiddenCards" | "hiddenItems",
    id: string,
    show: boolean,
  ) =>
    s &&
    change({
      [key]: show ? s[key].filter((x) => x !== id) : [...s[key], id],
    });
  const box = (
    label: string,
    checked: boolean,
    set: (on: boolean) => unknown,
  ) => (
    <label key={label}>
      <input
        type="checkbox"
        checked={checked}
        disabled={readOnly}
        onChange={(e) => set(e.target.checked)}
      />
      {label}
    </label>
  );
  return (
    <section className="panel" aria-labelledby="onboarding-settings">
      <h3 id="onboarding-settings">
        <Hand size={20} aria-hidden="true" /> Onboarding
      </h3>
      <HelpTip doc="onboarding" section="Settings">
        What people see when they first sign in. Turned off, nothing opens by
        itself, and everything stays under Help.
      </HelpTip>
      <ErrorBox error={error} />
      {!s ? (
        !error && <p className="muted">Loading…</p>
      ) : (
        <form className="form-stack" onSubmit={(e) => void save(e)}>
          <fieldset className="ob-choices">
            <legend>What Opens by Itself</legend>
            {box("Welcome Page at the First Sign-In", s.enabled, (enabled) =>
              change({ enabled }),
            )}
            {!tenant &&
              box("What's New After an Upgrade", s.whatsNew, (whatsNew) =>
                change({ whatsNew }),
              )}
            {!tenant &&
              box("Page Tours, Offered on the Page", s.pageTours, (pageTours) =>
                change({ pageTours }),
              )}
            {box(
              "Main Tour at Each Sign-In Until Finished",
              s.requireTour,
              (requireTour) => change({ requireTour }),
            )}
          </fieldset>
          <Field
            label="Welcome Message (Optional)"
            hint="Plain text, shown as a note from you."
          >
            <textarea
              rows={4}
              maxLength={2000}
              value={s.message}
              readOnly={readOnly}
              onChange={(e) => change({ message: e.target.value })}
            />
          </Field>
          <fieldset className="ob-choices">
            <legend>Links</legend>
            {s.links.map((l, i) => {
              const set = (patch: Partial<typeof l>) =>
                change({
                  links: s.links.map((x, n) =>
                    n === i ? { ...x, ...patch } : x,
                  ),
                });
              return (
                <div className="ob-link-row" key={i}>
                  <Field label="Label">
                    <input
                      required
                      maxLength={80}
                      value={l.label}
                      readOnly={readOnly}
                      onChange={(e) => set({ label: e.target.value })}
                    />
                  </Field>
                  <Field
                    label="Address"
                    error={
                      l.url && !safeLink(l.url)
                        ? "Start with https:// or http://."
                        : ""
                    }
                  >
                    <input
                      required
                      maxLength={500}
                      placeholder="https://help.example.com"
                      value={l.url}
                      readOnly={readOnly}
                      onChange={(e) => set({ url: e.target.value })}
                    />
                  </Field>
                  {!readOnly && (
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Remove Link ${l.label || i + 1}`}
                      title="Remove"
                      onClick={() =>
                        change({ links: s.links.filter((_, n) => n !== i) })
                      }
                    >
                      <X size={16} aria-hidden="true" />
                    </button>
                  )}
                </div>
              );
            })}
            {!readOnly && s.links.length < 10 && (
              <button
                type="button"
                onClick={() =>
                  change({ links: [...s.links, { label: "", url: "" }] })
                }
              >
                <Plus size={16} aria-hidden="true" /> Add Link
              </button>
            )}
          </fieldset>
          {!tenant && (
            <>
              <fieldset className="ob-choices">
                <legend>Parts of the Welcome Page</legend>
                {cards.map(([id, label]) =>
                  box(label, !s.hiddenCards.includes(id), (on) =>
                    toggle("hiddenCards", id, on),
                  ),
                )}
              </fieldset>
              <fieldset className="ob-choices">
                <legend>Checklist Items That Apply Here</legend>
                {Object.entries(itemTexts).map(([id, text]) =>
                  box(text.title, !s.hiddenItems.includes(id), (on) =>
                    toggle("hiddenItems", id, on),
                  ),
                )}
              </fieldset>
            </>
          )}
          {!readOnly && (
            <div className="ob-actions">
              <button
                type="submit"
                className="primary"
                disabled={busy || s.links.some((l) => !safeLink(l.url))}
              >
                Save Onboarding
              </button>
            </div>
          )}
        </form>
      )}
      {s && !readOnly && (
        <fieldset className="ob-choices">
          <legend>Start Again</legend>
          <div className="ob-actions">
            {people && (
              <>
                <select
                  aria-label="Person"
                  value={who}
                  onChange={(e) => setWho(e.target.value)}
                >
                  <option value="">Choose a person</option>
                  {users.map((u) => (
                    <option key={u.id} value={u.id}>
                      {u.username}
                    </option>
                  ))}
                </select>
                <button
                  type="button"
                  disabled={!who}
                  onClick={() => void startAgain(who)}
                >
                  Start Again for This Person
                </button>
              </>
            )}
            <button type="button" onClick={() => void startAgain("")}>
              Start Again for Everyone
            </button>
          </div>
        </fieldset>
      )}
      <p role="status">{said}</p>
    </section>
  );
}
