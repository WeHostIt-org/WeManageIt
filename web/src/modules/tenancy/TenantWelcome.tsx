// A tenant's Welcome tab (docs/ONBOARDING.md, "In a Tenant"): the tenant's
// own message and links, what the member's role can do in the parts of the
// tenant they see, the tenant's tour, and for its Owners and Admins the
// settings. Nothing of the platform's onboarding shows here.
import { useEffect, useRef, useState } from "react";
import { ArrowRight } from "lucide-react";
import { AdministratorNote, Footnote } from "../onboarding/Welcome";
import {
  changeOnboarding,
  clearOnboarding,
  loadOnboarding,
  openTourEvent,
  saveTour,
  startTour,
  useOnboarding,
} from "../onboarding/model";
import TourPlayer from "../onboarding/Tour";
import { tourLanguage } from "../onboarding/languages";
import { tenantTour, translated, type Tour } from "../onboarding/tours";
import { OnboardingSettingsCard } from "../settings/Onboarding";
import { roleLabel, type TenantAccess } from "./types";

type Card = {
  tab: string;
  title: string;
  text: string;
  roles?: readonly string[];
};
const managers = ["owner", "admin"];
const cards: Card[] = [
  {
    tab: "servers",
    title: "Servers",
    text: "See the containers on this tenant's servers.",
  },
  {
    tab: "stacks",
    title: "Stacks",
    text: "Run your applications from a Compose file.",
    roles: [...managers, "operator"],
  },
  { tab: "logs", title: "Logs", text: "Read what your containers write." },
  {
    tab: "invitations",
    title: "Invite Your Team",
    text: "Give each person their own account and role.",
    roles: managers,
  },
  {
    tab: "branding",
    title: "Branding",
    text: "Add your logo and colors.",
    roles: managers,
  },
  {
    tab: "account",
    title: "Your Account",
    text: "Set your password and two-factor sign-in.",
  },
];

/** The cards for a role, of the tabs this person has. */
export const tenantCards = (role: string, tabs: readonly string[]) =>
  cards.filter(
    (c) => tabs.includes(c.tab) && (!c.roles || c.roles.includes(role)),
  );

export default function TenantWelcome({
  current,
  tabs,
  manage,
  readOnly,
  onOpen,
}: {
  current: TenantAccess;
  tabs: readonly string[];
  manage: boolean;
  readOnly: boolean;
  onOpen: (tab: string) => void;
}) {
  const s = useOnboarding();
  const seen = !s?.showWelcome;
  useEffect(() => {
    if (!seen && !readOnly)
      void changeOnboarding({ welcomeSeen: true }).catch(() => {});
  }, [seen, readOnly]);
  return (
    <>
      <section
        className="panel tenancy-panel ob-hero"
        aria-labelledby="tenant-welcome"
      >
        <h2 id="tenant-welcome">Welcome to {current.name}</h2>
        {!current.support && (
          <p>Your role here is {roleLabel(current.role, current.roleName)}.</p>
        )}
        <div className="ob-actions">
          <button type="button" className="primary" onClick={() => startTour()}>
            Take the Tour
          </button>
          <button type="button" onClick={() => onOpen("overview")}>
            Go to Overview
          </button>
        </div>
      </section>
      <AdministratorNote />
      <section aria-labelledby="tenant-start">
        <h2 id="tenant-start">Where to Start</h2>
        <ul className="ob-cards">
          {tenantCards(current.role, tabs).map((c) => (
            <li key={c.tab}>
              <button type="button" onClick={() => onOpen(c.tab)}>
                <strong>{c.title}</strong>
                <span>{c.text}</span>
                <ArrowRight size={16} aria-hidden="true" />
              </button>
            </li>
          ))}
        </ul>
      </section>
      {manage && (
        <OnboardingSettingsCard
          base="/tenant/onboarding-settings"
          reset="/tenant/onboarding-reset"
          people=""
          tenant
          readOnly={readOnly}
        />
      )}
      <Footnote />
    </>
  );
}

/** TenantOnboarding loads the member's state in this tenant, opens the
 * Welcome tab at their first visit and plays the tenant's tour. */
export function TenantOnboarding({
  tabs,
  quiet,
  onOpen,
}: {
  tabs: readonly string[];
  /** Support access and a suspended tenant: nothing opens by itself. */
  quiet: boolean;
  onOpen: (tab: string) => void;
}) {
  const s = useOnboarding();
  const [playing, setPlaying] = useState<Tour | null>(null);
  const latest = useRef(tabs);
  latest.current = tabs;
  const opened = useRef(false);
  useEffect(() => {
    void loadOnboarding("/tenant/my-onboarding").catch(() => {});
    let live = true;
    const play = async () => {
      const language = await tourLanguage();
      if (live) setPlaying(translated(tenantTour(latest.current), language));
    };
    window.addEventListener(openTourEvent, play);
    return () => {
      live = false;
      window.removeEventListener(openTourEvent, play);
      clearOnboarding();
    };
  }, []);
  useEffect(() => {
    if (!s || opened.current) return;
    opened.current = true;
    if (quiet) return;
    if (s.showWelcome) {
      // A link into the tenant, such as a chat confirmation, goes first.
      if (!location.hash || location.hash.startsWith("#Welcome"))
        onOpen("welcome");
    } else if (s.requireTour && s.tours.core?.outcome !== "completed")
      startTour();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s, quiet]);
  if (!playing) return null;
  return (
    <TourPlayer
      tour={playing}
      steps={playing.steps}
      onOpen={() => {}}
      onEnd={(how) => {
        setPlaying(null);
        if (!quiet) void saveTour("core", playing.version, how).catch(() => {});
      }}
    />
  );
}
