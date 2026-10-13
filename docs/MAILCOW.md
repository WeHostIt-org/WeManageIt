# Mailcow

WeManageIt manages [mailcow-dockerized](https://mailcow.email) servers through mailcow's API: every object the API reads and changes, tools mailcow's own interface lacks, and **linked mailboxes**, which show one mailbox's folders inside another (the master) and let the master send as it.

It is the first plugin built for the plugin marketplace. Until WeManageIt can install plugins, it ships built in: its manifest is [`plugins/mailcow/plugin.toml`](../plugins/mailcow/plugin.toml), its backend `internal/modules/mailcow` and its page `web/src/modules/mailcow`. `TestManifest` keeps the three in step.

## Connect a server

1. In mailcow, open **System → Configuration → Access → API**, enable the **read-write** API and add WeManageIt's address to the allowed networks. When WeManageIt reaches mailcow over a private network (such as NetBird), allow that address.
2. In WeManageIt, open **Integrations → Mailcow**. Until a connection test succeeds, the page shows only the setup panel.

| Field | Value |
|---|---|
| Address | mailcow's HTTPS address, such as `https://mail.example.org`. The certificate must be valid for this name |
| API key | The read-write key. It is sealed in the vault and never shown again; leave it empty when editing to keep it. A read-only key fails the test |
| Connect address | Optional host or IP, with an optional port, dialled instead of the address's host, such as the mail server's NetBird IP `100.111.68.183`. TLS still checks the certificate for the address's own name, like `curl --resolve` |
| Server running mailcow | The WeManageIt server (agent) that runs mailcow. Needed for linked mailboxes only |
| Dovecot service | The Compose service (or container name) of Dovecot, `dovecot-mailcow` by default |
| Reconcile links every | Hours between re-applying every link, 1–168, default 24; 0 never |

**Save and test** reads mailcow's version, makes sure the key can change things and, when a server is chosen, runs `doveadm mailbox list` in its Dovecot container. Several servers can be connected; the page has a switcher when there is more than one.

## The page

Sections are tabs, as the manifest declares them. A section holding several kinds of object has a row of buttons to switch between them. The location keeps the section, sub-section, search and server, such as `#Mailcow/mailboxes?q=alice`, so it can be shared and survives a refresh.

| Section | What it holds |
|---|---|
| Overview | Version, counts, containers, and what needs attention: stopped containers, failed links, mailboxes at 90% of their quota, queued mail. Anything that cannot be read is named, not counted as zero |
| Domains | Domains (quotas, limits, relayhost, DKIM on creation), alias domains, domain templates, domain footers, and **Check DNS** |
| Mailboxes | Mailboxes (quota use, last logins, send-as list, protocol access), app passwords, spam score and last logins per mailbox, mailbox templates |
| Linked mailboxes | See below |
| Aliases | Aliases and spam (time-limited) aliases |
| Routing | Sender-dependent transports (relayhosts such as smtp2go), transport maps, TLS policy maps, BCC maps, recipient maps, forwarding hosts |
| Quarantine | Held messages; release, learn as ham, delete |
| Queue | Postfix's queue; deliver, hold, release, delete |
| Logs | Postfix, Dovecot, SOGo, Rspamd history, netfilter, autodiscover, watchdog, ACME, API, rate limiting, UI, SASL and cron logs, searchable |
| Security | Fail2ban, DKIM keys, domain and mailbox allow/block lists, rate limits, password policy, administrators, domain administrators, OAuth2 clients, identity provider |
| Rspamd | Settings maps, Sieve filters and global filters, actions and presets |
| Sync jobs | imapsync jobs |
| Tools | CSV import, password reset, DNS check, API console |

Lists have search, select-all and bulk actions. **Add** and **Edit** open forms in mailcow's own attribute names; **Edit as JSON** sends any attribute the form does not show. Editing several mailboxes or aliases at once saves only the fields changed. Deleting a domain or mailbox asks for its name (or the number of items) again, because it deletes the mail too. Settings and status objects show their fields and an **Edit** JSON editor.

Kinds the page has no form for still list, with their first fields, and the **API console** calls any path below `/api/v1/`: `get/` paths read; `add/`, `edit/` and `delete/` paths change mailcow and are recorded in Activity.

mailcow answers changes with HTTP 200 and a list of messages; WeManageIt treats any `danger` or `error` message as a failure and shows mailcow's messages.

## Linked mailboxes

A linked mailbox stays a real, separate mailbox with its own address, password and storage. Linking it to a master mailbox:

1. shares every folder of the linked mailbox with the master through Dovecot ACLs (`doveadm acl set`), with **full** rights (lookup, read, write, write-seen, write-deleted, insert, post, expunge, create, delete) or **read** (lookup, read), then `doveadm acl recalc`;
2. subscribes the master to each folder as `Shared/<linked>/<folder>`, so it appears in the master's account;
3. with **send-as**, adds the linked address to the master's sender ACL (*Allow to send as*). mailcow's API replaces the whole list on every edit, so WeManageIt reads it, adds the address and writes it back, and the mailbox editor keeps linked addresses when it saves the list.

Unlinking reverses all three; both mailboxes and their mail stay. Saving a link again changes its rights or send-as. Links go one way, need both addresses to be mailboxes (an alias cannot be linked: delete it and create a mailbox with the same address), and are removed when either mailbox is deleted through WeManageIt.

mailcow has no concept of a link, so WeManageIt's database keeps them. Changes are applied by `mailcow.links` executions, one per server at a time: an execution applies every pending change, including ones made while it runs, and a change made while one runs is picked up by it or by the background loop within five minutes. **Reconcile** (and each server's schedule) re-applies every link, which shares folders created since and restores rights changed in SOGo. Each link shows its status (applying, linked, failed with the error, unlinking), the folders shared and when it was last applied; the folder button reads, live from Dovecot, the rights the master has on each folder and whether it is subscribed.

The doveadm commands run without a shell, through the agent of the chosen server, in the running container of the Dovecot service: `mailbox list`, `batch` with `acl set`/`acl delete` or `mailbox subscribe`/`unsubscribe`, `acl recalc` and `acl get`. The environment's container security settings apply. WeManageIt never gets general shell access to the mail server. Executions run as the administrator who requested them; scheduled reconciles run as the administrator who last saved the server.

**Creating** a mailbox from the link dialog generates a password and shows it once, for adding the mailbox as its own account on phones.

How clients show links:

- **SOGo**: the linked mailbox's folders appear in the master's mail view; with send-as, the address is in the From list (or add it under Preferences → Mail → IMAP Accounts → Identities).
- **Thunderbird**: folders appear under *Shared* in the master's account. Add each address with *Manage Identities* (same SMTP login), and turn on *Check this folder for new messages* on each shared Inbox for notifications.
- **Phones and Outlook**: most IMAP clients there do not show shared namespaces; add the linked mailbox as its own account.

## Tools

- **Import CSV**: a header naming `email` (required), `name`, `quota` (MiB), `password`, `active` and `force_pw_update`; up to 500 rows. **Check** reports each row (ready, exists, failed) without creating anything. Rows without a password get a generated one, shown once in the results.
- **Reset passwords**: a new generated password on each of up to 200 mailboxes, optionally required to change at next login; type the number of mailboxes to confirm. The passwords are shown once.
- **DNS check**: for a domain, using WeManageIt's resolver: MX; SPF, and whether it matches the domain's relayhost (an SPF record that only includes a relay while the domain has no relayhost fails at receivers, because mail goes out directly); mailcow's DKIM key, including a value pasted inside another; DMARC; `autodiscover` and `autoconfig` (often caught by a proxied wildcard record); the `_autodiscover._tcp` SRV record; and the mail host's reverse DNS. Each is OK, check or wrong, with a hint.
- **API console**: any mailcow API call, as above.

## API

Every operation is in the OpenAPI document under `/api/mailcow`: servers and their test, `kinds` (the catalog of object kinds with their API paths and logs), `resources/{kind}` (list, add, `edit`, `delete`), `logs/{log}`, `call`, `dns/{domain}`, `import/mailboxes`, `mailboxes/passwords`, and `links` (list, link, unlink, `reconcile`, `folders`). All are administrator-only.

## Limits

- mailcow sends no events; WeManageIt reads mailcow when a page opens and reconciles links on a schedule.
- mailcow's API changes between releases; the catalog follows `json_api.php` and the API console covers what it does not.
- Sender ACLs need a mailcow release whose `get/mailbox/{username}` returns `sender_acl`; with an older one, send-as links fail with a message saying so, and sharing still works.
- Removing a server from WeManageIt forgets its links but leaves their ACLs, subscriptions and send-as in place; unlink first to remove them.
- Live acceptance against a real mailcow server is tracked as `MAILCOW-LIVE`.
