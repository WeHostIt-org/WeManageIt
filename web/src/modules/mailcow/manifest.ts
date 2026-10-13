// The Mailcow page's sections, as plugins/mailcow/plugin.toml declares
// them ([[contributes.page.section]]); internal/modules/mailcow's
// TestManifest checks the two agree. subs are mailcow object kinds (from
// /api/mailcow/kinds) or, for Tools, the tools.
export type Section = {
  id: string;
  title: string;
  search?: boolean;
  subs: { id: string; title?: string }[];
};

export const sections: Section[] = [
  { id: "overview", title: "Overview", subs: [] },
  {
    id: "domains",
    title: "Domains",
    search: true,
    subs: [
      { id: "domain" },
      { id: "alias-domain" },
      { id: "domain-template" },
      { id: "domain-footer" },
    ],
  },
  {
    id: "mailboxes",
    title: "Mailboxes",
    search: true,
    subs: [
      { id: "mailbox" },
      { id: "app-password" },
      { id: "spam-score" },
      { id: "last-login" },
      { id: "mailbox-template" },
    ],
  },
  { id: "links", title: "Linked mailboxes", search: true, subs: [] },
  {
    id: "aliases",
    title: "Aliases",
    search: true,
    subs: [{ id: "alias" }, { id: "time-limited-alias" }],
  },
  {
    id: "routing",
    title: "Routing",
    search: true,
    subs: [
      { id: "relayhost" },
      { id: "transport" },
      { id: "tls-policy" },
      { id: "bcc" },
      { id: "recipient-map" },
      { id: "fwdhost" },
    ],
  },
  {
    id: "quarantine",
    title: "Quarantine",
    search: true,
    subs: [{ id: "quarantine" }],
  },
  { id: "queue", title: "Queue", search: true, subs: [{ id: "queue" }] },
  { id: "logs", title: "Logs", search: true, subs: [] },
  {
    id: "security",
    title: "Security",
    search: true,
    subs: [
      { id: "fail2ban" },
      { id: "dkim" },
      { id: "domain-allowlist" },
      { id: "domain-blocklist" },
      { id: "mailbox-allowlist" },
      { id: "mailbox-blocklist" },
      { id: "domain-rate-limit" },
      { id: "mailbox-rate-limit" },
      { id: "password-policy" },
      { id: "admin" },
      { id: "domain-admin" },
      { id: "oauth2-client" },
      { id: "identity-provider" },
    ],
  },
  {
    id: "rspamd",
    title: "Rspamd",
    search: true,
    subs: [
      { id: "rspamd-setting" },
      { id: "filter" },
      { id: "global-filter" },
      { id: "rspamd-actions" },
      { id: "rspamd-presets" },
      { id: "sieve-presets" },
    ],
  },
  {
    id: "sync-jobs",
    title: "Sync jobs",
    search: true,
    subs: [{ id: "sync-job" }],
  },
  {
    id: "tools",
    title: "Tools",
    subs: [
      { id: "import", title: "Import CSV" },
      { id: "passwords", title: "Reset passwords" },
      { id: "dns", title: "DNS check" },
      { id: "console", title: "API console" },
    ],
  },
];
