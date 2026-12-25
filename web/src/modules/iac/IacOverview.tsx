import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { message } from "../../lib/api";
import { poll } from "../../lib/poll";
import { ErrorBox, SectionTitle } from "../../components/ui";
import { MetricStrip } from "../../components/workspace";
import { loadOverview, type Overview } from "./api";
import { RunTable } from "./RunTable";
import SetupChecklist, {
  NotSetUp,
  NothingFound,
} from "../../components/SetupChecklist";
import { iacSteps } from "../../lib/setupsteps";
import "./iac.css";

/** IacOverview counts projects, environments and runs, and lists the
 * newest runs of the projects the person may see. */
export default function IacOverview() {
  const [data, setData] = useState<Overview | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setData(await loadOverview());
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    return poll(load, 15000);
  }, []);
  const steps = data
    ? iacSteps({ ...data, runs: (data.recent ?? []).length })
    : null;
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow="INFRASTRUCTURE AS CODE"
        title="IaC Overview"
        description="Plans of your infrastructure repositories, run in disposable containers on your runners. Plans never change infrastructure."
        action={
          <button onClick={() => void load()}>
            <RefreshCw size={16} />
            Refresh
          </button>
        }
      />
      <ErrorBox error={error} />
      {steps && data && data.projects > 0 && (
        <SetupChecklist id="iac" steps={steps} hideWhenDone />
      )}
      {data && data.projects > 0 && (
        <MetricStrip
          label="Infrastructure as code"
          items={[
            { label: "Projects", value: String(data.projects) },
            { label: "Environments", value: String(data.environments) },
            { label: "Running", value: String(data.running) },
            {
              label: "With Changes",
              value: String(data.changes),
              detail: "Newest plan per environment",
            },
            {
              label: "Failed",
              value: String(data.failed24h),
              detail: "Last 24 hours",
            },
          ]}
        />
      )}
      {steps && data?.projects === 0 && (
        <NotSetUp title="No Projects Yet" steps={steps}>
          A project plans the configuration in a folder of a Git repository.
        </NotSetUp>
      )}
      {data && data.projects > 0 && (
        <div className="iac-section">
          <header>
            <h3>Recent Runs</h3>
            <a className="button" href="#IaC%20runs">
              All Runs
            </a>
          </header>
          {(data.recent ?? []).length === 0 && data.environments > 0 ? (
            <NothingFound
              title="No Runs Yet"
              go="#IaC%20projects"
              goLabel="Open Projects"
            >
              Projects and environments are ready. Nobody has run a plan.
            </NothingFound>
          ) : (
            <RunTable
              runs={data.recent ?? []}
              empty="Plans appear here once a project's environment runs one."
            />
          )}
        </div>
      )}
      {!data && !error && <p className="muted">Loading…</p>}
    </section>
  );
}
