// Declarative views for mailcow objects: the columns a list shows and the
// fields its add and edit forms ask for, in mailcow's attribute names. The
// Mailcow plugin's manifest (plugins/mailcow/plugin.toml) names its
// sections; each section renders these with the shared ResourceView, so
// every list and form looks like the rest of WeManageIt. Kinds without a
// view here still list, with their first fields, and change through JSON.

export type Format =
  | "text"
  | "mono"
  | "bool"
  | "bytes"
  | "mib"
  | "percent"
  | "list"
  | "date"
  | "unix";

export type Column = { field: string; label: string; format?: Format };

export type FieldType =
  | "text"
  | "email"
  | "number"
  | "bool"
  | "select"
  | "password"
  | "textarea"
  | "list"
  | "domain"
  | "mailbox";

export type FieldDef = {
  name: string;
  label: string;
  type?: FieldType;
  options?: string[];
  hint?: string;
  required?: boolean;
  // Where the field appears: both forms unless one is false.
  add?: boolean;
  edit?: boolean;
  default?: string | number | boolean;
};

// RowAction changes selected items with fixed attributes, such as
// releasing quarantined mail.
export type RowAction = {
  label: string;
  attr: Record<string, unknown>;
  confirm?: string;
  danger?: boolean;
};

export type View = {
  kind: string;
  title: string;
  description: string;
  columns: Column[];
  fields?: FieldDef[];
  actions?: RowAction[];
  // Each added object's attributes; a password asks to be repeated.
  repeatPassword?: string[];
  // Edit is offered for one item at a time unless bulk is set.
  bulkEdit?: boolean;
};

const active: FieldDef = {
  name: "active",
  label: "Active",
  type: "bool",
  default: true,
};

export const views: Record<string, View> = {
  domain: {
    kind: "domain",
    title: "Domains",
    description:
      "Mail domains with their quotas and limits. Relayhost picks the sender-dependent transport outgoing mail uses; leave it empty to deliver directly.",
    columns: [
      { field: "domain_name", label: "Domain", format: "mono" },
      { field: "mboxes_in_domain", label: "Mailboxes" },
      { field: "aliases_in_domain", label: "Aliases" },
      { field: "bytes_total", label: "Used", format: "bytes" },
      { field: "max_quota_for_domain", label: "Quota", format: "bytes" },
      { field: "relayhost", label: "Relayhost" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      { name: "domain", label: "Domain", required: true, edit: false },
      { name: "description", label: "Description" },
      {
        name: "aliases",
        label: "Maximum aliases",
        type: "number",
        default: 400,
      },
      {
        name: "mailboxes",
        label: "Maximum mailboxes",
        type: "number",
        default: 10,
      },
      {
        name: "defquota",
        label: "Default mailbox quota (MiB)",
        type: "number",
        default: 3072,
      },
      {
        name: "maxquota",
        label: "Maximum mailbox quota (MiB)",
        type: "number",
        default: 10240,
      },
      {
        name: "quota",
        label: "Domain quota (MiB)",
        type: "number",
        default: 10240,
      },
      {
        name: "relayhost",
        label: "Relayhost (transport ID, 0 for none)",
        type: "text",
        add: false,
      },
      { name: "rl_value", label: "Rate limit (messages)", type: "number" },
      {
        name: "rl_frame",
        label: "Rate limit per",
        type: "select",
        options: ["s", "m", "h", "d"],
      },
      { name: "backupmx", label: "Backup MX", type: "bool" },
      {
        name: "relay_all_recipients",
        label: "Relay all recipients",
        type: "bool",
      },
      {
        name: "gal",
        label: "Global address list",
        type: "bool",
        default: true,
      },
      {
        name: "dkim_selector",
        label: "DKIM selector",
        default: "dkim",
        edit: false,
      },
      {
        name: "key_size",
        label: "DKIM key size",
        type: "select",
        options: ["2048", "3072", "4096", "1024"],
        default: "2048",
        edit: false,
      },
      {
        name: "restart_sogo",
        label: "Restart SOGo",
        type: "bool",
        default: true,
        edit: false,
        hint: "SOGo only shows a new domain after it restarts.",
      },
      active,
    ],
  },
  "alias-domain": {
    kind: "alias-domain",
    title: "Alias domains",
    description:
      "Domains that receive mail for every mailbox of a target domain.",
    columns: [
      { field: "alias_domain", label: "Alias domain", format: "mono" },
      { field: "target_domain", label: "Target domain", format: "mono" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      {
        name: "alias_domain",
        label: "Alias domain",
        required: true,
        edit: false,
      },
      {
        name: "target_domain",
        label: "Target domain",
        type: "domain",
        required: true,
      },
      active,
    ],
  },
  mailbox: {
    kind: "mailbox",
    title: "Mailboxes",
    description:
      "Mailboxes with their quota use and last logins. Allowed to send as is the sender ACL; addresses linked to a mailbox are kept in it.",
    columns: [
      { field: "username", label: "Mailbox", format: "mono" },
      { field: "name", label: "Name" },
      { field: "quota_used", label: "Used", format: "bytes" },
      { field: "quota", label: "Quota", format: "bytes" },
      { field: "percent_in_use", label: "Use", format: "percent" },
      { field: "messages", label: "Messages" },
      { field: "last_imap_login", label: "Last IMAP login", format: "unix" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      {
        name: "local_part",
        label: "Local part",
        required: true,
        edit: false,
        hint: "The part before @.",
      },
      {
        name: "domain",
        label: "Domain",
        type: "domain",
        required: true,
        edit: false,
      },
      { name: "name", label: "Full name" },
      {
        name: "quota",
        label: "Quota (MiB)",
        type: "number",
        default: 3072,
        hint: "0 is unlimited.",
      },
      {
        name: "password",
        label: "Password",
        type: "password",
        required: true,
        hint: "Leave empty when editing to keep it.",
      },
      {
        name: "sender_acl",
        label: "Allowed to send as",
        type: "list",
        add: false,
        hint: "Addresses or @domains, comma-separated; replaces the list.",
      },
      {
        name: "force_pw_update",
        label: "Change password at next login",
        type: "bool",
      },
      {
        name: "tls_enforce_in",
        label: "Enforce TLS for incoming mail",
        type: "bool",
        edit: false,
      },
      {
        name: "tls_enforce_out",
        label: "Enforce TLS for outgoing mail",
        type: "bool",
        edit: false,
      },
      {
        name: "imap_access",
        label: "IMAP",
        type: "bool",
        add: false,
        default: true,
      },
      {
        name: "pop3_access",
        label: "POP3",
        type: "bool",
        add: false,
        default: true,
      },
      {
        name: "smtp_access",
        label: "SMTP",
        type: "bool",
        add: false,
        default: true,
      },
      {
        name: "sieve_access",
        label: "Sieve",
        type: "bool",
        add: false,
        default: true,
      },
      {
        name: "sogo_access",
        label: "SOGo",
        type: "bool",
        add: false,
        default: true,
      },
      active,
    ],
    repeatPassword: ["password"],
    bulkEdit: true,
  },
  alias: {
    kind: "alias",
    title: "Aliases",
    description:
      "Addresses that forward to mailboxes or elsewhere. A mailbox and an alias cannot share an address: delete the alias before creating the mailbox.",
    columns: [
      { field: "address", label: "Alias", format: "mono" },
      { field: "goto", label: "Delivers to", format: "mono" },
      { field: "public_comment", label: "Comment" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      {
        name: "address",
        label: "Address",
        required: true,
        hint: "Several, comma-separated; @domain catches all.",
      },
      {
        name: "goto",
        label: "Deliver to",
        required: true,
        hint: "Addresses, comma-separated.",
      },
      { name: "goto_null", label: "Silently discard", type: "bool" },
      { name: "goto_spam", label: "Learn as spam", type: "bool" },
      { name: "goto_ham", label: "Learn as ham", type: "bool" },
      {
        name: "sogo_visible",
        label: "Visible in SOGo",
        type: "bool",
        default: true,
      },
      { name: "public_comment", label: "Public comment" },
      { name: "private_comment", label: "Private comment" },
      active,
    ],
    bulkEdit: true,
  },
  "time-limited-alias": {
    kind: "time-limited-alias",
    title: "Spam aliases",
    description: "Temporary addresses for a mailbox that expire on their own.",
    columns: [
      { field: "address", label: "Address", format: "mono" },
      { field: "goto", label: "Mailbox", format: "mono" },
      { field: "validity", label: "Valid until", format: "unix" },
      { field: "description", label: "Description" },
    ],
    fields: [
      {
        name: "username",
        label: "Mailbox",
        type: "mailbox",
        required: true,
        edit: false,
      },
      {
        name: "validity",
        label: "Valid for (hours)",
        type: "number",
        default: 24,
      },
      { name: "description", label: "Description" },
    ],
  },
  "app-password": {
    kind: "app-password",
    title: "App passwords",
    description:
      "Passwords for mail clients that cannot use the mailbox password.",
    columns: [
      { field: "name", label: "Name" },
      { field: "mailbox", label: "Mailbox", format: "mono" },
      { field: "protocols", label: "Protocols", format: "list" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      {
        name: "username",
        label: "Mailbox",
        type: "mailbox",
        required: true,
        edit: false,
      },
      { name: "app_name", label: "Name", required: true },
      {
        name: "app_passwd",
        label: "Password",
        type: "password",
        required: true,
      },
      {
        name: "protocols",
        label: "Protocols",
        type: "list",
        default:
          "imap_access,smtp_access,dav_access,eas_access,pop3_access,sieve_access",
      },
      active,
    ],
    repeatPassword: ["app_passwd"],
  },
  "sync-job": {
    kind: "sync-job",
    title: "Sync jobs",
    description:
      "imapsync jobs that copy mail from another server into a mailbox.",
    columns: [
      { field: "user2", label: "Mailbox", format: "mono" },
      { field: "host1", label: "Source host", format: "mono" },
      { field: "user1", label: "Source user", format: "mono" },
      { field: "mins_interval", label: "Every (min)" },
      { field: "last_run", label: "Last run" },
      { field: "success", label: "Succeeded", format: "bool" },
      { field: "is_running", label: "Running", format: "bool" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      {
        name: "username",
        label: "Mailbox",
        type: "mailbox",
        required: true,
        edit: false,
      },
      { name: "host1", label: "Source host", required: true },
      { name: "port1", label: "Port", type: "number", default: 993 },
      { name: "user1", label: "Source user", required: true },
      {
        name: "password1",
        label: "Source password",
        type: "password",
        required: true,
      },
      {
        name: "enc1",
        label: "Encryption",
        type: "select",
        options: ["SSL", "TLS", "PLAIN"],
        default: "SSL",
      },
      {
        name: "mins_interval",
        label: "Every (minutes)",
        type: "number",
        default: 20,
      },
      {
        name: "subfolder2",
        label: "Into folder",
        hint: "Empty copies into the mailbox's own folders.",
      },
      {
        name: "maxage",
        label: "Maximum age (days, 0 all)",
        type: "number",
        default: 0,
      },
      {
        name: "exclude",
        label: "Exclude (regex)",
        default: "(?i)spam|(?i)junk",
      },
      {
        name: "delete2duplicates",
        label: "Delete duplicates at destination",
        type: "bool",
        default: true,
      },
      {
        name: "delete1",
        label: "Delete from source after copying",
        type: "bool",
      },
      {
        name: "automap",
        label: "Map folder names",
        type: "bool",
        default: true,
      },
      {
        name: "subscribeall",
        label: "Subscribe all folders",
        type: "bool",
        default: true,
      },
      active,
    ],
  },
  resource: {
    kind: "resource",
    title: "Resources",
    description: "Bookable rooms, groups and things for SOGo calendars.",
    columns: [
      { field: "name", label: "Resource", format: "mono" },
      { field: "description", label: "Description" },
      { field: "kind", label: "Kind" },
      { field: "multiple_bookings", label: "Multiple bookings" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      { name: "description", label: "Description", required: true },
      {
        name: "domain",
        label: "Domain",
        type: "domain",
        required: true,
        edit: false,
      },
      {
        name: "kind",
        label: "Kind",
        type: "select",
        options: ["location", "group", "thing"],
        default: "location",
      },
      {
        name: "multiple_bookings",
        label: "Multiple bookings (-1 unlimited)",
        type: "number",
        default: 0,
      },
      active,
    ],
  },
  relayhost: {
    kind: "relayhost",
    title: "Sender-dependent transports",
    description:
      "Relays such as smtp2go. A domain or mailbox only relays when its relayhost is set to one of these; otherwise it delivers directly and must pass SPF from this server.",
    columns: [
      { field: "id", label: "ID" },
      { field: "hostname", label: "Host", format: "mono" },
      { field: "username", label: "User", format: "mono" },
      { field: "used_by_domains", label: "Used by domains" },
      { field: "used_by_mailboxes", label: "Used by mailboxes" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      {
        name: "hostname",
        label: "Host[:port]",
        required: true,
        hint: "Such as mail.smtp2go.com:2525.",
      },
      { name: "username", label: "User" },
      { name: "password", label: "Password", type: "password" },
      active,
    ],
  },
  transport: {
    kind: "transport",
    title: "Transport maps",
    description: "Route mail for a destination through a next hop.",
    columns: [
      { field: "destination", label: "Destination", format: "mono" },
      { field: "nexthop", label: "Next hop", format: "mono" },
      { field: "username", label: "User", format: "mono" },
      { field: "is_mx_based", label: "MX based", format: "bool" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      { name: "destination", label: "Destination", required: true },
      {
        name: "nexthop",
        label: "Next hop",
        required: true,
        hint: "Such as [smtp.example.org]:587.",
      },
      { name: "username", label: "User" },
      { name: "password", label: "Password", type: "password" },
      { name: "is_mx_based", label: "MX based", type: "bool" },
      active,
    ],
  },
  "tls-policy": {
    kind: "tls-policy",
    title: "TLS policy maps",
    description: "Require TLS when sending to particular destinations.",
    columns: [
      { field: "dest", label: "Destination", format: "mono" },
      { field: "policy", label: "Policy" },
      { field: "parameters", label: "Parameters", format: "mono" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      { name: "dest", label: "Destination", required: true },
      {
        name: "policy",
        label: "Policy",
        type: "select",
        options: [
          "encrypt",
          "dane",
          "dane-only",
          "fingerprint",
          "verify",
          "secure",
          "may",
          "none",
        ],
        default: "encrypt",
      },
      { name: "parameters", label: "Parameters" },
      active,
    ],
  },
  bcc: {
    kind: "bcc",
    title: "BCC maps",
    description:
      "Copy mail sent or received by an address or domain to another address.",
    columns: [
      { field: "local_dest", label: "Address or domain", format: "mono" },
      { field: "bcc_dest", label: "Copy to", format: "mono" },
      { field: "type", label: "When" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      { name: "local_dest", label: "Address or domain", required: true },
      { name: "bcc_dest", label: "Copy to", type: "email", required: true },
      {
        name: "type",
        label: "When",
        type: "select",
        options: ["sender", "rcpt"],
        default: "sender",
      },
      active,
    ],
  },
  "recipient-map": {
    kind: "recipient-map",
    title: "Recipient maps",
    description: "Rewrite a recipient address before delivery.",
    columns: [
      { field: "recipient_map_old", label: "From", format: "mono" },
      { field: "recipient_map_new", label: "To", format: "mono" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      { name: "recipient_map_old", label: "From", required: true },
      { name: "recipient_map_new", label: "To", type: "email", required: true },
      active,
    ],
  },
  fwdhost: {
    kind: "fwdhost",
    title: "Forwarding hosts",
    description:
      "Hosts allowed to forward mail to this server without spam checks failing them.",
    columns: [
      { field: "host", label: "Host", format: "mono" },
      { field: "source", label: "Source", format: "mono" },
      { field: "keep_spam", label: "Keep spam" },
    ],
    fields: [
      { name: "hostname", label: "Host", required: true, edit: false },
      {
        name: "filter_spam",
        label: "Filter spam",
        type: "bool",
        default: true,
      },
    ],
  },
  quarantine: {
    kind: "quarantine",
    title: "Quarantine",
    description:
      "Messages Rspamd held back. Release delivers one; learn as ham also trains Rspamd.",
    columns: [
      { field: "created", label: "Received", format: "unix" },
      { field: "sender", label: "From", format: "mono" },
      { field: "rcpt", label: "To", format: "mono" },
      { field: "subject", label: "Subject" },
      { field: "score", label: "Score" },
      { field: "action", label: "Action" },
    ],
    actions: [
      { label: "Release", attr: { action: "release" } },
      { label: "Learn as ham and release", attr: { action: "learnham" } },
    ],
  },
  queue: {
    kind: "queue",
    title: "Mail queue",
    description: "Postfix's queue of messages waiting for delivery.",
    columns: [
      { field: "queue_id", label: "Queue ID", format: "mono" },
      { field: "queue_name", label: "Queue" },
      { field: "arrival_time", label: "Arrived", format: "unix" },
      { field: "message_size", label: "Size", format: "bytes" },
      { field: "sender", label: "From", format: "mono" },
      { field: "recipients", label: "To", format: "list" },
    ],
    actions: [
      { label: "Deliver now", attr: { action: "deliver" } },
      { label: "Hold", attr: { action: "hold" } },
      { label: "Release hold", attr: { action: "unhold" } },
    ],
  },
  "domain-admin": {
    kind: "domain-admin",
    title: "Domain administrators",
    description:
      "Accounts that administer some domains in mailcow's interface.",
    columns: [
      { field: "username", label: "User", format: "mono" },
      { field: "selected_domains", label: "Domains", format: "list" },
      { field: "tfa_active", label: "Two-factor", format: "bool" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      { name: "username", label: "User", required: true, edit: false },
      { name: "domains", label: "Domains", type: "list", required: true },
      { name: "password", label: "Password", type: "password", required: true },
      active,
    ],
    repeatPassword: ["password"],
  },
  admin: {
    kind: "admin",
    title: "Administrators",
    description: "mailcow's own administrators.",
    columns: [
      { field: "username", label: "User", format: "mono" },
      { field: "tfa_active", label: "Two-factor", format: "bool" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      { name: "username", label: "User", required: true, edit: false },
      { name: "password", label: "Password", type: "password", required: true },
      active,
    ],
    repeatPassword: ["password"],
  },
  "oauth2-client": {
    kind: "oauth2-client",
    title: "OAuth2 clients",
    description: "Applications that sign users in with their mailcow mailbox.",
    columns: [
      { field: "client_id", label: "Client ID", format: "mono" },
      { field: "redirect_uri", label: "Redirect URI", format: "mono" },
      { field: "scope", label: "Scope" },
    ],
    fields: [{ name: "redirect_uri", label: "Redirect URI", required: true }],
  },
  "domain-allowlist": {
    kind: "domain-allowlist",
    title: "Domain allowlist",
    description: "Senders never treated as spam for a domain.",
    columns: [
      { field: "value", label: "Sender", format: "mono" },
      { field: "object", label: "Domain", format: "mono" },
    ],
    fields: [
      { name: "domain", label: "Domain", type: "domain", required: true },
      {
        name: "object_from",
        label: "Sender",
        required: true,
        hint: "An address, *@domain or a pattern.",
      },
      {
        name: "object_list",
        label: "List",
        type: "select",
        options: ["wl"],
        default: "wl",
      },
    ],
  },
  "domain-blocklist": {
    kind: "domain-blocklist",
    title: "Domain blocklist",
    description: "Senders always rejected for a domain.",
    columns: [
      { field: "value", label: "Sender", format: "mono" },
      { field: "object", label: "Domain", format: "mono" },
    ],
    fields: [
      { name: "domain", label: "Domain", type: "domain", required: true },
      { name: "object_from", label: "Sender", required: true },
      {
        name: "object_list",
        label: "List",
        type: "select",
        options: ["bl"],
        default: "bl",
      },
    ],
  },
  "mailbox-allowlist": {
    kind: "mailbox-allowlist",
    title: "Mailbox allowlist",
    description: "Senders never treated as spam for a mailbox.",
    columns: [
      { field: "value", label: "Sender", format: "mono" },
      { field: "object", label: "Mailbox", format: "mono" },
    ],
    fields: [
      { name: "username", label: "Mailbox", type: "mailbox", required: true },
      { name: "object_from", label: "Sender", required: true },
      {
        name: "object_list",
        label: "List",
        type: "select",
        options: ["wl"],
        default: "wl",
      },
    ],
  },
  "mailbox-blocklist": {
    kind: "mailbox-blocklist",
    title: "Mailbox blocklist",
    description: "Senders always rejected for a mailbox.",
    columns: [
      { field: "value", label: "Sender", format: "mono" },
      { field: "object", label: "Mailbox", format: "mono" },
    ],
    fields: [
      { name: "username", label: "Mailbox", type: "mailbox", required: true },
      { name: "object_from", label: "Sender", required: true },
      {
        name: "object_list",
        label: "List",
        type: "select",
        options: ["bl"],
        default: "bl",
      },
    ],
  },
  "domain-rate-limit": {
    kind: "domain-rate-limit",
    title: "Domain rate limits",
    description: "Outgoing message limits per domain.",
    columns: [
      { field: "domain", label: "Domain", format: "mono" },
      { field: "value", label: "Messages" },
      { field: "frame", label: "Per" },
    ],
    fields: [
      { name: "rl_value", label: "Messages", type: "number", required: true },
      {
        name: "rl_frame",
        label: "Per",
        type: "select",
        options: ["s", "m", "h", "d"],
        default: "h",
      },
    ],
    bulkEdit: true,
  },
  "mailbox-rate-limit": {
    kind: "mailbox-rate-limit",
    title: "Mailbox rate limits",
    description: "Outgoing message limits per mailbox.",
    columns: [
      { field: "mailbox", label: "Mailbox", format: "mono" },
      { field: "value", label: "Messages" },
      { field: "frame", label: "Per" },
    ],
    fields: [
      { name: "rl_value", label: "Messages", type: "number", required: true },
      {
        name: "rl_frame",
        label: "Per",
        type: "select",
        options: ["s", "m", "h", "d"],
        default: "h",
      },
    ],
    bulkEdit: true,
  },
  "rspamd-setting": {
    kind: "rspamd-setting",
    title: "Rspamd settings maps",
    description: "Rspamd settings rules, such as skipping checks for a sender.",
    columns: [
      { field: "id", label: "ID" },
      { field: "desc", label: "Description" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      { name: "desc", label: "Description", required: true },
      { name: "content", label: "Rule", type: "textarea", required: true },
      active,
    ],
  },
  filter: {
    kind: "filter",
    title: "Sieve filters",
    description:
      "Sieve scripts that run before (prefilter) or after (postfilter) a mailbox's own.",
    columns: [
      { field: "username", label: "Mailbox", format: "mono" },
      { field: "filter_type", label: "Type" },
      { field: "script_desc", label: "Description" },
      { field: "active", label: "Active", format: "bool" },
    ],
    fields: [
      {
        name: "username",
        label: "Mailbox",
        type: "mailbox",
        required: true,
        edit: false,
      },
      {
        name: "filter_type",
        label: "Type",
        type: "select",
        options: ["prefilter", "postfilter"],
        default: "prefilter",
      },
      { name: "script_desc", label: "Description", required: true },
      {
        name: "script_data",
        label: "Script",
        type: "textarea",
        required: true,
      },
      active,
    ],
  },
  containers: {
    kind: "containers",
    title: "Containers",
    description: "mailcow's containers as its watchdog reports them.",
    columns: [
      { field: "name", label: "Container", format: "mono" },
      { field: "state", label: "State" },
      { field: "started_at", label: "Started", format: "date" },
      { field: "image", label: "Image", format: "mono" },
    ],
  },
};
