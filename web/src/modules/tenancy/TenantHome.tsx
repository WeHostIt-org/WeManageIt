// What a tenant's members see (docs/TENANTS.md): the tenant chooser, the
// tenant's own pages, and the tenant switcher for people in more than one.
// The platform's pages stay for platform staff; a tenant's members see only
// their tenant.
import { MetricsPanel } from "./metrics";
import { pageAt, visibleGroups } from "./nav";
import { GroupsPanel, RolesPanel } from "./roles";
import { ConnectPanel, SignInPanel } from "./signin";
import { SupportPanel, SupportRequests } from "./support";
import {
  ArrangeQuick,
  QuickStar,
  TenantSearch,
  useTenantQuickAccess,
} from "./search";
import { PageName, PanelTitle } from "./title";
import {
  lazy,
  Suspense,
  useEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import {
  Bell,
  BookOpen,
  BrainCircuit,
  Bug,
  Building2,
  ChartColumn,
  Megaphone,
  ChartSpline,
  CircleUser,
  Coins,
  Eye,
  Gauge,
  Globe,
  Mail,
  Hand,
  History,
  KeyRound,
  Layers,
  LayoutDashboard,
  ListChecks,
  Plug,
  Workflow,
  Lock,
  LogIn,
  LogOut,
  MailPlus,
  Menu,
  MessageSquare,
  Network,
  Palette,
  Radio,
  ScrollText,
  Server,
  ShieldCheck,
  UserCog,
  Users,
  UsersRound,
  type LucideIcon,
  Siren,
} from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { leave } from "../../lib/leave-guard";
import { clearAuthOutcome, isLinkOutcome } from "../../lib/workspaces";
import { differs, SettingScope } from "../../components/SettingsSection";
import { Brand, ErrorBox, Field, StateIcon } from "../../components/ui";
import { Facts, Status } from "../../components/workspace";
import Security from "../auth/Security";
import { DataPanel } from "./data";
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
import ClientAds from "../advertising/ClientAds";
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

const TenantDocs = lazy(() => import("./docs"));
const TenantOnCall = lazy(() => import("./oncall"));
const TenantStatusPage = lazy(() => import("./status"));
const EmailPanel = lazy(() => import("./email"));
const TenantKnowledge = lazy(() => import("./knowledge"));
const TenantFlows = lazy(() => import("./flows"));
const TenantPlugins = lazy(() => import("./plugins"));
const CustomersPanel = lazy(() =>
  import("./resellers").then((m) => ({ default: m.CustomersPanel })),
);
const TenantRunbooks = lazy(() => import("./runbooks"));
const NetworkInventory = lazy(() => import("../network/NetworkInventory"));

export { enterTenant };

const describeAccess = (t: TenantAccess) =>
  t.id === 1
    ? "Platform staff"
    : t.support
      ? "Support access until " + formatDateTime(t.support.expiresAt)
      : roleLabel(t.role, t.roleName);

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

/** The sidebar's icon for each page (nav.ts). */
const icons: Record<string, LucideIcon> = {
  overview: LayoutDashboard,
  welcome: Hand,
  notifications: Bell,
  servers: Server,
  stacks: Layers,
  network: Network,
  secrets: Lock,
  metrics: ChartSpline,
  logs: ScrollText,
  "web-analytics": ChartColumn,
  advertising: Megaphone,
  errors: Bug,
  oncall: Siren,
  "status-page": Radio,
  docs: BookOpen,
  runbooks: ListChecks,
  flows: Workflow,
  plugins: Plug,
  knowledge: BrainCircuit,
  members: Users,
  invitations: MailPlus,
  roles: UserCog,
  groups: UsersRound,
  "sign-in": LogIn,
  policy: ShieldCheck,
  "api-keys": KeyRound,
  activity: History,
  account: CircleUser,
  usage: Gauge,
  billing: Coins,
  customers: Building2,
  branding: Palette,
  domains: Globe,
  email: Mail,
  sections: Eye,
  chatops: MessageSquare,
};

/** Pages that bring their own heading. */
const ownHeading = new Set(["overview", "welcome"]);

/** The page the address asks for: a confirmation link from chat opens
 * ChatOps, a test sign-in comes back to Sign-In, and connecting an account
 * to Your Account, which says how it ended. */
function firstPage() {
  const q = new URLSearchParams(location.search);
  if (requestIn(location.hash)) return "chatops";
  const at = pageAt(location.hash);
  if (at) return at;
  if (isLinkOutcome(q.get("auth"))) return "account";
  return q.get("tenant") === "sign-in" ? "sign-in" : "overview";
}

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
    [tab, setTab] = useState(firstPage);
  const [menu, setMenu] = useState(false);
  // Support access sees what a viewer sees and changes nothing (TN3).
  const manage =
    !current.support && (current.role === "owner" || current.role === "admin");
  const suspended = current.status === "suspended";
  const readOnly = suspended || !!current.support;
  // What their role and groups let them change (the server checks the same).
  const operate = (area: string) => !readOnly && !!view?.can[area]?.change;
  const loadView = () =>
    api<TenantView>("/tenant")
      .then(setView)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void loadView();
    // A sign-in's outcome is spent once someone is in; Your Account shows
    // and removes a connection's.
    if (!isLinkOutcome(new URLSearchParams(location.search).get("auth")))
      clearAuthOutcome();
  }, []);
  async function endSupport() {
    try {
      await api(`/tenancy/support/${current.support!.id}/end`, "POST");
      await enterTenant("platform");
    } catch (e) {
      setError(message(e));
    }
  }
  // The pages are the sections the server says this person sees: what the
  // platform withheld and what the tenant hid from their role are gone.
  const groups = visibleGroups(view?.sections, !!current.support);
  const pages = groups.flatMap((g) => g.pages);
  const active = pages.find((p) => p.id === tab)?.id ?? "overview";
  const title = pages.find((p) => p.id === active)?.label ?? "Overview";
  const main = useRef<HTMLElement>(null);
  const quick = useTenantQuickAccess(setError);
  const favourites = quick.pages.flatMap((k) =>
    pages.filter((p) => p.id === k),
  );
  // visit draws a page anew when it is chosen again: back to its start.
  const [visit, setVisit] = useState(0);
  function open(id: string, link?: string) {
    leave(() => {
      // Some pages keep their view in the address; the others have none.
      if (link) {
        // The search's results name the thing itself.
        if (location.hash === link)
          dispatchEvent(new PopStateEvent("popstate"));
        else location.hash = link;
      } else if (location.hash) {
        history.replaceState(null, "", " ");
        // The page itself, chosen again, goes back to its first view.
        dispatchEvent(new PopStateEvent("popstate"));
      }
      if (!link && id === active) setVisit((v) => v + 1);
      setTab(id);
      setMenu(false);
      // The new page starts at its top, and a screen reader hears its name.
      window.scrollTo(0, 0);
      main.current?.focus({ preventScroll: true });
    });
  }
  // A link to something with an address, as notifications have them, opens
  // its page.
  useEffect(() => {
    const on = () => {
      const at = pageAt(location.hash);
      if (at) setTab(at);
    };
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  // The tenant's branding (TN6): its accents on these pages, its logo
  // beside the WeManageIt mark and its icon on the browser tab.
  const brand = view?.brand;
  useTenantIcon(assetURL("/tenant/branding", "icon", brand));
  return (
    <div className="tenancy-shell" {...brandStyle(brand)}>
      <header className="tenancy-topbar">
        <button
          type="button"
          className="icon-button tenancy-menu"
          aria-label="Pages"
          aria-expanded={menu}
          aria-controls="tenant-navigation"
          onClick={() => setMenu(!menu)}
        >
          <Menu aria-hidden="true" />
        </button>
        <div className="tenancy-marks">
          <Brand compact />
          <TenantLogo
            src={assetURL("/tenant/branding", "logo", brand)}
            name={current.name}
          />
        </div>
        <TenantSearch
          name={current.name}
          pages={pages}
          quick={quick.pages}
          icons={icons}
          onOpen={open}
        />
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
      <div className="tenancy-body">
        <nav
          id="tenant-navigation"
          className={"tenancy-nav" + (menu ? " open" : "")}
          aria-label="Tenant pages"
          onKeyDown={(e) => e.key === "Escape" && setMenu(false)}
        >
          {favourites.length > 0 && (
            <div role="group" aria-label="Quick Access">
              <div className="tenancy-nav-head">
                <p aria-hidden="true">Quick Access</p>
                {!readOnly && (
                  <ArrangeQuick
                    pages={pages}
                    quick={favourites.map((p) => p.id)}
                    onChange={(next) => void quick.save(next)}
                  />
                )}
              </div>
              {favourites.map((p) => {
                const Icon = icons[p.id];
                return (
                  <button key={p.id} type="button" onClick={() => open(p.id)}>
                    <Icon size={18} aria-hidden="true" />
                    <span>{p.label}</span>
                  </button>
                );
              })}
            </div>
          )}
          {groups.map((g) => (
            <div key={g.label} role="group" aria-label={g.label}>
              <p aria-hidden="true">{g.label}</p>
              {g.pages.map((p) => {
                const Icon = icons[p.id];
                return (
                  <button
                    key={p.id}
                    type="button"
                    aria-current={p.id === active ? "page" : undefined}
                    onClick={() => open(p.id)}
                  >
                    <Icon size={18} aria-hidden="true" />
                    <span>{p.label}</span>
                    {p.id === "members" && view && (
                      <span className="tenancy-nav-count">
                        {view.members.toLocaleString()}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          ))}
        </nav>
        <main className="tenancy-shell-main" id="main" tabIndex={-1} ref={main}>
          {manage && <SupportRequests onOpen={() => open("policy")} />}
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
          <div className="tenancy-title">
            <h1>{ownHeading.has(active) ? current.name : title}</h1>
            {!readOnly && view && (
              <QuickStar
                page={{ id: active, label: title }}
                quick={quick.pages}
                onChange={(next) => void quick.save(next)}
              />
            )}
          </div>
          {view && (
            <TenantOnboarding
              tabs={pages.map((t) => t.id)}
              quiet={readOnly}
              onOpen={open}
            />
          )}
          <ErrorBox error={error} />
          <PageName.Provider key={visit} value={title}>
            {active === "welcome" && (
              <TenantWelcome
                current={current}
                tabs={pages.map((t) => t.id)}
                manage={manage}
                readOnly={readOnly}
                onOpen={open}
              />
            )}
            {active === "overview" && manage && (
              <GetStarted readOnly={readOnly} onOpen={open} />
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
            {active === "servers" && (
              <ServersPanel
                canWrite={operate("servers")}
                manage={manage && !readOnly}
              />
            )}
            {active === "stacks" && (
              <StacksPanel canWrite={operate("servers")} />
            )}
            {active === "secrets" && (
              <SecretsPanel manage={manage && !readOnly} />
            )}
            {active === "metrics" && <MetricsPanel tenantId={current.id} />}
            {active === "logs" && <LogsPanel />}
            {active === "web-analytics" && (
              <WebAnalytics user={user} tenant readOnly={readOnly} />
            )}
            {active === "advertising" && <ClientAds />}
            {active === "errors" && (
              <Errors user={user} tenant readOnly={!operate("errors")} />
            )}
            {active === "docs" && (
              <Suspense fallback={<p role="status">Loading Docs</p>}>
                <TenantDocs user={user} manage={manage} />
              </Suspense>
            )}
            {active === "oncall" && (
              <Suspense fallback={<p role="status">Loading On-Call</p>}>
                <TenantOnCall
                  userId={user.id}
                  manage={manage && !readOnly}
                  write={operate("oncall")}
                />
              </Suspense>
            )}
            {active === "status-page" && (
              <Suspense fallback={<p role="status">Loading the status page</p>}>
                <TenantStatusPage
                  manage={manage && !readOnly}
                  write={operate("status-page")}
                />
              </Suspense>
            )}
            {active === "knowledge" && (
              <Suspense fallback={<p role="status">Loading AI Knowledge</p>}>
                <TenantKnowledge manage={manage && !readOnly} />
              </Suspense>
            )}
            {active === "flows" && (
              <Suspense fallback={<p role="status">Loading Flows</p>}>
                <TenantFlows write={operate("flows")} />
              </Suspense>
            )}
            {active === "plugins" && (
              <Suspense fallback={<p role="status">Loading Plugins</p>}>
                <TenantPlugins />
              </Suspense>
            )}
            {active === "runbooks" && (
              <Suspense fallback={<p role="status">Loading Runbooks</p>}>
                <TenantRunbooks write={operate("runbooks")} />
              </Suspense>
            )}
            {active === "network" && (
              <Suspense fallback={<p role="status">Loading the network</p>}>
                <NetworkInventory
                  own
                  admin={false}
                  operator={operate("network")}
                />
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
            {active === "activity" && !current.support && (
              <DataPanel
                base="/tenant"
                full={current.role === "owner"}
                readOnly={readOnly}
              />
            )}
            {active === "policy" && (
              <>
                <PolicyPanel readOnly={readOnly} />
                <SupportPanel />
              </>
            )}
            {active === "roles" && <RolesPanel readOnly={readOnly} />}
            {active === "groups" && <GroupsPanel readOnly={readOnly} />}
            {active === "sign-in" && <SignInPanel readOnly={readOnly} />}
            {active === "sections" && (
              <SectionsPanel
                readOnly={readOnly}
                onSaved={() => void loadView()}
              />
            )}
            {active === "usage" && (
              <OwnUsagePanel manage={manage && !readOnly} slug={current.slug} />
            )}
            {active === "billing" && <OwnBillingPanel />}
            {active === "customers" && (
              <Suspense fallback={<p role="status">Loading Customers</p>}>
                <CustomersPanel readOnly={readOnly} />
              </Suspense>
            )}
            {active === "branding" && (
              <BrandingPanel
                readOnly={readOnly}
                onSaved={() => void loadView()}
              />
            )}
            {active === "domains" && <DomainsPanel readOnly={readOnly} />}
            {active === "email" && (
              <Suspense fallback={<p role="status">Loading Email</p>}>
                <EmailPanel readOnly={readOnly} tenant={current.name} />
              </Suspense>
            )}
            {active === "chatops" && (
              <ChatOpsPanels tenant readOnly={readOnly} />
            )}
            {active === "api-keys" && (
              <APIKeysPanel
                readOnly={readOnly}
                canChange={["owner", "admin", "operator"].includes(
                  current.role,
                )}
              />
            )}
            {active === "account" && (
              <>
                <ConnectPanel me={me} />
                <Security user={user} limited />
              </>
            )}
          </PageName.Provider>
        </main>
      </div>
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
      passwordMin: Number(f.get("password")),
      keyDays: Number(f.get("keys")),
      supportApproval: f.get("support") === "on",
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
      <PanelTitle id="policy-title">Security Policy</PanelTitle>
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
              "passwordMin",
              "keyDays",
              "supportApproval",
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
            label="Shortest password (characters)"
            hint="0 keeps the platform's 12. At most 64. Everyone signs in once more, so that theirs can be checked. Sign-ins through an identity provider are not held to it."
            keepHint
          >
            <input
              name="password"
              type="number"
              min={0}
              max={64}
              defaultValue={policy.passwordMin}
            />
          </Field>
          <Field
            label="Longest API key lifetime (days)"
            hint="0 keeps the platform's 365. Older keys stop working at once."
            keepHint
          >
            <input
              name="keys"
              type="number"
              min={0}
              max={365}
              defaultValue={policy.keyDays}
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
          <label className="check">
            <input
              type="checkbox"
              name="support"
              defaultChecked={policy.supportApproval}
            />{" "}
            Support Access Needs Our Approval
          </label>
          <p className="help-text">
            The platform&apos;s staff then wait until an Owner or Admin approves
            each visit. Support access is read-only either way.
          </p>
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
