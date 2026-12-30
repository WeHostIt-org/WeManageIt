import { useDeferredValue, useState } from "react";
import { HelpTip } from "../../components/HelpTip";
import { knownCount, ListState, ReadStatus } from "../../components/ListState";
import ActionGroup from "../../components/ActionGroup";
import {
  Badge,
  Empty,
  ErrorBox,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Tabs } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import LicencesPanel from "./LicencesPanel";
import {
  baseState,
  builtFrom,
  day,
  formats,
  searchPath,
  shortName,
  signature,
  signerText,
  type Component,
  type Image,
  type Overview,
} from "./model";
import RulesPanel from "./RulesPanel";
import SettingsPanel from "./SettingsPanel";
import StartsPanel from "./StartsPanel";
import VexPanel from "./VexPanel";

type TabId =
  "images" | "components" | "rules" | "licences" | "vex" | "settings";

// SupplyChain answers where images come from and what is in them: who
// signed them, what they are built on, which licences they bring, and which
// of their vulnerabilities do not matter.
export default function SupplyChain({
  admin,
  operator,
}: {
  admin: boolean;
  operator: boolean;
}) {
  const [tab, setTab] = useState<TabId>("images");
  const overview = useList<Overview>("/supply-chain", { isEmpty: () => false });
  const o = overview.data;
  const reload = () => void overview.retry();
  return (
    <>
      <SectionTitle
        helpDoc="supplychain"
        eyebrow="KNOW YOUR IMAGES"
        title="Supply Chain"
        description="Where your images come from, what is in them, and what may be deployed."
      />
      <ReadStatus read={overview} />
      <section className="update-summary" aria-label="Supply chain summary">
        <div>
          <span>Signed images</span>
          <strong>
            {o ? `${o.verified} of ${o.images}` : knownCount(overview, 0)}
          </strong>
          <small>
            {o
              ? `${o.unsigned} unsigned, ${o.unverified} not trusted, ${o.images - o.verified - o.unsigned - o.unverified} not checked`
              : " "}
          </small>
        </div>
        <div>
          <span>With a component list</span>
          <strong>
            {o ? `${o.withSbom} of ${o.images}` : knownCount(overview, 0)}
          </strong>
          <small>From scans and build pipelines</small>
        </div>
        <div>
          <span>Old base images</span>
          <strong>{knownCount(overview, o?.bases)}</strong>
          <small>A newer build exists, or updates ended</small>
        </div>
        <div>
          <span>Denied licences</span>
          <strong>{knownCount(overview, o?.denied)}</strong>
          <small>{o ? `${o.unlisted} on neither list` : " "}</small>
        </div>
      </section>
      <Tabs
        label="Supply chain"
        active={tab}
        onChange={(t) => setTab(t as TabId)}
        tabs={[
          { id: "images", label: "Images" },
          { id: "components", label: "Components" },
          { id: "rules", label: "Rules" },
          { id: "licences", label: "Licences" },
          { id: "vex", label: "VEX" },
          ...(admin ? [{ id: "settings", label: "Settings" }] : []),
        ]}
      >
        {tab === "images" && (
          <Images operator={operator} onChecked={reload} trusts={!!o?.roots} />
        )}
        {tab === "components" && <Components />}
        {tab === "rules" && (
          <>
            <RulesPanel admin={admin} onChanged={reload} />
            <StartsPanel admin={admin} />
          </>
        )}
        {tab === "licences" && (
          <LicencesPanel admin={admin} onChanged={reload} />
        )}
        {tab === "vex" && <VexPanel admin={admin} onChanged={reload} />}
        {tab === "settings" && admin && (
          <SettingsPanel read={overview} onSaved={reload} />
        )}
      </Tabs>
    </>
  );
}

const views: [string, string, (i: Image) => boolean][] = [
  ["", "All Images", () => true],
  ["signed", "Signed", (i) => i.check?.state === "verified"],
  [
    "unsigned",
    "Unsigned or Not Trusted",
    (i) => i.check?.state === "unsigned" || i.check?.state === "unverified",
  ],
  ["unchecked", "Not Checked", (i) => !i.check],
  ["base", "Old Base", (i) => i.base.outdated || i.base.retired],
  ["list", "No Component List", (i) => !i.sbomId && !i.documents.length],
];

function Images({
  operator,
  trusts,
  onChecked,
}: {
  operator: boolean;
  trusts: boolean;
  onChecked: () => void;
}) {
  const read = useList<Image[]>("/supply-chain/images");
  const [q, setQ] = useState(""),
    [view, setView] = useState(""),
    [open, setOpen] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const key = (i: Image) =>
    i.reference + "@" + i.digest + (i.digest ? "" : i.servers[0] + i.sbomId);
  const match = views.find(([v]) => v === view)![2];
  const list = read.data?.filter(
    (i) =>
      match(i) &&
      `${i.reference} ${i.servers.join(" ")} ${i.uses.join(" ")}`
        .toLowerCase()
        .includes(q.trim().toLowerCase()),
  );
  const shown = read.data?.find((i) => key(i) === open);
  async function check(i: Image) {
    setBusy(true);
    setError("");
    try {
      await api("/supply-chain/images/check", "POST", {
        reference: i.reference,
        digest: i.digest,
      });
      void read.retry();
      onChecked();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {shown && <Details image={shown} onClose={() => setOpen("")} />}
      <div className="toolbar">
        <input
          type="search"
          className="search"
          aria-label="Search images"
          placeholder="Search images"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
        <select
          aria-label="Show images"
          value={view}
          onChange={(e) => setView(e.target.value)}
        >
          {views.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
      </div>
      {!trusts && !!read.data?.length && (
        <p className="notice" role="note">
          Signatures are checked once you trust a key or an authority under
          Rules.
        </p>
      )}
      <ListState
        read={read}
        loading="Loading images"
        empty={
          <Empty title="No Images Yet">
            Images show here within 15 minutes of running on a Server.
          </Empty>
        }
      >
        {list?.length ? (
          <TableWrap>
            <table aria-label="Images">
              <thead>
                <tr>
                  <th>Image</th>
                  <th>Runs On</th>
                  <th>Signature</th>
                  <th>Base</th>
                  <th>Component List</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {list.map((i) => {
                  const s = signature(i),
                    b = baseState(i.base);
                  return (
                    <tr key={key(i)}>
                      <td>
                        <strong className="mono">
                          {shortName(i.reference)}
                        </strong>
                        {i.digest && (
                          <small className="mono">
                            {i.digest.slice(0, 19)}
                          </small>
                        )}
                      </td>
                      <td>
                        {i.servers.join(", ")}
                        <small>{i.uses.slice(0, 3).join(", ")}</small>
                      </td>
                      <td>
                        <Badge tone={s.tone}>{s.label}</Badge>
                        {s.detail && <small>{s.detail}</small>}
                      </td>
                      <td>
                        {b ? (
                          <Badge tone={b.tone}>{b.label}</Badge>
                        ) : (
                          "Not named"
                        )}
                        {(i.base.name || i.base.system) && (
                          <small className="mono">
                            {shortName(i.base.name) || i.base.system}
                          </small>
                        )}
                        {i.base.proposal && (
                          <small>
                            <a href="#Update%20proposals">{i.base.proposal}</a>
                          </small>
                        )}
                      </td>
                      <td>
                        {i.sbomId || i.documents.length ? (
                          [
                            i.sbomId && "Scan",
                            i.documents.length > 0 && "Pipeline",
                          ]
                            .filter(Boolean)
                            .join(" and ")
                        ) : (
                          <Badge>None</Badge>
                        )}
                      </td>
                      <td>
                        <ActionGroup
                          target={shortName(i.reference)}
                          main={[
                            {
                              label: "Details",
                              onSelect: () => setOpen(key(i)),
                            },
                          ]}
                          more={
                            operator
                              ? [
                                  {
                                    label: "Check Signatures",
                                    disabled: busy || !i.digest,
                                    reason: i.digest
                                      ? undefined
                                      : "It was not pulled from a registry.",
                                    onSelect: () => void check(i),
                                  },
                                ]
                              : []
                          }
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        ) : (
          <Empty
            title="No Images Match"
            action={
              <button
                type="button"
                onClick={() => {
                  setQ("");
                  setView("");
                }}
              >
                Clear Filters
              </button>
            }
          >
            No image fits these filters.
          </Empty>
        )}
      </ListState>
    </>
  );
}

function Details({ image, onClose }: { image: Image; onClose: () => void }) {
  const c = image.check,
    s = signature(image),
    from = builtFrom(c),
    b = image.base;
  return (
    <Modal title={shortName(image.reference)} onClose={onClose} medium>
      <dl className="facts">
        <dt>Digest</dt>
        <dd className="mono">{image.digest || "None"}</dd>
        <dt>Runs On</dt>
        <dd>
          {image.servers.join(", ")}
          <div className="muted">{image.uses.join(", ")}</div>
        </dd>
        <dt>Signature</dt>
        <dd>
          <Badge tone={s.tone}>{s.label}</Badge>
          {c?.signers.map((x) => (
            <div key={x.root + x.subject} className="muted">
              {signerText(x)}
              {x.issuer && `, vouched for by ${x.issuer}`}
            </div>
          ))}
          {c?.problems.map((p) => (
            <div key={p} className="muted">
              {p}
            </div>
          ))}
          {c && (
            <div className="muted">
              Checked <Ago at={c.checkedAt} />
            </div>
          )}
        </dd>
        <dt>Built From</dt>
        <dd>{from || "Nothing trusted says"}</dd>
        <dt>Base Image</dt>
        <dd>
          {b.name ? (
            <span className="mono">{shortName(b.name)}</span>
          ) : (
            "The image does not name it"
          )}
          {b.outdated && (
            <div className="muted">The registry has a newer build of it.</div>
          )}
          {b.error && <div className="muted">{b.error}</div>}
          {b.system && (
            <div className="muted">
              {b.system}
              {b.ends &&
                (b.retired
                  ? `, updates ended ${day(b.ends)}`
                  : `, updates until ${day(b.ends)}`)}
            </div>
          )}
        </dd>
        <dt>Component Lists</dt>
        <dd>
          {image.sbomId && (
            <a
              href={`/api/vulnerabilities/artifacts/${image.sbomId}/sbom`}
              download
            >
              From the last scan
            </a>
          )}
          {image.documents.map((d) => (
            <div key={d.id}>
              <a
                href={`/api/vulnerabilities/artifacts/${d.sbomId}/sbom`}
                download
              >
                {formats[d.format] ?? d.format}, {d.components} components
              </a>
              <div className="muted">
                {d.createdBy}, {formatDate(d.createdAt)}
                {d.stack && `, for ${d.stack}`}
              </div>
            </div>
          ))}
          {!image.sbomId && !image.documents.length && "None"}
        </dd>
      </dl>
    </Modal>
  );
}

function Components() {
  const [text, setText] = useState(""),
    [licence, setLicence] = useState(""),
    [offset, setOffset] = useState(0);
  const q = useDeferredValue(text),
    l = useDeferredValue(licence);
  const read = useList<{ items: Component[]; total: number }>(
    searchPath(q, l, offset),
    { isEmpty: (p) => p.total === 0 },
  );
  const p = read.data;
  return (
    <>
      <div className="toolbar">
        <input
          type="search"
          className="search"
          aria-label="Search components"
          placeholder="openssl or pkg:npm/lodash@4.17.21"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            setOffset(0);
          }}
        />
        <input
          aria-label="Licence"
          placeholder="Licence"
          value={licence}
          onChange={(e) => {
            setLicence(e.target.value);
            setOffset(0);
          }}
        />
      </div>
      <HelpTip doc="supplychain" section="Find a Component">
        A package URL without a version finds every version. Images that a
        pipeline built but that run nowhere are listed too.
      </HelpTip>
      <ListState
        read={read}
        loading="Searching components"
        empty={
          text || licence ? (
            <Empty
              title="Nothing Uses It"
              action={
                <button
                  type="button"
                  onClick={() => {
                    setText("");
                    setLicence("");
                    setOffset(0);
                  }}
                >
                  Clear Filters
                </button>
              }
            >
              No component list has it. Images without a list are not covered.
            </Empty>
          ) : (
            <Empty title="No Component Lists Yet">
              Scan a Server under Vulnerabilities, or hand lists in from your
              build pipeline.
            </Empty>
          )
        }
      >
        <TableWrap>
          <table aria-label="Components">
            <thead>
              <tr>
                <th>Component</th>
                <th>Licence</th>
                <th>Used By</th>
              </tr>
            </thead>
            <tbody>
              {p?.items.map((c) => (
                <tr key={c.name + c.version + c.ecosystem}>
                  <td>
                    <strong>
                      {c.name} {c.version}
                    </strong>
                    <small className="mono">{c.purl || c.ecosystem}</small>
                  </td>
                  <td>{c.licenses.join(", ") || "Not named"}</td>
                  <td>
                    {c.uses.slice(0, 5).map((u) => (
                      <div key={u.serverId + u.kind + u.resource}>
                        {u.kind === "document" ? (
                          <>
                            <span className="mono">
                              {shortName(u.resource)}
                            </span>{" "}
                            <Badge>Built Only</Badge>
                          </>
                        ) : (
                          `${u.resource} on ${u.serverName}`
                        )}
                      </div>
                    ))}
                    {c.uses.length > 5 && (
                      <small>and {c.uses.length - 5} more</small>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        {p && p.total > 50 && (
          <div className="button-row">
            <button
              type="button"
              disabled={offset === 0}
              onClick={() => setOffset(Math.max(0, offset - 50))}
            >
              Previous
            </button>
            <span>
              {offset + 1} to {Math.min(offset + 50, p.total)} of {p.total}
            </span>
            <button
              type="button"
              disabled={offset + 50 >= p.total}
              onClick={() => setOffset(offset + 50)}
            >
              Next
            </button>
          </div>
        )}
      </ListState>
    </>
  );
}
