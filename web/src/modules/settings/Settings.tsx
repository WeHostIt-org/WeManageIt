// Settings: a bar of categories across the top (lib/settings-catalog.ts),
// each with its own link, #settings/<category>, and its cards below. The
// filter finds a setting in any category; leaving a category with unsaved
// changes asks first; cards follow changes other administrators make.
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import ReadingPreferences from "../../components/ReadingPreferences";
import { SettingScope } from "../../components/SettingsSection";
import { type Settings as General, type User } from "../../lib/api";
import { SectionTitle } from "../../components/ui";
import { EditionAbout } from "../../components/Edition";
import { settingsViewer, useEdition } from "../../lib/edition";
import { setLeaveGuard, leave } from "../../lib/leave-guard";
import { recordVisit } from "../../lib/recent";
import {
  parseSettingsHash,
  resolveSettingsRoute,
  scopeOf,
  settingsHash,
  visibleCategories,
  type SettingsMatch,
} from "../../lib/settings-catalog";
import { DateTimeDefaults, DateTimePreferences } from "./DateTime";
import { SectionsPreferences } from "./Sections";
import { SwitcherPreference } from "./Switcher";
import { MailServer } from "./MailServer";
import { OnboardingPreferences, OnboardingSettingsCard } from "./Onboarding";
import { Versions } from "./Versions";
import { Telemetry } from "./Telemetry";
import { OpenTelemetry } from "./OpenTelemetry";
import { Metrics } from "./Metrics";
import { InstanceWorkspaces } from "./InstanceWorkspaces";
import { InstanceConfig } from "./InstanceConfig";
import { HTTPS } from "./HTTPS";
import { AgentTrust } from "./AgentTrust";
import { DockerRestriction } from "./DockerRestriction";
import { AgentCertificates } from "./AgentCertificates";
import { Encryption } from "./Encryption";
import { Replicas } from "./Replicas";
import { SampleData } from "./SampleData";
import { Supporter } from "./Supporter";
import { StarterKits } from "./StarterKits";
import { Performance } from "./Performance";
import { FlowBinaryData, FlowPrivateHosts } from "./FlowSettings";
import DashboardSharing from "./DashboardSharing";
import { AuditForwarding, AuditRetention } from "./Audit";
import { TeleportSettings } from "../teleport/TeleportSettings";
import { SearchSettings } from "../search/SearchSettings";
import { SearchDetailSettings } from "../search/detail";
import Security from "../auth/Security";
import {
  AccessBoundaries,
  ContainerAccess,
  People,
  Workspace,
  YourPassword,
} from "./Cards";
import {
  DirtyCards,
  DiscardPrompt,
  Elsewhere,
  SettingsBar,
  cardTitle,
  elsewhereHash,
} from "./shell";

// Cards that take the grid's full width: tables and long forms.
const wide = new Set([
  "sections",
  "reading",
  "sign-in",
  "people",
  "https",
  "agent-trust",
  "docker-restriction",
  "agent-certificates",
  "teleport",
  "audit-forwarding",
  "workspaces",
  "versions",
  "replicas",
  "performance",
  "search",
  "mail",
  "telemetry",
]);

type Prompt = { names: string[]; proceed: () => void; stay: () => void };

export default function Settings({
  settings,
  onSaved,
  user,
  link,
  onNavigate,
  onOpenPage,
}: {
  settings: General;
  onSaved: (s: General) => void;
  user: User;
  /** The location hash Settings shows, #settings/<category>?card=…. */
  link: string;
  /** onNavigate moves to another Settings link once Settings has asked
   * about unsaved changes; replace corrects the address in place. */
  onNavigate: (hash: string, replace?: boolean) => void;
  /** onOpenPage opens another page by its link. */
  onOpenPage: (hash: string) => void;
}) {
  const admin = user.role === "admin";
  const viewer = settingsViewer(useEdition(), admin);
  const categories = visibleCategories(viewer);
  const asked = parseSettingsHash(link);
  const route = resolveSettingsRoute(asked, viewer);
  const category = categories.find((c) => c.slug === route.category)!;
  const [denied, setDenied] = useState(false),
    [dirty, setDirty] = useState<Record<string, boolean>>({}),
    [prompt, setPrompt] = useState<Prompt | null>(null);
  const names = Object.keys(dirty)
    .filter((k) => dirty[k])
    .map(cardTitle);
  const namesNow = useRef(names);
  namesNow.current = names;
  const report = useCallback(
    (card: string, d: boolean) =>
      setDirty((m) => (!!m[card] === d ? m : { ...m, [card]: d })),
    [],
  );

  // #settings alone, an unknown category or one this person cannot see
  // opens their default category, correcting the address in place.
  useEffect(() => {
    if (asked.category === route.category && asked.card === route.card) return;
    setDenied(route.denied);
    onNavigate(settingsHash(route.category, route.card), true);
  }, [link]);

  // Leaving with unsaved changes asks first, here and from the rest of the
  // app (lib/leave-guard). Discarding forgets them before going, so the
  // navigation it runs is not asked about again.
  useEffect(
    () =>
      setLeaveGuard({
        dirty: () => namesNow.current,
        ask: (names, proceed, stay) => setPrompt({ names, proceed, stay }),
      }),
    [],
  );
  useEffect(() => {
    if (!names.length) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  }, [names.length > 0]);

  // Each category is a visit of its own, for Recent.
  useEffect(() => {
    recordVisit(user.id, {
      hash: "settings/" + category.slug,
      title: category.title,
      kind: "Settings",
    });
  }, [user.id, category.slug]);

  // A card in the link is brought into view, focused and marked briefly;
  // a category alone starts at the top.
  const shown = useRef("");
  useEffect(() => {
    const key = route.category + "/" + (route.card ?? "");
    if (shown.current === key) return;
    const first = shown.current === "";
    shown.current = key;
    if (!route.card) {
      if (!first) window.scrollTo(0, 0);
      return;
    }
    const el = document.getElementById("settings-card-" + route.card);
    if (!el) return;
    el.scrollIntoView({ block: "start" });
    el.focus({ preventScroll: true });
    el.classList.add("settings-flash");
    const t = setTimeout(() => el.classList.remove("settings-flash"), 1600);
    return () => clearTimeout(t);
  }, [route.category, route.card]);

  function go(slug: string, card?: string) {
    const hash = settingsHash(slug, card);
    if (slug === route.category) onNavigate(hash);
    else
      leave(() => {
        setDenied(false);
        onNavigate(hash);
      });
  }
  function match(m: SettingsMatch) {
    if (m.kind === "card") go(m.category, m.card);
    else onOpenPage(elsewhereHash(m));
  }

  const general = { settings, onSaved };
  const cards: Record<string, ReactNode> = {
    workspace: <Workspace {...general} />,
    workspaces: <InstanceWorkspaces />,
    config: <InstanceConfig />,
    reading: <ReadingPreferences />,
    datetime: <DateTimePreferences />,
    sections: <SectionsPreferences />,
    switcher: <SwitcherPreference />,
    onboarding: <OnboardingSettingsCard />,
    "my-onboarding": <OnboardingPreferences />,
    "datetime-defaults": <DateTimeDefaults />,
    password: <YourPassword />,
    "sign-in": <Security user={user} />,
    people: <People user={user} />,
    containers: <ContainerAccess {...general} />,
    boundaries: <AccessBoundaries admin={admin} />,
    https: <HTTPS />,
    "agent-trust": <AgentTrust />,
    "docker-restriction": <DockerRestriction />,
    "agent-certificates": <AgentCertificates />,
    teleport: <TeleportSettings />,
    encryption: <Encryption />,
    "audit-retention": <AuditRetention />,
    "audit-forwarding": <AuditForwarding />,
    mail: <MailServer />,
    "flow-binary": <FlowBinaryData />,
    "flow-hosts": <FlowPrivateHosts />,
    "dashboard-sharing": <DashboardSharing />,
    opentelemetry: <OpenTelemetry />,
    metrics: <Metrics />,
    telemetry: <Telemetry />,
    "starter-kits": <StarterKits />,
    "sample-data": <SampleData />,
    supporter: <Supporter />,
    search: <SearchSettings />,
    "search-results": <SearchDetailSettings />,
    versions: <Versions />,
    replicas: <Replicas />,
    performance: <Performance />,
    about: <EditionAbout />,
  };

  return (
    <>
      <SectionTitle
        eyebrow="MAKE IT YOURS"
        title="Settings"
        description="Your workspace, your people, and the boundaries that keep it all in order."
      />
      <SettingsBar
        categories={categories}
        active={category.slug}
        dirty={names.length > 0}
        viewer={viewer}
        onCategory={(slug) => go(slug)}
        onMatch={match}
      />
      <div
        className="settings-category"
        role="tabpanel"
        id="settings-panel"
        aria-labelledby={"settings-tab-" + category.slug}
      >
        {denied && (
          <div className="notice" role="status">
            That settings page isn&rsquo;t available to you.
          </div>
        )}
        <p className="settings-intro muted">{category.intro}</p>
        <DirtyCards.Provider value={report}>
          {/* Keyed by category, so a category's cards start afresh. */}
          <div className="settings-grid" key={category.slug}>
            {category.cards.map((c) => (
              <div
                key={c.id}
                id={"settings-card-" + c.id}
                className={
                  "settings-card" + (wide.has(c.id) ? " settings-wide" : "")
                }
                tabIndex={-1}
              >
                {c.id !== "about" && (
                  <SettingScope scope={scopeOf(c.id)} changed={!!dirty[c.id]} />
                )}
                {cards[c.id]}
              </div>
            ))}
            {category.elsewhere.length > 0 && (
              <div className="settings-card settings-wide">
                <Elsewhere items={category.elsewhere} onOpen={onOpenPage} />
              </div>
            )}
          </div>
        </DirtyCards.Provider>
      </div>
      {prompt && (
        <DiscardPrompt
          names={prompt.names}
          onStay={() => {
            const stay = prompt.stay;
            setPrompt(null);
            stay();
          }}
          onDiscard={() => {
            const proceed = prompt.proceed;
            namesNow.current = [];
            setDirty({});
            setPrompt(null);
            proceed();
          }}
        />
      )}
    </>
  );
}
