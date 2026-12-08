import { LoadingPlaceholder } from "../../../components/Skeleton";
// Profiles (#observe/profiles?…): continuous profiles from the Pyroscope
// add-on. Pick a service, a profile type and label filters; the timeline
// shows the total over time (drag to narrow), the flame graph and Top
// Table where the time went. Diff compares two ranges (by default before
// and after a Stack's last deploy). Everything is kept in the address, so
// Copy Link reopens the same view.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Compass, Flame, GitCompare, Telescope } from "lucide-react";
import type { User } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { Empty, ErrorBox } from "../../../components/ui";
import { Panel, ResourceHeader, Status } from "../../../components/workspace";
import {
  exploreFor,
  loadDeploys,
  refFromLabels,
  type ObjectRef,
} from "../inventory";
import { useNames } from "../Related";
import type { Annotation } from "../panels/types";
import {
  absolute,
  describeRange,
  exploreHash,
  hashParams,
  UID,
  type Range,
} from "./api";
import { CopyButton, Pairs, TimePicker, Viz } from "./common";
import {
  bestType,
  liveKeys,
  loadDiff,
  loadFlame,
  loadLabels,
  loadSeries,
  loadTypes,
  loadValues,
  panelUnit,
  seriesFrames,
  useFetch,
  useProfilesStatus,
  type ProfileType,
  type SeriesResponse,
} from "../profiles/api";
import type { FlameData } from "../profiles/flame";
import ProfileViewer from "../profiles/Viewer";
import {
  defaultDiff,
  parseProfilesHash,
  profilesHash,
  selectorOf,
  type Pair,
  type ProfilesState,
} from "../profiles/state";
import { poll } from "../../../lib/poll";
import { formatDateTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

// How often a relative range refreshes, as the Observe tab does.
const refreshMs = 30_000;

const isRelative = (r: Range) => /^now/.test(r.from) && /^now/.test(r.to);

export default function Profiles(_props: { user: User }) {
  const [s, setS] = useState<ProfilesState>(() =>
    parseProfilesHash(hashParams()),
  );
  const set = (p: Partial<ProfilesState>) => setS((x) => ({ ...x, ...p }));
  const { status, error: statusError } = useProfilesStatus();
  const installed = status?.store.installed ?? false;
  const [tick, setTick] = useState(0);
  const [paused, setPaused] = useState(false);
  const pausedRef = useRef(paused);
  pausedRef.current = paused;
  const onPause = useCallback((p: boolean) => setPaused(p), []);

  // The address keeps the state; a link followed while open replaces it.
  useEffect(() => {
    const h = profilesHash(s);
    if (location.hash !== h) history.replaceState(history.state, "", h);
  }, [s]);
  useEffect(() => {
    const follow = () => {
      if (!location.hash.startsWith("#observe/profiles")) return;
      if (location.hash === profilesHash(s)) return;
      setS(parseProfilesHash(hashParams()));
    };
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  });

  // A relative range refreshes on a timer, except while the person hovers
  // or has zoomed into the flame graph.
  useEffect(() => {
    if (!isRelative(s.range) || paused) return;
    return poll(() => setTick((n) => n + 1), refreshMs);
  }, [s.range.from, s.range.to, paused]);
  // The store changing (installed, switched) reads everything again.
  useLive(liveKeys, () => !pausedRef.current && setTick((n) => n + 1));

  const metaKey = JSON.stringify([installed, s.range, s.filters, tick]);
  const types = useFetch(
    () => loadTypes(s.range),
    JSON.stringify([installed, s.range, tick]),
    installed,
  );
  const others = selectorOf("", s.filters);
  const services = useFetch(
    () => loadValues("service_name", s.range, others),
    metaKey,
    installed,
  );
  const names = useFetch(
    () => loadLabels(s.range, ""),
    JSON.stringify([installed, s.range]),
    installed,
  );
  const typeList = types.data ?? [];
  const type: ProfileType | undefined =
    typeList.find((t) => t.id === s.type) ?? bestType(typeList);
  const selector = selectorOf(s.service, s.filters);
  const ref: ObjectRef | null = useMemo(
    () => refFromLabels(Object.fromEntries(s.filters)),
    [s.filters],
  );
  const stack = ref?.stack ? ref : null;
  const serverNames = useNames();

  // Deploys mark the timelines; a Stack's last one splits the default diff.
  const deploys = useFetch<Annotation[]>(
    () => (ref ? loadDeploys([ref], s.range) : Promise.resolve([])),
    JSON.stringify([ref, s.range, tick]),
  );
  const abs = absolute(s.range);
  const sides = useMemo(() => {
    if (s.baseline && s.comparison)
      return {
        baseline: s.baseline,
        comparison: s.comparison,
        deploy: null as number | null,
        explicit: true,
      };
    const times = stack ? (deploys.data ?? []).map((a) => a.time) : [];
    return { ...defaultDiff(abs, times), explicit: false };
    // abs follows s.range; deploys by their data.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s.baseline, s.comparison, s.range.from, s.range.to, deploys.data, stack]);
  // Wait for a Stack's deploys before the default diff reads.
  const diffReady =
    s.mode === "diff" &&
    (sides.explicit || !stack || deploys.data !== null || !!deploys.error);

  const ready = installed && !!type;
  const flameKey = JSON.stringify([type?.id, selector, s.range, s.spans, tick]);
  const flame = useFetch<FlameData>(
    () =>
      loadFlame({
        profileType: type!.id,
        selector,
        from: s.range.from,
        to: s.range.to,
        spans: s.spans.length ? s.spans : undefined,
        maxNodes: 8192,
      }),
    flameKey,
    ready && s.mode === "single",
  );
  const series = useFetch<SeriesResponse>(
    () =>
      loadSeries({
        profileType: type!.id,
        selector,
        from: s.range.from,
        to: s.range.to,
      }),
    JSON.stringify([type?.id, selector, s.range, tick]),
    ready,
  );
  const diff = useFetch<FlameData>(
    () =>
      loadDiff({
        profileType: type!.id,
        baseline: { selector, ...sides.baseline },
        comparison: { selector, ...sides.comparison },
        maxNodes: 8192,
      }),
    JSON.stringify([
      type?.id,
      selector,
      sides.baseline,
      sides.comparison,
      tick,
    ]),
    ready && diffReady,
  );

  const unit = type?.unit ?? series.data?.unit ?? "";
  const frames = useMemo(
    () => seriesFrames(series.data, type?.label ?? "Total"),
    [series.data, type?.label],
  );
  const timeline = (
    title: string,
    annotations: Annotation[],
    onRange: (r: Range) => void,
  ) => (
    <Viz
      type="timeseries"
      title={title}
      frames={frames}
      range={s.range}
      height={150}
      loading={!series.data && series.loading}
      error={series.error || undefined}
      annotations={annotations}
      onRange={onRange}
      options={{ legend: { showLegend: false }, tooltip: { mode: "single" } }}
      fieldConfig={{
        defaults: {
          unit: panelUnit(unit),
          custom: { fillOpacity: 18, lineWidth: 1 },
        },
        overrides: [],
      }}
    />
  );
  const deployMarks = deploys.data ?? [];
  const sideMark = (r: Range, title: string, color: string): Annotation => ({
    id: title,
    time: Number(absolute(r).from),
    timeEnd: Number(absolute(r).to),
    title,
    text: describeRange(r),
    color,
    source: "Diff",
  });

  const exploreLink = type
    ? exploreHash({
        ds: UID.profiles,
        queries: [
          {
            refId: "A",
            datasource: { uid: UID.profiles },
            profileTypeId: type.id,
            labelSelector: selector || "{}",
            queryType: "both",
          },
        ],
        range: s.range,
      })
    : "";
  const cpu = !!type && /cpu/i.test(type.id);

  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Profiles" }]}
        title="Profiles"
        actions={
          <>
            <div
              className="button-row"
              role="group"
              aria-label="Single or Diff"
            >
              <button
                type="button"
                aria-pressed={s.mode === "single"}
                onClick={() => set({ mode: "single" })}
              >
                <Flame size={16} aria-hidden="true" /> Single
              </button>
              <button
                type="button"
                aria-pressed={s.mode === "diff"}
                onClick={() => set({ mode: "diff" })}
              >
                <GitCompare size={16} aria-hidden="true" /> Diff
              </button>
            </div>
            <TimePicker
              value={s.range}
              onChange={(r) =>
                set({ range: r, baseline: null, comparison: null })
              }
              onRefresh={() => setTick((n) => n + 1)}
              busy={flame.loading || diff.loading}
            />
            <CopyButton
              text={location.origin + location.pathname + profilesHash(s)}
              label="Copy Link"
            />
          </>
        }
      />
      <ErrorBox error={statusError} />
      {status && !installed && (
        <Empty
          title="No Profile Store"
          action={
            status.admin ? (
              <a className="button primary" href="#Marketplace">
                Open Core Add-ons
              </a>
            ) : undefined
          }
        >
          Install the Pyroscope add-on to keep profiles.
          {status.admin ? "" : " Ask an administrator to install it."}
        </Empty>
      )}
      {!status && !statusError && (
        <LoadingPlaceholder label="Reading the profile store…" kind="detail" />
      )}
      {installed && (
        <>
          <Panel title="Selection" meta={scopeText(ref, serverNames)}>
            <ProfileFilters
              s={s}
              set={set}
              types={typeList}
              type={type}
              services={services.data ?? []}
              labelNames={names.data ?? []}
            />
            <ErrorBox error={types.error || services.error} />
            {s.spans.length > 0 && (
              <p className="ox-note">
                Narrowed to {s.spans.length === 1 ? "span" : "spans"}{" "}
                <code>{s.spans.join(", ")}</code>.
                <HelpTip as="span" doc="observe">
                  {" "}
                  Spans are matched only when the application's SDK labels its
                  profiles with span IDs.
                </HelpTip>
                <button type="button" onClick={() => set({ spans: [] })}>
                  Show the Whole Range
                </button>
              </p>
            )}
            <div className="button-row">
              {exploreLink && (
                <a className="button ox-explore-link" href={exploreLink}>
                  <Telescope size={15} aria-hidden="true" /> Open in Explore
                </a>
              )}
              {cpu && ref && (
                <a
                  className="button ox-explore-link"
                  href={exploreFor(ref, "metrics", s.range)}
                >
                  <Compass size={15} aria-hidden="true" /> Open CPU Metrics in
                  Explore
                </a>
              )}
              {paused && isRelative(s.range) && (
                <Status tone="neutral">
                  Live refresh waits while you hover, zoom or choose a function
                </Status>
              )}
            </div>
          </Panel>
          {!types.data && !types.error && (
            <LoadingPlaceholder label="Reading profile types…" />
          )}
          {types.data && !typeList.length && (
            <Empty title="No Profiles Yet">
              Nothing has sent profiles in this time range.{" "}
              <HelpTip as="span" doc="observe">
                Profiles come from Profile Targets (Ingestion › Profiles), a
                Profiler on a Server, or an application's Pyroscope SDK.
              </HelpTip>
            </Empty>
          )}
          {type && s.mode === "single" && (
            <>
              <Panel
                title="Timeline"
                meta={
                  <>
                    {type.label} over {describeRange(s.range).toLowerCase()}.
                    <HelpTip as="span" doc="observe">
                      {" "}
                      Drag across it to narrow the range.
                    </HelpTip>
                  </>
                }
              >
                {timeline(`${type.label} Timeline`, deployMarks, (r) =>
                  set({ range: r }),
                )}
              </Panel>
              <Panel
                title="Flame Graph"
                meta={`${type.label}, ${selector || "all services"}`}
              >
                <ErrorBox error={flame.error} />
                {!flame.data && flame.loading && (
                  <LoadingPlaceholder label="Reading profiles…" />
                )}
                {flame.data && (
                  <ProfileViewer
                    data={flame.data}
                    title={`${type.label} profile`}
                    search={s.q}
                    onSearch={(q) => set({ q })}
                    onPause={onPause}
                  />
                )}
              </Panel>
            </>
          )}
          {type && s.mode === "diff" && (
            <>
              <div className="ox-two">
                <Panel
                  title="Baseline"
                  meta={
                    <>
                      {describeRange(sides.baseline)}.
                      <HelpTip as="span" doc="observe">
                        {" "}
                        Drag on the timeline to choose it.
                      </HelpTip>
                    </>
                  }
                >
                  {timeline(
                    "Baseline Timeline",
                    [
                      sideMark(sides.baseline, "Baseline", "blue"),
                      ...deployMarks,
                    ],
                    (r) => set({ baseline: r, comparison: sides.comparison }),
                  )}
                </Panel>
                <Panel
                  title="Comparison"
                  meta={
                    <>
                      {describeRange(sides.comparison)}.
                      <HelpTip as="span" doc="observe">
                        {" "}
                        Drag on the timeline to choose it.
                      </HelpTip>
                    </>
                  }
                >
                  {timeline(
                    "Comparison Timeline",
                    [
                      sideMark(sides.comparison, "Comparison", "orange"),
                      ...deployMarks,
                    ],
                    (r) => set({ baseline: sides.baseline, comparison: r }),
                  )}
                </Panel>
              </div>
              <Panel
                title="Diff"
                meta={
                  sides.deploy
                    ? `Before and after the last deploy, ${formatDateTime(sides.deploy)}`
                    : sides.explicit
                      ? "The ranges you chose"
                      : stack
                        ? "No deploy in this range: the first half against the second"
                        : "The first half of the range against the second"
                }
                action={
                  sides.explicit ? (
                    <button
                      type="button"
                      onClick={() => set({ baseline: null, comparison: null })}
                    >
                      Use the Default Ranges
                    </button>
                  ) : undefined
                }
              >
                <ErrorBox error={diff.error} />
                {!diff.data && (diff.loading || !diffReady) && (
                  <p role="status">Comparing profiles…</p>
                )}
                {diff.data && (
                  <ProfileViewer
                    data={diff.data}
                    title={`${type.label} diff`}
                    search={s.q}
                    onSearch={(q) => set({ q })}
                    onPause={onPause}
                  />
                )}
              </Panel>
            </>
          )}
        </>
      )}
    </div>
  );
}

function scopeText(ref: ObjectRef | null, n: ReturnType<typeof useNames>) {
  if (!ref) return "Every Server and service you may read";
  const env =
    n.environments.find((e) => e.id === ref.environment)?.name ??
    ref.environment;
  return [
    "Server " + env,
    ref.stack && "Stack " + ref.stack,
    ref.container && "Container " + ref.container,
  ]
    .filter(Boolean)
    .join(" · ");
}

// ProfileFilters picks the service, profile type and label filters. Label
// filters are edited as a draft and applied together, so typing doesn't
// query on every key.
function ProfileFilters({
  s,
  set,
  types,
  type,
  services,
  labelNames,
}: {
  s: ProfilesState;
  set: (p: Partial<ProfilesState>) => void;
  types: ProfileType[];
  type: ProfileType | undefined;
  services: string[];
  labelNames: string[];
}) {
  const [draft, setDraft] = useState<Pair[]>(s.filters);
  const applied = JSON.stringify(s.filters);
  useEffect(() => setDraft(s.filters), [applied]); // eslint-disable-line react-hooks/exhaustive-deps
  const groups = [...new Set(types.map((t) => t.group || "Profiles"))];
  const serviceList =
    s.service && !services.includes(s.service)
      ? [s.service, ...services]
      : services;
  return (
    <form
      className="ox-profile-filters"
      onSubmit={(e) => {
        e.preventDefault();
        set({ filters: draft.filter(([k, v]) => k.trim() && v !== "") });
      }}
    >
      <div className="ox-options">
        <label>
          Service
          <select
            value={s.service}
            onChange={(e) => set({ service: e.target.value })}
          >
            <option value="">All services</option>
            {serviceList.map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        </label>
        <label>
          Profile Type
          <select
            value={type?.id ?? ""}
            onChange={(e) => set({ type: e.target.value })}
            disabled={!types.length}
          >
            {!types.length && <option value="">No profile types yet</option>}
            {groups.length > 1
              ? groups.map((g) => (
                  <optgroup key={g} label={g}>
                    {types
                      .filter((t) => (t.group || "Profiles") === g)
                      .map((t) => (
                        <option key={t.id} value={t.id}>
                          {t.label}
                        </option>
                      ))}
                  </optgroup>
                ))
              : types.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.label}
                  </option>
                ))}
          </select>
        </label>
      </div>
      <Pairs
        label="Label Filters"
        value={draft}
        onChange={setDraft}
        names={labelNames.filter((n) => n !== "service_name")}
        placeholder={["label", "value"]}
      />
      {JSON.stringify(draft) !== applied && (
        <div className="button-row">
          <button type="submit" className="primary">
            Apply Filters
          </button>
          <button type="button" onClick={() => setDraft(s.filters)}>
            Discard Changes
          </button>
        </div>
      )}
    </form>
  );
}
