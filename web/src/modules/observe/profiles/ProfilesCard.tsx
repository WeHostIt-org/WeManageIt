import { LoadingPlaceholder } from "../../../components/Skeleton";
// The Profiles card on a Server's, Stack's or container's Observe tab: the
// five functions using the most CPU over the range, with Open in Profiles;
// a Stack adds Compare With Last Deploy. On a Server without a Profiler an
// administrator may install one here. Nothing shows while no profile store
// is in use.
import { useMemo, useState } from "react";
import { Flame, GitCompare } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { ErrorBox } from "../../../components/ui";
import { Panel, Status } from "../../../components/workspace";
import { absolute, type Range } from "../pages/api";
import type { ObjectRef } from "../inventory";
import {
  bestType,
  loadFlame,
  loadTypes,
  useFetch,
  useProfilesStatus,
} from "./api";
import { formatProfileValue, layout, shareText, topFunctions } from "./flame";
import { objectFilters, profilesHash, selectorOf } from "./state";
import { HelpTip } from "../../../components/HelpTip";

const day = 86_400_000;

export default function ProfilesCard({
  object,
  kind,
  name,
  range,
  tick,
}: {
  object: ObjectRef;
  kind: "Server" | "Stack" | "Container";
  name: string;
  range: Range;
  tick: number;
}) {
  const { status, reload } = useProfilesStatus();
  // Installing a Profiler changes the add-ons, not the store.
  useLive(["api:/addons*"], reload);
  const installed = status?.store.installed ?? false;
  const filters = objectFilters(object);
  const selector = selectorOf("", filters);
  const types = useFetch(
    () => loadTypes(range),
    JSON.stringify([installed, range]),
    installed,
  );
  const cpu = bestType(types.data ?? []);
  const flame = useFetch(
    () =>
      loadFlame({
        profileType: cpu!.id,
        selector,
        from: range.from,
        to: range.to,
        maxNodes: 2048,
      }),
    JSON.stringify([cpu?.id, selector, range, tick]),
    installed && !!cpu,
  );
  const top = useMemo(() => {
    if (!flame.data) return null;
    const l = layout(flame.data);
    return {
      rows: topFunctions(l)
        .sort((a, b) => b.self - a.self)
        .slice(0, 5),
      total: l.total,
      unit: l.unit,
    };
  }, [flame.data]);
  const [installing, setInstalling] = useState(false);
  const [error, setError] = useState("");
  if (!status || !installed) return null;
  const profiler = (status.profilers ?? []).find(
    (p) => p.serverId === object.environment,
  );
  // A diff link looks back at least a day, for a deploy to compare around.
  const { from, to } = absolute(range);
  const diffRange = to - from >= day ? range : { from: "now-24h", to: "now" };
  const install = () => {
    setInstalling(true);
    setError("");
    api("/addons/alloy-profiler/install", "POST", {
      environmentId: object.environment,
      name: "wmi-profiler",
      values: {},
    })
      .then(() => reload())
      .catch((e) => setError(message(e)))
      .finally(() => setInstalling(false));
  };
  return (
    <Panel
      title="Profiles"
      meta={`Functions using the most CPU in this ${kind}`}
      action={
        <span className="button-row">
          <a
            className="button ox-explore-link"
            href={profilesHash({ filters, range, type: cpu?.id })}
            aria-label={`Open ${name} in Profiles`}
          >
            <Flame size={15} aria-hidden="true" /> Open in Profiles
          </a>
          {kind === "Stack" && (
            <a
              className="button ox-explore-link"
              href={profilesHash({
                filters,
                range: diffRange,
                type: cpu?.id,
                mode: "diff",
              })}
            >
              <GitCompare size={15} aria-hidden="true" /> Compare With Last
              Deploy
            </a>
          )}
        </span>
      }
    >
      <ErrorBox error={error || types.error || flame.error} />
      {top && top.rows.length > 0 ? (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label={`Top functions by CPU in ${name}`}
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Function</th>
                <th scope="col" className="num">
                  Self
                </th>
                <th scope="col" className="num">
                  Share
                </th>
              </tr>
            </thead>
            <tbody>
              {top.rows.map((r) => (
                <tr key={r.label}>
                  <th scope="row" className="ox-fn" title={r.label}>
                    {r.label}
                  </th>
                  <td className="num">
                    {formatProfileValue(r.self, top.unit)}
                  </td>
                  <td className="num">{shareText(r.self, top.total)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : types.data && (!cpu || flame.data) ? (
        <p className="muted">
          No CPU profiles for this {kind} in this time range.
          {!profiler && (
            <HelpTip as="span" doc="observe">
              {kind === "Server"
                ? " A Profiler on this Server records whole-host CPU profiles."
                : " Its Server has no Profiler; containers can still send profiles through Profile Targets or an SDK."}
            </HelpTip>
          )}
        </p>
      ) : (
        <LoadingPlaceholder label="Reading profiles…" />
      )}
      {kind === "Server" && !profiler && status.admin && (
        <div className="button-row">
          <button type="button" onClick={install} disabled={installing}>
            <Flame size={16} aria-hidden="true" />{" "}
            {installing ? "Installing…" : "Profile This Server"}
          </button>
          <span className="muted ox-small">
            Installs the Profiler add-on here: a privileged Alloy that records
            CPU profiles of every process.
            <HelpTip as="span" doc="observe">
              {" "}
              You'll be asked to confirm it's you.
            </HelpTip>
          </span>
        </div>
      )}
      {profiler &&
        kind === "Server" &&
        profiler.status &&
        !/running/i.test(profiler.status) && (
          <p>
            <Status tone="neutral">Profiler: {profiler.status}</Status>
          </p>
        )}
    </Panel>
  );
}
