import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type KeyboardEvent } from "react";
import {
  ChevronDown,
  Copy,
  ExternalLink,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field } from "../../components/ui";
import { Ago, Status, type Tone } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { wikiHash } from "../../lib/wiki";
import {
  domainTlsLabel,
  txtRecordName,
  type DnsAnswer,
  type Domain,
  type DomainCertificate,
  type DomainCheck,
  type DomainState,
  type DomainTls,
  type Settings,
} from "./model";
import { currentEdition } from "../../lib/edition";
import { formatDate } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

const tlsModes = Object.entries(domainTlsLabel) as [DomainTls, string][];

const stateWords: Record<DomainState, [Tone, string]> = {
  verified: ["good", "Verified"],
  pending: ["warn", "Pending verification"],
  failed: ["bad", "Verification failed"],
};

const resolvers: [keyof DomainCheck["dns"], string][] = [
  ["system", `${currentEdition().product}'s resolver`],
  ["cloudflare", "Cloudflare (1.1.1.1)"],
  ["google", "Google (8.8.8.8)"],
];

const isIPv4 = (s: string) => /^\d{1,3}(\.\d{1,3}){3}$/.test(s);
const isIP = (s: string) => isIPv4(s) || s.includes(":");

const day = (at: string) => formatDate(at, { dateStyle: "medium" });

type DnsRecord = { type: string; name: string; value: string };

// records lists the DNS records a domain needs: a CNAME to a host, or A and
// AAAA records to addresses. Targets come from the settings; without them
// the name should point where this console is served from.
function records(hostname: string, targets: string[]): DnsRecord[] {
  const list = targets.length ? targets : [location.hostname];
  const host = list.find((t) => !isIP(t));
  if (host) return [{ type: "CNAME", name: hostname, value: host }];
  return list.map((ip) => ({
    type: isIPv4(ip) ? "A" : "AAAA",
    name: hostname,
    value: ip,
  }));
}

// certificateWords says where a domain's certificate comes from, in words.
function certificateWords(
  c: DomainCertificate | null,
  tls: DomainTls,
  state: DomainState,
): [Tone, string] {
  const mode = c?.mode ?? tls;
  const authority =
    mode === "internal"
      ? `${currentEdition().product}'s own authority`
      : "Let's Encrypt";
  if (mode === "proxy" || c?.state === "proxy")
    return ["neutral", "Your proxy provides the certificate"];
  if (!c) return ["unknown", "Certificate not requested yet"];
  const until = c.notAfter ? `, valid until ${day(c.notAfter)}` : "";
  const soon =
    !!c.notAfter && new Date(c.notAfter).getTime() - Date.now() < 14 * 864e5;
  switch (c.state) {
    case "valid":
    case "internal":
      return [
        soon ? "warn" : "good",
        `Certificate from ${c.state === "internal" ? currentEdition().product + "'s own authority" : c.issuer || authority}${until}`,
      ];
    case "waiting":
      return [
        "warn",
        state === "verified"
          ? `Waiting for ${authority}`
          : `Waiting for ${authority} until the name is verified`,
      ];
    case "failed":
      return [
        "bad",
        `${authority} did not issue a certificate${c.error ? ": " + c.error : ""}`,
      ];
    default:
      return [
        "unknown",
        "Certificate state unknown" + (c.error ? ": " + c.error : ""),
      ];
  }
}

// PageDomains lists a saved page's custom domains, adds them and checks
// their DNS and routing on request.
export default function PageDomains({
  pageId,
  admin,
}: {
  pageId: string;
  admin: boolean;
}) {
  const base = `/uptime/pages/${encodeURIComponent(pageId)}/domains`;
  const [domains, setDomains] = useState<Domain[] | null>(null);
  const [targets, setTargets] = useState<string[]>([]);
  const [loadError, setLoadError] = useState("");
  const [error, setError] = useState("");
  const [hostname, setHostname] = useState("");
  const [tls, setTls] = useState<DomainTls>("acme");
  const [adding, setAdding] = useState(false);
  const [open, setOpen] = useState<Set<string>>(new Set());
  const [checking, setChecking] = useState<Set<string>>(new Set());
  const [announce, setAnnounce] = useState("");

  useEffect(() => {
    api<Domain[]>(base)
      .then(setDomains)
      .catch((e) => setLoadError(message(e)));
    api<Settings>("/uptime/settings")
      .then((s) => setTargets((s.domainTargets ?? []).filter(Boolean)))
      .catch(() => {});
  }, [base]);

  const toggle = (set: Set<string>, id: string, on: boolean) => {
    const next = new Set(set);
    if (on) next.add(id);
    else next.delete(id);
    return next;
  };
  const replace = (d: Domain) =>
    setDomains((list) => (list ?? []).map((x) => (x.id === d.id ? d : x)));
  const path = (d: Domain) => `${base}/${encodeURIComponent(d.id)}`;

  async function add() {
    const name = hostname.trim().toLowerCase().replace(/\.$/, "");
    if (!name) return;
    setAdding(true);
    setError("");
    try {
      let d: Domain;
      try {
        d = await api<Domain>(base, "POST", { hostname: name, tls });
      } catch (e) {
        // A name under WeManageIt's own domain is same-site with it: the
        // server asks for a confirmation.
        if (
          !message(e).includes("under WeManageIt's own domain") ||
          !(await confirmAction({
            title: `Add “${name}” Anyway?`,
            body: `It is under ${currentEdition().product}’s own domain, so its page would be same-site with ${currentEdition().product}, which a script on it (such as analytics) could use against signed-in users.`,
            confirmLabel: "Add Domain Anyway",
          }))
        )
          throw e;
        d = await api<Domain>(base, "POST", {
          hostname: name,
          tls,
          sameSite: true,
        });
      }
      setDomains((list) => [...(list ?? []), d]);
      setOpen((o) => toggle(o, d.id, true));
      setHostname("");
      setAnnounce(`${d.hostname} added. Its setup steps are shown below it.`);
    } catch (e) {
      setError(message(e));
    } finally {
      setAdding(false);
    }
  }

  async function setMode(d: Domain, mode: DomainTls) {
    setError("");
    try {
      replace(await api<Domain>(path(d), "PUT", { tls: mode }));
    } catch (e) {
      setError(message(e));
    }
  }

  async function check(d: Domain) {
    setError("");
    setChecking((c) => toggle(c, d.id, true));
    try {
      const out = await api<Domain>(path(d) + "/check", "POST");
      replace(out);
      setOpen((o) => toggle(o, d.id, true));
      setAnnounce(
        `${out.hostname}: ${stateWords[out.state]?.[1] ?? out.state}.`,
      );
    } catch (e) {
      setError(`${d.hostname}: ${message(e)}`);
    } finally {
      setChecking((c) => toggle(c, d.id, false));
    }
  }

  async function remove(d: Domain) {
    if (
      !(await confirmAction({
        title: `Remove Domain “${d.hostname}”?`,
        body: "The page stops answering at that name and its certificate is no longer renewed.",
        confirmLabel: "Remove Domain",
        danger: true,
      }))
    )
      return;
    setError("");
    try {
      await api(path(d), "DELETE");
      setDomains((list) => (list ?? []).filter((x) => x.id !== d.id));
      setAnnounce(`${d.hostname} removed.`);
    } catch (e) {
      setError(message(e));
    }
  }

  function onKey(e: KeyboardEvent<HTMLInputElement>) {
    // Enter adds the domain rather than saving the whole page.
    if (e.key === "Enter") {
      e.preventDefault();
      if (!adding) void add();
    }
  }

  if (loadError) return <ErrorBox error={loadError} />;
  if (!domains) return <LoadingPlaceholder label="Loading domains…" />;
  return (
    <div className="st-domains">
      <HelpTip doc="status.pages" className="st-quiet">
        A name is verified once requests for it reach this{" "}
        {currentEdition().product}; then it gets its certificate.
      </HelpTip>
      <p className="sr-only" aria-live="polite">
        {announce}
      </p>
      <ErrorBox error={error} />
      {domains.length === 0 ? (
        <p className="st-quiet">No domains yet.</p>
      ) : (
        <ul className="st-domain-list">
          {domains.map((d) => (
            <DomainRow
              key={d.id}
              d={d}
              admin={admin}
              targets={targets}
              open={open.has(d.id)}
              checking={checking.has(d.id)}
              onToggle={() => setOpen((o) => toggle(o, d.id, !o.has(d.id)))}
              onCheck={() => check(d)}
              onMode={(m) => setMode(d, m)}
              onRemove={() => remove(d)}
            />
          ))}
        </ul>
      )}
      {admin && (
        <div className="st-domain-add" role="group" aria-label="Add a domain">
          <Field
            label="Domain"
            hint="A name you control, such as status.example.org."
          >
            <input
              value={hostname}
              maxLength={253}
              placeholder="status.example.org"
              spellCheck={false}
              autoCapitalize="off"
              autoComplete="off"
              onChange={(e) => setHostname(e.target.value)}
              onKeyDown={onKey}
            />
          </Field>
          <Field label="Certificate">
            <select
              value={tls}
              onChange={(e) => setTls(e.target.value as DomainTls)}
            >
              {tlsModes.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <button
            type="button"
            disabled={adding || !hostname.trim()}
            onClick={add}
          >
            <Plus size={16} aria-hidden="true" />
            {adding ? "Adding…" : "Add Domain"}
          </button>
        </div>
      )}
    </div>
  );
}

function DomainRow({
  d,
  admin,
  targets,
  open,
  checking,
  onToggle,
  onCheck,
  onMode,
  onRemove,
}: {
  d: Domain;
  admin: boolean;
  targets: string[];
  open: boolean;
  checking: boolean;
  onToggle: () => void;
  onCheck: () => void;
  onMode: (m: DomainTls) => void;
  onRemove: () => void;
}) {
  const [tone, words] = stateWords[d.state] ?? ["unknown", d.state];
  const [certTone, certWords] = certificateWords(d.certificate, d.tls, d.state);
  const detailsId = "st-domain-" + d.id;
  return (
    <li className="st-domain">
      <div className="st-domain-head">
        <div className="st-domain-name">
          <a
            href={"https://" + d.hostname}
            target="_blank"
            rel="noopener noreferrer"
          >
            {d.hostname}
            <ExternalLink size={14} aria-hidden="true" />
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
          {d.auto && (
            <span className="kind-tag">From the status base domain</span>
          )}
        </div>
        <Status tone={tone}>{words}</Status>
      </div>
      <p className="st-domain-facts">
        <Status tone={certTone}>{certWords}</Status>
        {d.checkedAt && (
          <span className="st-quiet">
            <Ago at={d.checkedAt} prefix="Checked " />
          </span>
        )}
      </p>
      <div className="st-domain-actions">
        {d.auto ? (
          <span className="st-quiet">Certificate: {domainTlsLabel[d.tls]}</span>
        ) : (
          <label className="st-domain-tls">
            <span className="sr-only">Certificate for {d.hostname}</span>
            <select
              value={d.tls}
              disabled={!admin}
              onChange={(e) => onMode(e.target.value as DomainTls)}
            >
              {tlsModes.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </label>
        )}
        <button type="button" disabled={checking} onClick={onCheck}>
          <RefreshCw
            size={16}
            aria-hidden="true"
            className={checking ? "spin" : ""}
          />
          {checking ? "Checking…" : "Check DNS"}
          <span className="sr-only"> for {d.hostname}</span>
        </button>
        <button
          type="button"
          aria-expanded={open}
          aria-controls={detailsId}
          onClick={onToggle}
        >
          <ChevronDown
            size={16}
            aria-hidden="true"
            className={open ? "st-flip" : ""}
          />
          {open ? "Hide Details" : d.check ? "Details" : "Setup Steps"}
          <span className="sr-only"> for {d.hostname}</span>
        </button>
        {admin && !d.auto && (
          <button
            type="button"
            className="icon-button st-domain-remove"
            aria-label={"Remove " + d.hostname}
            title="Remove"
            onClick={onRemove}
          >
            <Trash2 size={16} aria-hidden="true" />
          </button>
        )}
      </div>
      {open && (
        <div className="st-domain-details" id={detailsId}>
          {d.state !== "verified" && <Setup d={d} targets={targets} />}
          {d.check ? (
            <CheckResults d={d} check={d.check} />
          ) : (
            <p className="st-quiet">
              Not checked yet. Create the record, then press Check DNS.
            </p>
          )}
          {d.state === "verified" && (
            <details className="st-details">
              <summary>Setup Steps</summary>
              <Setup d={d} targets={targets} />
            </details>
          )}
        </div>
      )}
    </li>
  );
}

function Setup({ d, targets }: { d: Domain; targets: string[] }) {
  // The check names what the domain should point at (the settings'
  // targets, or Core's public host); before a check, the settings or this
  // browser's host stand in.
  const rows = records(
    d.hostname,
    d.check?.targets?.length ? d.check.targets : targets,
  );
  const apex = d.hostname.split(".").length === 2;
  return (
    <div className="st-setup">
      <h3 className="st-subhead">
        Point the Name at {currentEdition().product}
      </h3>
      <p className="st-quiet">
        Create this record at your DNS provider.{" "}
        <HelpTip as="span" doc="status.pages">
          Changes can take a few minutes to show; Check DNS also runs every 10
          minutes while the name is pending.
        </HelpTip>
      </p>
      <div className="table-scroll">
        <table className="st-table st-records">
          <thead>
            <tr>
              <th scope="col">Type</th>
              <th scope="col">Name</th>
              <th scope="col">Points to</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.type + r.value}>
                <td>{r.type}</td>
                <td>
                  <code>{r.name}</code>
                </td>
                <td>
                  <code>{r.value}</code>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {apex && rows[0]?.type === "CNAME" && (
        <p className="st-quiet">
          {d.hostname} is a whole domain: most providers refuse a CNAME there.
          Use A and AAAA records to {currentEdition().product}'s addresses, or
          your provider's CNAME flattening.
        </p>
      )}
      <details className="st-details st-proxy-help help-text">
        <summary>Behind Traefik or Cloudflare?</summary>
        <div className="st-help-columns">
          <div>
            <h4>Traefik</h4>
            <ul>
              <li>
                Route <code>Host(`{d.hostname}`)</code> to{" "}
                {currentEdition().product} and keep the Host header.
              </li>
              <li>
                For a Let's Encrypt certificate from {currentEdition().product},
                use a TCP router with <code>HostSNI</code> and TLS passthrough.
                Otherwise let Traefik issue it and choose My reverse proxy.
              </li>
            </ul>
          </div>
          <div>
            <h4>Cloudflare</h4>
            <ul>
              <li>Set SSL to Full (strict).</li>
              <li>
                Don't challenge or block <code>/.well-known/</code>: WAF rules,
                bot fight and Under Attack mode stop verification.
              </li>
              <li>
                Error 1014 means a proxied CNAME into another Cloudflare
                account: make the record DNS only, or keep both zones in one
                account.
              </li>
            </ul>
          </div>
        </div>
        <p className="st-quiet">
          <a href={wikiHash("status-pages", "custom-domains")}>
            Custom domains in the Wiki
          </a>
        </p>
      </details>
    </div>
  );
}

function answerText(a: DnsAnswer | undefined) {
  if (!a) return "";
  return [
    a.cname && "CNAME " + a.cname,
    ...(a.a ?? []).map((x) => "A " + x),
    ...(a.aaaa ?? []).map((x) => "AAAA " + x),
  ]
    .filter(Boolean)
    .join("\n");
}

function CheckResults({ d, check }: { d: Domain; check: DomainCheck }) {
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");
  const txtName = txtRecordName(d.hostname);
  async function copy() {
    try {
      await navigator.clipboard.writeText(d.token);
      setCopied(true);
      setTimeout(() => setCopied(false), 2500);
    } catch {
      setCopyError("Copy the value by hand; the clipboard is blocked.");
    }
  }
  const r = check.routing;
  return (
    <div className="st-check">
      <h3 className="st-subhead">What the Check Found</h3>
      <div className="table-scroll">
        <table className="st-table st-records">
          <thead>
            <tr>
              <th scope="col">Resolver</th>
              <th scope="col">Answers</th>
            </tr>
          </thead>
          <tbody>
            {resolvers.map(([key, label]) => {
              const a = check.dns?.[key];
              const text = answerText(a);
              return (
                <tr key={key}>
                  <th scope="row">{label}</th>
                  <td>
                    {a?.error ? (
                      <Status tone="bad">{a.error}</Status>
                    ) : text ? (
                      <code className="st-answers">{text}</code>
                    ) : (
                      <span className="st-quiet">No answer</span>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      <ul className="st-check-list">
        <li>
          {check.proxied === "cloudflare" ? (
            <Status tone="neutral">
              Proxied by Cloudflare: the answers are Cloudflare's addresses, so
              the routing proof decides
            </Status>
          ) : check.pointsAtCore ? (
            <Status tone="good">Points at {currentEdition().product}</Status>
          ) : (
            <Status tone="warn">
              Does not point at {currentEdition().product} yet
            </Status>
          )}
        </li>
        <li>
          {r?.ok ? (
            <Status tone="good">
              Requests for this name reach this {currentEdition().product}
              {r.via ? ` (over ${r.via})` : ""}
            </Status>
          ) : (
            <Status tone="bad">
              Requests for this name do not reach this{" "}
              {currentEdition().product}
              {r?.error
                ? ": " + r.error
                : r?.status
                  ? `: answered ${r.status}`
                  : ""}
            </Status>
          )}
        </li>
        <li className="st-txt">
          {check.txt?.found ? (
            check.txt.ok ? (
              <Status tone="good">Ownership record found</Status>
            ) : (
              <Status tone="bad">
                The ownership record has a different value
              </Status>
            )
          ) : (
            <Status tone="neutral">Optional ownership record not found</Status>
          )}
          <span className="st-quiet">
            To stage the name before moving traffic, create a TXT record:
          </span>
          <span className="st-address">
            <code>
              {txtName} TXT {d.token}
            </code>
            <button type="button" onClick={copy}>
              <Copy size={14} aria-hidden="true" />
              {copied ? "Copied" : "Copy"}
              <span className="sr-only"> the TXT Value for {d.hostname}</span>
            </button>
          </span>
          {copyError && <span className="st-quiet">{copyError}</span>}
        </li>
      </ul>
      {check.advice?.length > 0 && (
        <ul className="st-advice">
          {check.advice.map((a, i) => (
            <li key={i}>{a}</li>
          ))}
        </ul>
      )}
    </div>
  );
}
