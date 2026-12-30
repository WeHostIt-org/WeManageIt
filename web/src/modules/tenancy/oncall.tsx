// The tenant's own incidents, on-call schedules and escalation policies
// (docs/INCIDENTS.md, "Inside a Tenant").
import { useCallback, useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { ErrorBox } from "../../components/ui";
import { Facts, Panel, Status, Tabs } from "../../components/workspace";
import { api, message, type Role } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { InTenant } from "../../lib/in-tenant";
import { useLive } from "../../lib/live";
import {
  EscalationPolicies,
  IncidentIntegrations,
  IncidentReports,
  IncidentSettings,
  IncidentsRoute,
  MyOnCall,
  OnCall,
} from "../incidents";
import { DeclareIncident, IncidentRows } from "../incidents/Incidents";
import { PagingProviders } from "../incidents/Providers";
import {
  incidentHash,
  type Incident,
  type IncidentPage,
  type Policy,
  type Schedule,
  type Shift,
} from "../incidents/model";
import { onCallTab, onCallTabs } from "./nav";

export default function TenantOnCall({
  userId,
  manage,
  write,
}: {
  userId: string;
  manage: boolean;
  write: boolean;
}) {
  const [tab, setTab] = useState(onCallTab(location.hash));
  useEffect(() => {
    const on = () => setTab(onCallTab(location.hash));
    addEventListener("hashchange", on);
    addEventListener("popstate", on);
    return () => {
      removeEventListener("hashchange", on);
      removeEventListener("popstate", on);
    };
  }, []);
  const role: Role = manage ? "admin" : write ? "operator" : "viewer";
  const tabs = onCallTabs.filter((t) => t.id !== "setup" || manage);
  const active = tabs.some((t) => t.id === tab) ? tab : "overview";
  return (
    <InTenant.Provider value={true}>
      <div className="tenancy-module tenancy-oncall">
        <Tabs
          label="On-Call"
          tabs={tabs}
          active={active}
          onChange={(id) =>
            (location.hash = onCallTabs.find((t) => t.id === id)!.hash)
          }
        >
          {active === "overview" && <Overview write={write} />}
          {active === "incidents" && <IncidentsRoute role={role} />}
          {active === "schedules" && <OnCall role={role} userId={userId} />}
          {active === "escalation" && <EscalationPolicies role={role} />}
          {active === "you" && <MyOnCall userId={userId} />}
          {active === "reports" && <IncidentReports />}
          {active === "setup" && (
            <>
              <IncidentIntegrations />
              <PagingProviders />
              <IncidentSettings />
            </>
          )}
        </Tabs>
      </div>
    </InTenant.Provider>
  );
}

const until = (s: string) =>
  formatDateTime(s, {
    weekday: "short",
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  });

/** stepWords is whom a step pages and when, counted from the start. */
export function stepWords(p: Pick<Policy, "now">) {
  let after = 0;
  return (p.now ?? []).map((s) => {
    const at = after === 0 ? "At Once" : `After ${after} Minutes`;
    after += s.delayMinutes;
    return {
      at,
      who:
        s.people
          .map((x) => x.name + (x.schedule ? ` (${x.schedule})` : ""))
          .join(", ") || "Nobody right now",
    };
  });
}

// Overview is who is on call, what is open, the coming shifts and what
// happens when nobody answers.
function Overview({ write }: { write: boolean }) {
  const [incidents, setIncidents] = useState<Incident[] | null>(null);
  const [open, setOpen] = useState(0);
  const [schedules, setSchedules] = useState<Schedule[]>([]);
  const [shifts, setShifts] = useState<Shift[]>([]);
  const [policy, setPolicy] = useState<Policy | null>(null);
  const [declaring, setDeclaring] = useState(false);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api<IncidentPage>("/incidents?state=all&limit=20")
      .then((p) => {
        setIncidents(p.items);
        setError("");
      })
      .catch((e) => setError(message(e)));
    api<IncidentPage>("/incidents?state=open&limit=100")
      .then((p) => setOpen(p.items.length))
      .catch(() => {});
    api<Schedule[]>("/oncall/schedules")
      .then((l) => {
        setSchedules(l);
        if (l[0])
          api<{ final: Shift[] }>(`/oncall/schedules/${l[0].id}/shifts`)
            .then((s) => setShifts(s.final.slice(0, 5)))
            .catch(() => {});
        else setShifts([]);
      })
      .catch(() => {});
    api<Policy[]>("/escalation-policies")
      .then(async (l) =>
        setPolicy(
          l[0] ? await api<Policy>("/escalation-policies/" + l[0].id) : null,
        ),
      )
      .catch(() => {});
  }, []);
  useEffect(load, [load]);
  useLive(["api:/incidents", "api:/oncall", "api:/escalation-policies"], load);
  const now = schedules.filter((s) => s.onCall);
  return (
    <div className="workspace-page inc-page">
      <div className="tenancy-oncall-lead">
        <p className="muted">
          Who gets paged, and what is open now. Only members of this tenant can
          be on a schedule.
        </p>
        {write && (
          <button
            type="button"
            className="primary"
            onClick={() => setDeclaring(true)}
          >
            <Plus size={16} aria-hidden="true" /> New Incident
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      <section className="panel tenancy-panel">
        <Facts
          items={[
            [
              "On call now",
              now.length ? (
                now.map((s) => (
                  <span key={s.id} className="tenancy-oncall-now">
                    <strong>{s.onCall!.name}</strong>
                    {now.length > 1 && ` · ${s.name}`}
                    {s.onCall!.until && ` until ${until(s.onCall!.until)}`}
                  </span>
                ))
              ) : (
                <Status tone={schedules.length ? "bad" : "neutral"}>
                  Nobody on call
                </Status>
              ),
            ],
            [
              "Open incidents",
              open ? (
                <Status tone="bad">{String(open)}</Status>
              ) : (
                <Status tone="good">None</Status>
              ),
            ],
          ]}
        />
      </section>
      <Panel title="Incidents" flush>
        {incidents?.length === 0 ? (
          <p className="inc-pad">No incidents yet.</p>
        ) : (
          <IncidentRows list={incidents ?? []} />
        )}
      </Panel>
      <div className="tenancy-oncall-pair">
        <Panel
          title={schedules[0]?.name ?? "Schedule"}
          meta={schedules[0]?.timezone}
          action={<a href="#On-call">All Schedules</a>}
        >
          {shifts.length ? (
            <ol className="inc-shifts">
              {shifts.map((s, n) => (
                <li key={n} className={s.userId ? "" : "inc-gap"}>
                  <span>
                    {until(s.starts)} – {until(s.ends)}
                  </span>
                  <strong>{s.userId ? s.name : "Nobody on call"}</strong>
                </li>
              ))}
            </ol>
          ) : (
            <p>A schedule says who is on call when.</p>
          )}
        </Panel>
        <Panel
          title="If Nobody Answers"
          meta={policy?.name}
          action={<a href="#Escalation%20policies">All Policies</a>}
        >
          {policy ? (
            <ol className="inc-shifts">
              {stepWords(policy).map((s) => (
                <li key={s.at}>
                  <span>{s.at}</span>
                  <strong>{s.who}</strong>
                </li>
              ))}
            </ol>
          ) : (
            <p>An escalation policy says whom to page, and whom next.</p>
          )}
        </Panel>
      </div>
      {declaring && (
        <DeclareIncident
          onClose={() => setDeclaring(false)}
          onSaved={(i) => (location.hash = incidentHash(i.number))}
        />
      )}
    </div>
  );
}
