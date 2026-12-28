// The welcome page of someone who was invited: what their role can do, where
// to start and how to ask for more. It never names a page they cannot open.
import { ArrowRight, CheckCircle2 } from "lucide-react";
import { useEdition } from "../../lib/edition";
import { pageHash } from "../../lib/workspaces";
import { SetupChecklist } from "./Checklist";
import { roleCards } from "./items";
import { startTour, useOnboarding } from "./model";
import {
  AdministratorNote,
  BringBack,
  FindAgain,
  Footnote,
  Goals,
  Preferences,
  roleNames,
  WelcomeBar,
  type WelcomeProps,
} from "./Welcome";

export default function Invited({
  user,
  shown,
  onHome,
  onAddServer: _,
}: WelcomeProps) {
  const s = useOnboarding();
  const edition = useEdition();
  const role = roleNames[user.role] ?? user.role;
  const hidden = (card: string) => !!s?.hiddenCards.includes(card);
  return (
    <div className="ob-page">
      <WelcomeBar user={user} onHome={onHome} />
      <div className="ob-columns">
        <div className="ob-main">
          <section className="panel ob-hero" aria-labelledby="ob-title">
            <h1 id="ob-title">Welcome, {user.displayName || user.username}</h1>
            <p>
              You were invited to this {edition.product} server as{" "}
              {/^[AO]/.test(role) ? "an" : "a"} {role}. {edition.product} is
              where your team sees and runs its servers, containers, backups and
              monitors. This page shows what your role can do and where to
              start.
            </p>
            <div className="ob-actions">
              <button
                type="button"
                className="primary"
                onClick={() => startTour()}
              >
                Take the 2-Minute Tour
              </button>
              <button type="button" onClick={onHome}>
                Go to Overview
              </button>
            </div>
          </section>
          <section aria-labelledby="ob-role">
            <h2 id="ob-role">What Your Role Can Do</h2>
            <p>
              Based on the {role} role and the groups you are in. Pages you
              cannot use are not shown to you.
            </p>
            <ul className="ob-cards">
              {roleCards(user.role, shown).map((c) => (
                <li key={c.title}>
                  <a className="ob-card" href={c.href ?? pageHash(c.page!)}>
                    <strong>{c.title}</strong>
                    <span>{c.text}</span>
                    <span className="ob-card-link">
                      {c.link} <ArrowRight size={14} aria-hidden="true" />
                    </span>
                  </a>
                </li>
              ))}
            </ul>
          </section>
          {!hidden("goals") && <Goals />}
          {!hidden("preferences") && <Preferences />}
        </div>
        <div className="ob-side">
          <AdministratorNote side />
          <p className="ob-ready">
            <CheckCircle2 size={18} aria-hidden="true" />
            Your account is ready.
          </p>
          <SetupChecklist shown={shown} />
          {s?.checklist.dismissed && <BringBack />}
          {!hidden("find-again") && <FindAgain />}
          <Footnote />
        </div>
      </div>
    </div>
  );
}
