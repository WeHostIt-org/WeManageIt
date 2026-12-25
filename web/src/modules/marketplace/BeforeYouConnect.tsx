// BeforeYouConnect is what an unconnected plugin's page says first: what to
// have ready, what the plugin adds and the access it needs, with read-only
// access first. All of it comes from the plugin's manifest.
import { Facts, Panel } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import {
  contributionLabels,
  reaches,
  relays,
  type Field,
  type Manifest,
} from "./types";

const list = (items: string[]) => (
  <ul className="plugin-before-list">
    {items.map((i) => (
      <li key={i}>{i}</li>
    ))}
  </ul>
);

/** prerequisites are what a person needs before filling in the form. */
export function prerequisites(m: Manifest) {
  const fields = m.connection.fields ?? [];
  const named = (f: Field) =>
    f.label + (f.type === "secret" ? " (kept encrypted)" : "");
  const out = fields.filter((f) => f.required).map(named);
  const hosts = reaches(m);
  if (hosts.length > 0)
    out.push(
      relays(m)
        ? "A network path to the service, from WeManageIt or through a Server's agent"
        : "A network path from WeManageIt to the service",
    );
  return out;
}

/** changing lists what the plugin's handlers may change, by their labels. */
export function changing(m: Manifest) {
  const names = Object.values(m.handlers)
    .filter((h) => h.mode === "write" || h.mode === "job")
    .map((h) => h.label ?? h.export);
  return [...new Set(names)].sort();
}

/** switches are the connection's own switches that let changes through. */
export function switches(m: Manifest) {
  const ids = new Set<string>();
  for (const h of Object.values(m.handlers))
    if (h.enabledBy) ids.add(h.enabledBy);
  for (const c of m.consoles ?? []) {
    if (c.enabledBy) ids.add(c.enabledBy);
    if (c.input?.enabledBy) ids.add(c.input.enabledBy);
  }
  for (const n of m.nodes ?? [])
    for (const o of n.operations ?? []) if (o.enabledBy) ids.add(o.enabledBy);
  return (m.connection.fields ?? [])
    .filter((f) => ids.has(f.id))
    .map((f) => f.label);
}

const some = (names: string[], most = 6) =>
  names.length > most
    ? [...names.slice(0, most), `and ${names.length - most} more`]
    : names;

export default function BeforeYouConnect({
  manifest: m,
}: {
  manifest: Manifest;
}) {
  const need = prerequisites(m),
    tabs = (m.page?.tabs ?? []).map((t) => t.label),
    outside = contributionLabels(m),
    changes = changing(m),
    off = switches(m),
    calls = m.permissions?.operations?.length ?? 0;
  return (
    <Panel title="Before You Connect" className="plugin-setup">
      <Facts
        items={[
          [
            "Have Ready",
            need.length ? list(need) : "Nothing. This plugin needs no login.",
          ],
          [
            "What It Adds",
            tabs.length + outside.length > 0
              ? list([
                  ...(tabs.length ? ["On this page: " + tabs.join(", ")] : []),
                  ...some(outside),
                ])
              : "Steps for Flows only.",
          ],
          [
            "Start Read-Only",
            changes.length === 0 ? (
              "This plugin only reads from the service. A login that can only read is enough."
            ) : (
              <>
                <p>
                  Connect with a login that can only read. Every list and chart
                  works; the service refuses changes until you give the login
                  more.
                </p>
                {off.length > 0 && (
                  <p>Leave off until you want changes: {off.join(", ")}.</p>
                )}
              </>
            ),
          ],
          [
            "For Changes",
            changes.length ? (
              <>
                <p>These actions need a login that may write:</p>
                {list(some(changes))}
              </>
            ) : undefined,
          ],
          [
            "In WeManageIt",
            calls
              ? `It may call ${calls} operation${calls === 1 ? "" : "s"} of WeManageIt as the person using it.`
              : "It has no access to WeManageIt's API.",
          ],
        ]}
      />
      <p>
        <HelpTip as="span" doc="marketplace">
          The Marketplace page of the plugin lists every host it may reach and
          everything it may do.
        </HelpTip>
      </p>
    </Panel>
  );
}
