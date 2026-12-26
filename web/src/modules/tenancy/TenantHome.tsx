// What a tenant's members see (docs/TENANTS.md): the tenant chooser, the
// tenant's own pages, and the tenant switcher for people in more than one.
// The platform's pages stay for platform staff; a tenant's members see only
// their tenant.
import { lazy, Suspense, useEffect, useState, type FormEvent } from "react";
import { Building2, LogOut, ShieldCheck } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { differs, SettingScope } from "../../components/SettingsSection";
import { Brand, ErrorBox, Field, StateIcon } from "../../components/ui";
import { Facts, Status, Tabs } from "../../components/workspace";
import Security from "../auth/Security";
import { ActivityPanel, InvitationsPanel, MembersPanel } from "./panels";
import { ChatOpsPanels } from "../chatops/ChatOps";
import { requestIn } from "../chatops/model";
import { APIKeysPanel, NotificationsPanel, SectionsPanel } from "./open";
import { PushPanel } from "../notify/PushPanel";
import { OwnUsagePanel } from "./quotas";
import { OwnBillingPanel } from "./billing";
import { LogsPanel, ServersPanel } from "./workloads";
import { StacksPanel } from "./stacks";
import Errors from "../errors/Errors";
import WebAnalytics from "../webanalytics/WebAnalytics";
import { SecretsPanel } from "./TenantSecrets";
import {
  assetURL,
  BrandingPanel,
  brandStyle,
  DomainsPanel,
  GetStarted,
  TenantLogo,
  useTenantIcon,
} from "./brand";
import {
  roleLabel,
  statusLabels,
  statusTone,
  type TenancyMe,
  type TenantAccess,
  type TenantPolicy,
  type TenantView,
} from "./types";
import { enterTenant } from "./enter";
import TenantStart from "../start/TenantStart";
import TenantWelcome, { TenantOnboarding } from "./TenantWelcome";
import "./tenancy.css";

const NetworkInventory = lazy(() => import("../network/NetworkInventory"));

export { enterTenant };

const describeAccess = (t: TenantAccess) =>
  t.id === 1
    ? "Platform staff"
    : t.support
      ? "Support access until " + formatDateTime(t.support.expiresAt)
      : roleLabel(t.role);

/** TenantChooser asks someone in several tenants which to enter. */
export function TenantChooser({
  me,
  onLogout,
}: {
  me: TenancyMe;
  onLogout: () => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const open = me.tenants.filter(
    (t) => t.status !== "archived" && t.status !== "pending",
  );
  async function choose(slug: string) {
    setBusy(true);
    try {
      await enterTenant(slug);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <main className="tenancy-chooser" id="main">
      <section
        className="auth-card tenancy-chooser-card"
        aria-labelledby="choose"
      >
        <Brand />
        <h1 id="choose">Choose a Tenant</h1>
        <p>
          You belong to more than one. You can switch later from the top bar.
        </p>
        <ErrorBox error={error} />
        {open.length === 0 ? (
          <p>
            You are not a member of any open tenant. Ask its owner for an
            invitation.
          </p>
        ) : (
          <ul className="tenancy-choose">
            {open.map((t) => (
              <li key={t.id}>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void choose(t.id === 1 ? "platform" : t.slug)}
                >
                  <span>
                    <strong>{t.id === 1 ? "Platform" : t.name}</strong>
                    <br />
                    <small>{describeAccess(t)}</small>
                  </span>
                  {t.status !== "active" && (
                    <Status tone={statusTone(t.status)}>
                      {statusLabels[t.status]}
                    </Status>
                  )}
                </button>
              </li>
            ))}
          </ul>
        )}
        <button type="button" onClick={onLogout}>
          <LogOut size={16} aria-hidden="true" /> Sign Out
        </button>
      </section>
    </main>
  );
}

/** TenantSwitcher moves between the tenants a person may enter; it shows
 * only for someone with more than one. */
export function TenantSwitcher({ me }: { me: TenancyMe }) {
  const [error, setError] = useState("");
  const options = me.tenants.filter(
    (t) => t.status === "active" || t.status === "suspended",
  );
  if (options.length < 2) return null;
  const current = me.current?.id ?? 1;
  // A long name is cut short in the top bar: the full one is in the tip.
  const name =
    current === 1
      ? "Platform"
      : (options.find((o) => o.id === current)?.name ?? "");
  return (
    <label className="tenancy-switcher">
      <Building2 size={16} aria-hidden="true" />
      <select
        aria-label="Tenant"
        title={error || "Tenant: " + name}
        value={String(current)}
        onChange={(e) => {
          const t = options.find((o) => String(o.id) === e.target.value);
          if (t)
            void enterTenant(t.id === 1 ? "platform" : t.slug).catch((err) =>
              setError(message(err)),
            );
        }}
      >
        {options.map((t) => (
          <option key={t.id} value={String(t.id)}>
            {t.id === 1 ? "Platform" : t.name}
            {t.support ? " (Support)" : ""}
          </option>
        ))}
      </select>
    </label>
  );
}

/** tenantTabs are the tenant view's tabs, one per section
 * (internal/tenancy/sections.go), in order. */
const tenantTabs: { id: string; label: string; badge?: number }[] = [
  { id: "overview", label: "Overview" },
  // Everyone has it: it is a member's way in, not a section.
  { id: "welcome", label: "Welcome" },
  { id: "servers", label: "Servers" },
  { id: "stacks", label: "Stacks" },
  { id: "secrets", label: "Secrets" },
  { id: "logs", label: "Logs" },
  { id: "web-analytics", label: "Web Analytics" },
  { id: "errors", label: "Errors" },
  { id: "network", label: "Network" },
  { id: "notifications", label: "Notifications" },
  { id: "members", label: "Members" },
  { id: "invitations", label: "Invitations" },
  { id: "activity", label: "Activity" },
  { id: "policy", label: "Security Policy" },
  { id: "sections", label: "Sections" },
  { id: "usage", label: "Usage" },
  { id: "billing", label: "Billing" },
  { id: "branding", label: "Branding" },
  { id: "domains", label: "Domains" },
  { id: "chatops", label: "ChatOps" },
  { id: "api-keys", label: "API Keys" },
  { id: "account", label: "Your Account" },
];

/** TenantShell is a tenant's own pages, for its members. */
export function TenantShell({
  me,
  user,
  onLogout,
}: {
  me: TenancyMe;
  user: User;
  onLogout: () => void;
}) {
  const current = me.current!;
  const [view, setView] = useState<TenantView | null>(null),
    [error, setError] = useState(""),
    // A confirmation link from chat opens the ChatOps tab.
    [tab, setTab] = useState(() =>
      requestIn(location.hash) ? "chatops" : "overview",
    );
  // Support access sees what a viewer sees and changes nothing (TN3).
  const manage =
    !current.support && (current.role === "owner" || current.role === "admin");
  const suspended = current.status === "suspended";
  const readOnly = suspended || !!current.support;
  // Writing on containers and Stacks needs Operator or more (the server
  // checks the same).
  const operate =
    !readOnly &&
    (current.role === "owner" ||
      current.role === "admin" ||
      current.role === "operator");
  const loadView = () =>
    api<TenantView>("/tenant")
      .then(setView)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void loadView();
  }, []);
  async function endSupport() {
    try {
      await api(`/tenancy/support/${current.support!.id}/end`, "POST");
      await enterTenant("platform");
    } catch (e) {
      setError(message(e));
    }
  }
  // The tabs are the sections the server says this person sees: what the
  // platform withheld and what the tenant hid from their role are gone.
  const shown = new Set<string>(view?.sections ?? ["tenant/overview"]);
  const tabs = tenantTabs
    .filter((t) => t.id === "welcome" || shown.has("tenant/" + t.id))
    .filter((t) => t.id !== "account" || !current.support)
    .map((t) => (t.id === "members" ? { ...t, badge: view?.members } : t));
  const active = tabs.some((t) => t.id === tab) ? tab : "overview";
  // The tenant's branding (TN6): its accents on these pages, its logo
  // beside the WeManageIt mark and its icon on the browser tab.
  const brand = view?.brand;
  useTenantIcon(assetURL("/tenant/branding", "icon", brand));
  return (
    <div className="tenancy-shell" {...brandStyle(brand)}>
      <header className="tenancy-topbar">
        <div className="tenancy-marks">
          <Brand compact />
          <TenantLogo
            src={assetURL("/tenant/branding", "logo", brand)}
            name={current.name}
          />
        </div>
        <div className="tenancy-topbar-actions">
          <TenantSwitcher me={me} />
          <span
            className="muted"
            title={`${user.displayName || user.username} · ${describeAccess(current)}`}
          >
            {user.displayName || user.username} · {describeAccess(current)}
          </span>
          <button
            type="button"
            className="tenancy-sign-out"
            title="Sign Out"
            onClick={onLogout}
          >
            <LogOut size={16} aria-hidden="true" /> <span>Sign Out</span>
          </button>
        </div>
      </header>
      <main className="tenancy-shell-main" id="main">
        {current.support && (
          <div
            className="tenancy-banner state-surface state-warn"
            role="status"
          >
            <StateIcon state="warn" />
            <span>
              Support access, read-only, until{" "}
              {formatDateTime(current.support.expiresAt)}. Reason:{" "}
              {current.support.reason}. You see what a Viewer sees, and the
              tenant&apos;s Activity records that you entered.
            </span>
            <button type="button" onClick={() => void endSupport()}>
              End Support Access
            </button>
          </div>
        )}
        {suspended && (
          <div
            className="tenancy-banner state-surface state-warn"
            role="status"
          >
            <StateIcon state="warn" />
            <span>
              <strong>This tenant is suspended.</strong> You can look but not
              change anything; its servers keep running.
              {view?.statusReason
                ? " Reason: " + view.statusReason + "."
                : ""}{" "}
              Contact the platform&apos;s administrators to resume it.
            </span>
          </div>
        )}
        <h1>{current.name}</h1>
        {view && (
          <TenantOnboarding
            tabs={tabs.map((t) => t.id)}
            quiet={readOnly}
            onOpen={setTab}
          />
        )}
        <ErrorBox error={error} />
        <Tabs label="Tenant" tabs={tabs} active={active} onChange={setTab}>
          {active === "welcome" && (
            <TenantWelcome
              current={current}
              tabs={tabs.map((t) => t.id)}
              manage={manage}
              readOnly={readOnly}
              onOpen={setTab}
            />
          )}
          {active === "overview" && manage && (
            <GetStarted readOnly={readOnly} onOpen={setTab} />
          )}
          {active === "overview" && (
            <TenantStart canEdit={manage && !readOnly} />
          )}
          {active === "overview" && (
            <section className="panel tenancy-panel">
              <h2>Overview</h2>
              <Facts
                items={[
                  [
                    "Status",
                    <Status tone={statusTone(current.status)}>
                      {statusLabels[current.status]}
                    </Status>,
                  ],
                  ["Your role", describeAccess(current)],
                  ["Members", view ? String(view.members) : undefined],
                  [
                    "Sign-in address",
                    <span className="mono">
                      {location.origin}/t/{current.slug}
                    </span>,
                  ],
                  [
                    "Second factor",
                    view
                      ? view.policy.mfaRequired
                        ? "Required for every member"
                        : "Each member's choice"
                      : undefined,
                  ],
                ]}
              />
            </section>
          )}
          {active === "servers" && <ServersPanel canWrite={operate} />}
          {active === "stacks" && <StacksPanel canWrite={operate} />}
          {active === "secrets" && (
            <SecretsPanel manage={manage && !readOnly} />
          )}
          {active === "logs" && <LogsPanel />}
          {active === "web-analytics" && (
            <WebAnalytics user={user} tenant readOnly={readOnly} />
          )}
          {active === "errors" && (
            <Errors user={user} tenant readOnly={readOnly} />
          )}
          {active === "network" && (
            <Suspense fallback={<p role="status">Loading the network</p>}>
              <NetworkInventory own admin={false} operator={operate} />
            </Suspense>
          )}
          {active === "notifications" && (
            <>
              <NotificationsPanel readOnly={readOnly} />
              <PushPanel />
            </>
          )}
          {active === "members" && (
            <MembersPanel
              base="/tenant"
              actorRole={current.role}
              manage={manage && !suspended}
              selfId={user.id}
            />
          )}
          {active === "invitations" && (
            <InvitationsPanel
              base="/tenant"
              actorRole={current.role}
              writable={!readOnly}
            />
          )}
          {active === "activity" && <ActivityPanel base="/tenant" />}
          {active === "policy" && <PolicyPanel readOnly={readOnly} />}
          {active === "sections" && (
            <SectionsPanel
              readOnly={readOnly}
              onSaved={() => void loadView()}
            />
          )}
          {active === "usage" && <OwnUsagePanel />}
          {active === "billing" && <OwnBillingPanel />}
          {active === "branding" && (
            <BrandingPanel
              readOnly={readOnly}
              onSaved={() => void loadView()}
            />
          )}
          {active === "domains" && <DomainsPanel readOnly={readOnly} />}
          {active === "chatops" && <ChatOpsPanels tenant readOnly={readOnly} />}
          {active === "api-keys" && (
            <APIKeysPanel
              readOnly={readOnly}
              canChange={["owner", "admin", "operator"].includes(current.role)}
            />
          )}
          {active === "account" && <Security user={user} limited />}
        </Tabs>
      </main>
    </div>
  );
}

function PolicyPanel({ readOnly }: { readOnly: boolean }) {
  const [policy, setPolicy] = useState<TenantPolicy | null>(null),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    [changed, setChanged] = useState(false),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<TenantPolicy>("/tenant/policy")
      .then(setPolicy)
      .catch((e) => setError(message(e)));
  }, []);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!policy) return;
    const input = read(e.currentTarget);
    setBusy(true);
    setSaved(false);
    try {
      setPolicy(
        await api<TenantPolicy>("/tenant/policy", "PUT", {
          ...input,
          version: policy.version,
        }),
      );
      setError("");
      setChanged(false);
      setSaved(true);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  // The fields keep their own values: they are read when one changes.
  const read = (form: HTMLFormElement) => {
    const f = new FormData(form);
    return {
      mfaRequired: f.get("mfa") === "on",
      sessionHours: Number(f.get("hours")),
      ipAllow: String(f.get("ips") ?? "")
        .split(/[\s,]+/)
        .filter(Boolean),
    };
  };
  if (!policy)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  return (
    <section className="panel tenancy-panel" aria-labelledby="policy-title">
      <h2 id="policy-title">Security Policy</h2>
      <p className="help-text">
        Applies to every member of this tenant on every click. Platform staff on
        support access are recorded in Activity instead.
      </p>
      <SettingScope
        scope="workspace"
        detail="for every member of this tenant"
        changed={changed}
      />
      <form
        onSubmit={submit}
        key={policy.version}
        onChange={(e) =>
          setChanged(
            differs(read(e.currentTarget), policy, [
              "mfaRequired",
              "sessionHours",
              "ipAllow",
            ]),
          )
        }
      >
        <ErrorBox error={error} />
        {saved && (
          <div className="success" role="status">
            Saved. It applies from each member&apos;s next click.
          </div>
        )}
        <fieldset disabled={readOnly || busy}>
          <label className="check">
            <input
              type="checkbox"
              name="mfa"
              defaultChecked={policy.mfaRequired}
            />{" "}
            Require a Second Factor for Every Member
          </label>
          <Field
            label="Session lifetime (hours)"
            hint="0 keeps the platform's. At most 720."
            keepHint
          >
            <input
              name="hours"
              type="number"
              min={0}
              max={720}
              defaultValue={policy.sessionHours}
            />
          </Field>
          <Field
            label="Allowed addresses (optional)"
            hint="One address or network per line, such as 203.0.113.0/24. Empty allows any. Your own address must be on it."
            keepHint
          >
            <textarea
              name="ips"
              rows={4}
              defaultValue={policy.ipAllow.join("\n")}
            />
          </Field>
          <div className="form-actions">
            <button className="primary">
              <ShieldCheck size={16} aria-hidden="true" /> Save Policy
            </button>
          </div>
        </fieldset>
      </form>
    </section>
  );
}
