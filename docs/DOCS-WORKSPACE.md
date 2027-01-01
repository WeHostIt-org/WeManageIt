# Docs workspace

The Docs workspace holds the pages your team writes: runbooks in prose, how-tos, onboarding notes, service documentation and customer-facing guides. Pages are grouped in **spaces**, each with its own owner, icon, visibility and rights. Every page is Markdown, keeps every version, and goes to a trash you can restore from; nothing is deleted for good.

Open it from the workspace switcher: **Docs → Spaces**. **Docs → Search**, **Docs → Trash** and **Docs → Settings** sit beside it.

The Docs workspace is separate from the built-in **WeManageIt Guide** (the Wiki, opened from the help menu), which is the product's own documentation and is read-only. The Spaces page links to it, and its pages never mix with yours.

## Spaces

**New Space** creates a space (by default Operators and Administrators may; see [Settings](#settings)). A space has:

- a **name** and a **key**, the short part of every page address in it (`#docs/<key>/<page path>`). The key is made from the name unless you type one, and does not change later;
- a **description** and an **icon**;
- a **visibility**:
  - **Restricted** (the default): only its owner, administrators and the people and groups its rights name can open it;
  - **Internal**: everyone who signs in can read it;
  - **Public**: everyone who signs in can read it, and it can have a [public site](#public-sites). No page reaches the site until it is published on its own;
- an **owner**, who always has Admin rights. The creator owns a new space; the owner or an administrator can hand it to someone else;
- an optional **home page**, opened when someone opens the space. Without one, the space shows an overview of its top pages.

**Space Settings** changes these. **Move to Trash** (owner or administrator) takes the space and its pages out of the list; restore it from **Docs → Trash**.

### In other workspaces

Infrastructure, Backup & Recovery and Security & Access can have a **Docs** tab of their own under [Related Activity](WORKSPACE-SWITCHER.md#related-activity). It lists the spaces whose settings name the workspace under **Also Show In**, and **All Workspaces** lists every space you may read. A space made in a workspace's tab names it from the start. This changes where a space is listed, never who may read it.

## Pages

A space's pages form a tree, shown beside the page. **New Page** adds a page at the top or under another page. A page has a title and a **slug**, the last part of its address, made from the title and unique among its sibling pages.

**Reordering and moving.** Drag a page in the tree before, after or into another page. From the keyboard, a page's actions menu (the **…** button beside History) has **Move Up**, **Move Down** and **Move To…**, which picks the new parent and place. A page cannot move under itself, and pages nest at most 20 deep.

**Moving changes inherited rights.** A page inherits the rights set on the pages above it. A move that changes those inherited rights for anyone needs **Admin** on the page and on the new place, and a move never gives you more access to the page than you had before. Reordering under the same parent needs only **Edit**.

**Addresses keep working.** When a page is renamed (a new slug) or moved, its old address, and the old addresses of the pages under it, are kept and lead to the page's new place.

**Trash.** **Move to Trash** takes a page and every page under it to **Docs → Trash**. **Restore** brings them all back under their old parent, with a new slug if the old one was taken in the meantime. To restore a page you need **Edit** on every page that went to the trash with it, which is also what the trash lists for you.

When the page above it is in the trash too, the page does not come back on its own, since it would leave that page's rights behind. The trash offers two choices instead: **Restore with Its Parents** brings back the pages above it as well, and **Choose a Place** restores it somewhere else. Choosing a place shows the rights the page inherits now and the rights it would inherit there, and follows the rules of a move.

**Download Markdown** saves the page as a Markdown file.

**Page properties.** **Page Properties** (in a page's actions menu, for people who may edit it) sets:

- an **owner**, the person who keeps the page up to date (anyone in your organisation; administrators of the space or page can pick anyone, others can pick only themselves or keep the owner it has);
- a **review-by date**. After that date the page says **Review Overdue**;
- up to 20 **tags**: lowercase words with hyphens, such as `on-call`. Tags show under the page title; select one to open **Docs → Search** with the pages of the space that carry it.

**Aliases.** **Page Aliases** (in the actions menu) lists a page's other addresses in its space, and people who may edit the page can add one, for example a short name to share. You cannot add an alias at an address that already leads to a page you can read. Pages you cannot see never decide that, so adding an alias tells you nothing about them: if a page you cannot see lives at the address, people who may read that page still reach it there, and everyone else reaches yours. Anyone who can see both pages is told in **Page Aliases**, on both pages. An alias is never taken over when a page is later renamed or moved; old addresses kept after a rename work the same way. A page has at most 20 aliases.

**On This Page.** A page with enough headings (3 by default, see Settings) lists them at the top; choose one to jump to it.

**Linked From.** Below a page, **Linked From** lists the pages that link to it, from any space, whether they use its current address, an old one or an alias. Only pages you may read are listed. **Attachments** lists the images and files stored with the page.

**Check Links.** **Check Links** (beside **New Page** in a space) lists the links between pages of the space that lead to no page you can open. A page moved to the trash, or one you may not read, counts as missing, so the report never tells you a hidden page exists.

## Writing

**Edit** opens the editor. Pages are Markdown, the only format a page is stored in, so they stay portable and comparable. The editor has four views:

- **Write**: the Markdown text;
- **Split**: the text beside a live preview;
- **Preview**: the page as readers see it;
- **Visual**: edit the page as it looks. Only the blocks you change are turned back into Markdown; every other block keeps its exact text. A block this view cannot turn back into the same Markdown (for example a list item holding a code block, or a code block or diagram) is shown framed and read-only, with **Edit in Write**, which opens Write with that block selected. Pasted and dropped content is taken in as plain text.

The toolbar and shortcuts add headings, **bold** (Ctrl+B), *italic* (Ctrl+I), strikethrough, inline code (Ctrl+E), links (Ctrl+K), bulleted, numbered and task lists, quotes, callouts, tables, code blocks, Mermaid diagrams and dividers. **Ctrl+S** saves. On a Mac, use Cmd for Ctrl.

What pages support:

- tables, task lists (`- [ ]` and `- [x]`) and strikethrough;
- code blocks with syntax highlighting (` ```bash `);
- **callouts**: a quote starting with `[!NOTE]`, `[!TIP]`, `[!IMPORTANT]`, `[!WARNING]` or `[!CAUTION]`;
- **Mermaid diagrams** in a ` ```mermaid ` block, drawn as a picture that opens larger when chosen, to zoom and move;
- **links** to web addresses (http, https and mailto, opened in a new tab) and to other pages of the space by their path: `backups` is a sibling page, `./steps` a page under this one, `../setup` a page beside the parent, `/start` a page at the top, and `#heading` a heading on this page;
- **images**: paste or drop an image into the editor, or use the **Image or File** button, to store it with the page (PNG, JPEG, GIF or WebP, up to the size in Settings, and at most 20,000 pixels a side and 40 megapixels). Every PNG and JPEG image is shown from a copy without its metadata (such as the place and time a photo was taken), large ones also smaller; the turn a camera records is kept, so photos show the right way up. The original stays, and **Attachments** below the page offers it to people who may edit the page, with a note that it may hold where a photo was taken. Images at other addresses show as links and are never loaded, so a page cannot track its readers;
- **diagrams** as SVG pictures, when Settings allow them. They are cleaned when stored: scripts, event handlers, embedded web content and links to other sites are taken out, and they are shown sandboxed. Draw a diagram in any tool that saves SVG and drop it in, or write it as a Mermaid block;
- **files**: drop a file or use the **Image or File** button to store it with the page and link to it. Only the file types Settings allow are taken, and the file must really be of its type (a program renamed to `.pdf` is refused). Files always download; they never open in the browser.

The images and files of one page and of one space are capped in all (see Settings). The same file stored twice is kept once, though it still counts toward each total. With a malware scanner set up, every upload is scanned first and anything it finds is refused. Files the scanner did not check (it could not be reached, or the file is larger than it checks) are kept only when Settings allow it and show **Not scanned**; by default only the person who added such a file and the page's administrators may download it. Settings can rescan them once the scanner is back.

Pages are untrusted text: HTML in a page is shown as text, links with other schemes (such as `javascript:`) are shown as plain text, and diagrams are drawn as pictures that cannot run anything.

**Change note.** Add an optional note when saving; it shows in the page's history.

**Drafts.** While you edit, a draft is saved for you every few seconds (see Settings). It is yours alone. If you leave without saving, the page offers **Restore Draft** or **Discard Draft** the next time you edit it. If someone saved the page after your draft began, restoring it merges your draft with their save, as when two people edit at once, so their changes are kept. Saving the page removes the draft.

**When two people edit at once.** Each save says which version it was made from. If someone saved the page while you were editing, nothing is overwritten: the editor merges their changes with yours and asks you to check before saving again. Where you both changed the same lines, both versions are shown between `<<<<<<<`, `=======` and `>>>>>>>` markers; keep what you want and remove the markers. A page with markers left in cannot be saved.

## Templates

**New Page** offers templates to start from: **Runbook**, **Incident Postmortem**, **Server Onboarding** (following the Servers screen: onboarding key, install command, approval, then checks, backups, Inventory and access), **Change Record** and **Customer FAQ**. A template only fills in the new page's text; edit it like any page.

## Live Blocks

A live block shows current data from WeManageIt on a page: an **Inventory Asset**, an **Uptime Check** (its status, response time and uptime, with a chart of the last 24 hours), an **SLO** from Observe (target, achieved and error budget left), a **Runbook**, an **Action**, a **Flow**, a **Recovery Plan** or an **IaC Project** (its branch, environments, last run and README, shown as text; [Infrastructure as Code](IAC.md#resources)). Add one with **Live Block** in the editor's toolbar: choose the kind and give the item's ID. In the page's text it is a code block:

````markdown
```live
runbook 6f1c0d7e-…
```
````

Only a block exactly like this is live: it starts at the beginning of a line (not indented, not in a quote or a list), with ```` ``` ```` or `~~~` and the word `live` alone, and its first line is a kind (`asset`, `monitor`, `slo`, `runbook`, `action`, `flow`, `recovery-plan` or `iac-project`, in lower case) and an ID, with nothing else in it. Any other block, such as a code sample in a language called `live`, stays an ordinary code block, so a page or draft is never refused for one.

What a live block shows is never stored with the page:

- each reader sees the item as they could open it themselves, with their own rights, never with the rights of whoever wrote the page. An item someone may not see, that does not exist or that could not be read shows the same **Not Available** to them;
- only a few fields are shown (a name, a status and some facts). Secrets, scripts, a check's settings and a step's inputs never are, and nothing a block shows reaches the page's versions, search or downloads;
- a page shows its first 20 live blocks; any more show as code. What a block shows is kept for 30 seconds for each reader (only in the browser: API keys and runs always read afresh), then read again. A person may ask for live blocks 60 times a minute.
- in an edition without the item's module (Runbooks, Observe, Status and so on), its blocks show **Not Available**.

**Running from a page.** A Runbook, Action or Flow block offers **Start Run** or **Run** to people who may run it, on the saved page (not in the editor's preview). You are asked to confirm, with the version that will run. It runs as you, through the same path as in its own screen, so your rights, its Approvals, change windows and step-up apply (if the operation needs you to confirm it's you, you are asked in the page), and the page cannot add inputs. If the item changed after you were shown it, or a Runbook was published again, the run is refused and you are asked to look again. The run names the page it started from in the audit trail. A person may start 10 runs a minute from pages.

**Public sites.** Live blocks never appear on a public site, whatever their kind: they show data only signed-in people with rights to it may see.

## Assets and Runbooks

**Linked Assets** (in a page's menu) links a page to Inventory assets: a service, a server, a database. Editors of the page may link only assets they can see themselves. The page is then listed under **Docs Pages** on the asset's page in Inventory, for people who may read both, and the page names the assets it is about under its title.

**Create Runbook From This Page** (in a page's menu) makes a Runbook draft from the page, in a workspace you choose. Headings start sections (a heading with nothing under it joins the next one), list items become steps and task items checks with **Done** and **Not Done**. Nothing is left out: all other text (lines under an item, paragraphs, code, tables, callouts) goes into the step it follows, text under a heading before any list becomes a step named after the heading, and text before any heading an **Overview** step. A Runbook holds at most 100 steps of 16 KB each and 256 KB in all, with titles of 120 characters; anything over that is cut at a whole character, and the dialog lists what was left out. Check its steps and publish it from Runbooks. Making it needs the right to create Runbooks in that workspace.

## History

**History** lists every version of a page with its author, time and note. Choose a version to compare it with the version before it or with the current page: added lines are marked + and removed lines −. **Restore This Version** makes that version's title and text the newest version; every version in between is kept.

## Rights

Who may do what is set per space and per page tree, from **Space Rights** (beside the space name) and **Page Rights** (in a page's actions menu). Each rule has:

- **Applies To**: Everyone, a group (from Identity & access), or a person;
- **Access**: **View** (read), **Edit** (write, move, trash and restore pages), **Admin** (also change rights and space settings) or **Deny**.

How rules combine:

- rules on a page apply to it and every page under it; rules on the space apply to every page. A page's rights dialog shows the rules it inherits;
- the strongest allow wins;
- **Deny** beats every allow, for everyone except the space owner, administrators and space admins;
- the space owner and WeManageIt administrators always have Admin;
- an Internal or Public space gives everyone View on top of its rules.

Someone who may read only some pages of a space sees the space with just those pages. Pages they may not read do not appear anywhere: not in the tree, search, history, breadcrumbs, links or downloads, and opening one by its address answers that it does not exist. When you may read a page but not a page above it, the page's address uses its ID instead of the hidden page's name.

Rights changes are recorded in **Activity** with the rules before and after.

## Search

**Docs → Search** searches every space you can read, or one space, for words, and can narrow to pages with given tags; tags alone list every page carrying them. Matches in a title count most, then tags, then the text. Words are matched in the search language from Settings, so with English, `owners` also finds `owner`, and as the start of longer words, so `back` also finds `backups`. Pages you cannot read are left out before results are counted, so they never push out pages you can. Write `"a phrase"` for words together, `or` between words for either, and `-word` to leave a word out. Matched words are shown underlined and bold in the text around them.

Pressing **Enter** or **Search** keeps the search in **Recent Searches**, your last 10, which only you see. **Clear Recent Searches** forgets them.

When an administrator has turned on the [Knowledge store](AI-ASSISTANT.md#knowledge-store), **Search by Meaning** finds pages by what they are about rather than their exact words. It searches the same pages you may read: each match is opened again as you, and one you cannot open, or that changed since it was indexed, is left out. It needs the Use AI right, runs when you press **Search** (not as you type) and is limited to 120 searches an hour. Embeddings are made inside Core or on a provider on your own network, never by a cloud provider. Pages are ranked by how close their words are to your search, so anyone who can write a page can influence where it ranks. AI helpers that answer from Docs (**Ask the Docs**, **Answer in Search**) leave out pages in restricted spaces when they use a cloud provider, in search results as well as in the Knowledge store.

The search box beside a page searches its space. Either way, search lists only pages you may read, up to 50 of them.

## Settings

**Docs → Settings** (administrators change it; everyone can read it). They apply to this workspace, except the malware scanner's address and limit, which are the whole installation's. Each section marks its [unsaved changes](ACCESSIBILITY.md#settings):

- **Who Can Create Spaces**: everyone, Operators and Administrators (the default), or Administrators only;
- **New Spaces Start As**: Restricted (the default) or Internal. Public is never the default;
- **Largest Page**: 16 to 1536 KB of text (1024 by default);
- **Largest Image**: 1 to 20 MB (5 by default);
- **Attachments per Page**: images and files, 1 to 1024 MB in all (50 by default);
- **Attachments per Space**: 10 to 102400 MB in all (1024 by default), at least the attachments per page;
- **Draft Autosave**: every 2 to 120 seconds (5 by default);
- **Search Language**: None (exact words, the default) or one of the languages offered. Changing it reads every page again in the background, in small batches; pages written meanwhile are read in the new language at once, and **Background Work** shows what is left;
- **Show On This Page From**: the number of headings, 0 to 20, from which a page lists them (3 by default; 0 never does);
- **Largest File**: 1 to 100 MB (25 by default), shown with the largest file the malware scanner checks;
- **Optimised Image Width**: 640 to 8000 pixels (2400 by default), with **Optimise Large Images** (on by default);
- **Allow SVG Pictures** (on by default);
- **File Types Pages May Hold**: PDF, text, Markdown, CSV, JSON, logs, ZIP and office documents by default; also gz, 7z and tar;
- **Malware Scanner**: the installation's ClamAV daemon. Only administrators of the whole installation set its `host:port` (empty, the default, turns scanning off) and **Largest File the Scanner Checks** (25 MB by default; match the daemon's own stream limit). It may be on your private network but never a cloud metadata, link-local or multicast address, and at most 1 KB of its answer is read. Tenants use the installation's scanner and cannot name one. **Refuse Uploads the Scanner Has Not Checked** (on by default) refuses uploads while the scanner cannot be reached and files larger than it checks; when off, such uploads are stored and marked **Not scanned**;
- **Who May Download Files Not Scanned**: their uploader and the page's administrators (the default), or everyone who may read the page;
- **Background Work** (administrators): what Docs still does on existing pages and files (search language, links, moving stored files, taking metadata out of older images), and **Rescan Files** for files the scanner has not checked.

## Imports, Git Sync and Exports

These are in the full WeManageIt edition, with the rest of Docs. Git sync also needs the Git integration.

### Importing a Wiki

A space's administrators can bring in the pages of a Wiki.js wiki with **Import Pages** in the space's tools. [Migrating from Wiki.js](MIGRATING-FROM-WIKIJS.md) walks through a whole move. An import reads one of three sources:

- **Archive**: a zip or tar.gz of the wiki's Git storage folder or its Markdown export, at most 256 MB.
- **Git Repository**: a repository of the Git integration that holds the wiki's Git storage. Core reads its files without checking it out, so no hooks, filters or submodules run.
- **Wiki.js API**: the wiki's address and a stored [Credential](CREDENTIALS.md) holding an administrator's API key. Requests go only through the Credential's allowed hosts, and the key never reaches the page. **Bring Earlier Versions** also reads each page's history, see below.

Reading runs in the background and ends with a preview. Nothing is written until you choose **Start Import**. The preview shows the following:

- what will be created or updated, what is unchanged since the last import, and pages changed here since then (which stay as they are);
- which pages import as private;
- what could not be carried over: dropped scripts, frames and forms, unsafe links, other languages, skipped files, and pages flattened because they were nested too deep.

Each issue is named with the page it belongs to. Nothing is left out without a note.

- **Rights**: rights are never wider than in the source. A page imports readable by the space's readers only when the Wiki.js Guests group may read pages at all (its permissions hold read:pages) and one of its page rules lets guests read that page. Every other page imports as private, for the space's administrators only, until someone opens it up: so does every page when the Guests group cannot be read or has no read permission, and when a rule cannot be judged the way Wiki.js does (a pattern rule). A folder page the import makes is private unless a page under it is readable. Importing again makes a page private when the source now holds it private, in the same step as its text. Rights from Wiki.js groups other than Guests are not carried over. Git storage and exports hold no rights, so their pages all import as private.
- **Secrets**: a page holding something that looks like a secret (a key, token or password) also imports as private. The preview and report name the kind of secret and its line, never its value. Remove the secret, then open the page up.
- **Content**: page titles, paths, tags, authors and publication state are kept. Pages written in the visual editor are converted from HTML to Markdown. Links between pages and to uploads are pointed at their new places.
- **History** (Wiki.js API, with **Bring Earlier Versions**): a page the import creates gets the newest 25 of its earlier versions from the wiki in its History, oldest first, with the wiki's author names (shown as `Wiki.js: <name>`, apart from people here) and dates; the text now is the last version. Links between imported pages point at their new places, as in the text now. An earlier version that looks like it holds a secret is left out whole, as is one larger than 1 MB (2 MB of HTML before it is converted) or past 4 MB for the page or 256 MB for the whole import; the preview names how many. The import keeps the versions apart from its preview and report, and drops its copy once the page is made. Pages that already exist here (imported before, or updated by this import) keep their own History and get no versions in front. Earlier versions are read by whoever may read the page now, like any version.
- **Files**: uploads go through the same checks and malware scanner as any other file. An upload no page shows is kept on a private Imported Files page.
- **Old addresses**: an old address that differs from the new one is kept as an alias. **Download Redirect Map** gives every old address with its new one, for a web server's redirects. **Download Report** lists every page and file with its plan, result and notes. Both are CSV files, and a cell that a spreadsheet would read as a formula starts with an apostrophe.

Imports can be repeated: each source page updates the page it became the first time, rather than making a copy. **Undo Import** works as follows:

- pages the import created go to the trash, where they can be restored;
- pages it updated get their earlier text and tags back, as a new version;
- pages changed since the import are kept and reported.

Any administrator of the space can undo an import, for 30 days after it finished; the undo runs with their rights. Rights the import added (a deny for a private page) stay, as they only narrow who reads.

Large wikis import in small steps that carry on after a restart. A tenant has at most three unfinished imports (reading, waiting with a preview, running or being undone), a person at most two, and together they hold at most 1 GB. A preview nobody starts expires after three days. Once an import finishes, fails, is cancelled or undone, its archive and the pages' text and files it read are cleared: the report, the redirect map and undo keep working from what remains.

Archives are treated as hostile:

- These are skipped and named in the preview: names that leave the folder, links, special files, encrypted entries, and entries that unpack more than 100 times their packed size.
- Archives inside the archive are kept as files and never opened.
- The total, each file and the number of files are capped as the archive unpacks, whatever its headers claim.
- An archive that unpacks to more than 100 times its own size is refused as a whole, even when every entry looks harmless on its own. Names deeper than 32 folders, or with a part longer than 255 characters, are skipped too.
- The upload is stored as it arrives and read one file at a time, so neither the upload nor the import holds the whole archive or everything it unpacks to in memory. Docs takes four archive uploads at once; more are asked to try again shortly. The stored copy is removed once the import has read it, or when the import is cancelled or fails.

### Git Sync

**Git Sync** in a space's tools keeps the space and a folder of a repository of the Git integration in step. Pages are Markdown files with front matter (`id`, `title`, `tags`): the page at `guide/setup` is `guide/setup.md`. A sync runs on its schedule (every 5 to 1440 minutes), or at once with **Sync Now**. **Preview Sync** says what a sync would change without changing anything. Each sync has a direction:

- **Push** writes the pages to the repository in one commit. Only files the sync wrote before, inside its folder, are replaced or removed, for example when a page moved or went to the trash. Files it only read, and other files of the repository, are left alone. A page whose text looks like it holds a secret (a key, token or password) is left out of the push and named in the report; its earlier file stays as it was.
- **Pull** reads the files back. A changed file becomes a new version of its page. A new file becomes a new page under the page of its folder. A file never replaces a page the sync has not written or read before: that is reported once as a conflict. A removed file never removes a page: it is reported.
- **Both Ways** pulls, then pushes.

When a page and its file both changed since the last sync, **When Both Sides Changed** decides which text wins. The other side's text stays in its own history: the page's versions, or the repository's commits.

The sync runs as the person who set it up, who must still administer the space and may still change the repository. Each run checks both; when they no longer may change the repository, the sync turns itself off and says why. It writes only pages they may edit. Setting it up needs the right to change the repository. A push or both-ways sync is refused for a repository that a Stack, site, build or other deployment uses, because the pages would land on the branch they deploy from: use a repository of its own, or only pull. **Sync Now** waits for a sync already running and can be used a few times in ten minutes.

Pages not every signed-in person may read stay out of the repository, because anyone who can read the repository would read them. This covers every page of a restricted space, and pages with a deny for anyone (everyone, a group or a person) on them, on a page above them or on the space. Only an instance administrator can include them, by typing the space's key to confirm. The choice is recorded with their name and shown in the dialog, and it is asked again when the repository, its branch or the folder changes.

A page that became restricted after it was pushed stays in the repository's history: the next push removes its file, but earlier commits still hold it. To purge it, rewrite the repository's history with your Git host's tools (for example a history filter that removes the file), then force-push and ask everyone with a copy to fetch it again.

Core never checks the repository out, so no hooks run. Only regular files are read, and links are never followed.

### Exports

Every export holds only what the person exporting may read: pages they may read, and the files on those pages they may download.

- **Space**: the **Export** menu in a space's tools downloads the space as a zip of Markdown files with front matter, or as a zip of static HTML pages with a contents page. The menu also opens the whole space laid out for printing, where the browser's Print command saves it as a PDF.
- **Page**: a page's menu adds **Download HTML** and **Print or Save as PDF** to **Download Markdown**.
- **Limits**: an export holds at most 5000 pages and 256 MB. Files are read one at a time as the zip is written. A person makes one export at a time, and a tenant three at once.
- **Addresses**: a page under a page the person may not read is placed by the pages they may read, so no hidden page's address shows in the export.
- **Safety**: HTML exports leave out raw HTML and scripts, and blank dangerous link addresses. Printed pages load nothing from outside Docs.

## Public Sites

A space whose visibility is **Public** can have a site that anyone can read without signing in. Its administrators set it up with **Public Site** in the space's tools; a page's menu offers **Publish on Public Site**, which opens the same dialog.

- **Address**: the site answers at `/pub/docs/<address>/` on this server. The address is 3 to 50 lowercase letters, digits and hyphens, and unique on the server.
- **Own host name** (optional): give a name such as `docs.example.com`, add the TXT record the dialog shows (`_wemanageit-docs.<name>` holding the site's token) and choose **Verify Host Name**. Core only reads the DNS record and never fetches the name. Point the name at Core through your reverse proxy, which also handles certificates and, if you want it, bot protection in front of the site. Until it is verified, the name is left alone: requests for it go on to whatever else answers there. A name is only served while the site is online and the space is Public. On the verified name only the site answers: the app, the API and sign-in are not found there. Core's own names, a tenant's domain, status page names, the File Share name and names under the website preview domain cannot be taken, and once a site has verified a name, status pages, File Sharing and tenant domains cannot take it either. An unverified name blocks no other site: the first site to verify it keeps it. A claim not verified within a week expires (**Claim Expired**); save the name again for a new token. Core checks every verified name again each day and stops serving it as soon as its TXT record is gone; it then has a week to be verified again.
- **Look**: a site title, an accent colour from a palette that keeps links readable (4.5:1 or more on white), and an optional plain-text footer. Every page shows the navigation of the published pages and a search box. Search finds only the text readers see on published pages, not what the site leaves out.
- **Readers**: anyone, anyone with a password, or **People Signed In to WeManageIt**. The password is stored hashed; a reader who types it gets a signed cookie for that site for seven days, attempts are limited per client and per site, and setting a new password signs every reader out.
- **Signed-in readers**: the site never reads WeManageIt's session itself. A reader without the site's cookie gets a **Continue** link to a sign-in page on WeManageIt. That page asks to sign in when they are not (with single sign-on where it is set up) and comes back afterwards; then WeManageIt checks that they belong to the site's tenant and may read the space, and sends them back with a ticket that works once, for a minute, on that site only (on every Core). A signed-in reader who opens the sign-in page is sent on with a ticket at once, without a further click: opening a link to that page from anywhere signs them in to the site they may already read. Each person gets at most 10 tickets a minute, and each site serves 300 people a minute (a person counts once a minute toward it, so a few accounts cannot use up a site's sign-ins). The site turns it into its own cookie for 12 hours; after that the reader is sent to WeManageIt again. On the site's own host name, the link goes to WeManageIt's public address (set in Settings), and this works when the site's name is on another domain than WeManageIt's: the sign-in page is on WeManageIt's own address, so WeManageIt's strict session cookie is never loosened. Each sign-in is audited as `docs.site.signin`. Changing the readers setting signs everyone out. Pages and files of a site behind a password or sign-in are sent as private and never stored by shared caches. Someone who leaves or loses access keeps reading until their cookie runs out, at most 12 hours.
- **Search engines**: each page carries a description and, on a verified host name, its canonical address. `robots.txt` and `sitemap.xml` list only published pages. **Ask Search Engines Not to List the Site** (and a password) turns both off and marks every page noindex. On this server's own address, the server's robots rules still apply.
- **Site Online** turns the whole site on or off at once.

### Route Through

Instead of making the reverse proxy route or DNS record for an own host name by hand, an instance administrator who also administers the space can let a plugin make it. A plugin connection is offered under **Route Through** when its plugin contributes site routes (plugin API 17) and an instance administrator made the connection; a workspace's own connections are never offered.

- **Route Through**: the connection that makes the route, or **Nothing, I Make the Route Myself** (the default).
- **Send Readers To**: this server's address as the proxy or DNS host reaches it, such as `https://wmi.example.com`: an `http` or `https` address with no path, whose host is a name of letters, digits and hyphens or an IP address, with a port from 1 to 65535 if any, and not the site's own host name. Empty uses the server's public address, and follows it. Any address the plugin's connection can reach is accepted, so an instance administrator can publish an internal address this way: give only WeManageIt's own.
- The route is made only once the host name is verified, the site is online and the space is Public. It is taken away when any of these stops, when the host name changes, or when you choose another connection or **Nothing**; the old route is always removed before a new one is made. Changing only **Send Readers To** changes the route in place. The dialog shows what the plugin made, or why it could not; a failed attempt is tried again after 15 minutes. Core records the host name and connection before each attempt, so whatever a failed attempt left is removed later through the same connection.
- Each background change asks the Change Calendar first (kind `docs.site.route`, class Other changes): during a freeze the site shows that it waits, and the change is tried again after 15 minutes. Each plugin call has 30 seconds, and the route work runs after the rest of the Docs background work.
- **Cache the Site at the Provider** is offered when the plugin can do it (Cloudflare can). The provider then answers readers from its own cache. Core marks pages, files and the sitemap of the site with `CDN-Cache-Control`, on the site's own host name only, never search results and never a site behind a password or sign-in. Browsers still ask each time. Core clears the provider's copies in the background as soon as anything readers see changes: a page published or unpublished, the site's settings, or who may read a page. If clearing fails, the dialog says so, Core tries again after a minute, and a copy lasts ten minutes at most. Each clearing is audited as `docs.site.route.purge`.
- **Check for Bots and Limit Requests** is offered the same way. What it does is up to the plugin: Cloudflare shows visitors it does not trust a check that most browsers pass by themselves, lets known search engines through, and blocks an address for 10 seconds after 100 requests in 10 seconds. Scripts and feed readers that cannot pass the check are kept out too. Core's own limits stay on.
- **Forget Route** (with a recent sign-in) is for a route whose removal keeps failing, such as when the plugin was uninstalled or its connection deleted: Core stops keeping the route, clears **Route Through**, and says what the plugin may have left at the proxy or DNS host, which you then remove there yourself.
- What the route is depends on the plugin. The Cloudflare plugin makes a proxied DNS record, the Pangolin plugin an HTTP resource open to readers. Either changes or removes only what it made itself, and refuses a host name that already has a route someone else made. Both are unverified against live services so far.

Certificates stay with the proxy or DNS host. Saving the choice is recorded in the audit log as `docs.site.route`; each background change as `docs.site.route.apply` or `docs.site.route.remove`, with its outcome, host name and connection, for the administrator who saved the choice; **Forget Route** as `docs.site.route.forget`.

### Publishing

Pages are published one at a time, from the dialog's page list. **Publish** takes the page as it is now (stable), with its title and address part; later edits are drafts that readers do not see until you publish again. If the page changed while you were reviewing it, publishing is refused, so you always publish what you checked. **Unpublish** takes a page off at once.

The list shows, for each page, the link audit: what the site will leave out or show as plain text. These never reach a site:

- links to pages that are not published, to other spaces, into WeManageIt (the app, the API or this server's names) and addresses with a user name or password: their text stays, the link goes;
- live blocks and HTML written in the page;
- files that the published revision of a page does not show, and files the malware scanner has not found clean.

Images and files of a published page are served from the site itself, as Docs shows them (without where a photo was taken).

A page's address on the site is made of its own address part and those of the published pages above it, as they were when each was published. A page above it that is not published is left out of the address, so its name never shows; a page renamed since it was published keeps its old address until it is published again.

### What Readers Never See

Each request checks the site, the space and the page again, so a change takes effect on the next request:

- drafts, history, backlinks and page rights;
- pages in the trash, pages with a deny for anyone on them or above them, and every page once the space is no longer Public;
- anything from search but published pages.

Pages are rendered once per revision and kept until anything is published, unpublished or the pages readers may see change. Responses carry a validator for conditional requests and ask browsers and proxies to check back each time, so nothing stale is kept outside Core, unless an administrator lets [the provider keep copies](#route-through). Each client (an IPv6 /64 counts as one) may make a limited number of requests a minute per site. Search results are never listed by search engines.

The site's pages run no scripts: they load styles of their own and images from the site only, and may not be framed.

## Comments and Watching

Below every page, under **Comments**, anyone who may read the page can comment, and answer a comment (one level of answers). Answers go only to comments that were not deleted. Authors edit their own comments; the earlier text is kept, and the page's administrators see it under **Earlier Versions** (a comment can be edited 50 times). Authors and the page's administrators delete comments. A deleted comment keeps its place in the thread and says who deleted it; its text is no longer shown. A comment is at most 4,000 characters, a page holds at most 1,000 comments, and a person may post 30 a minute (counted in the database, so the limit holds however many Core nodes run).

- **Mentions**: write `@username` to tell someone of your organisation (or tenant). They get a notification in their inbox only if they may read the page; otherwise nothing is sent, and the author is not told either way. A person is told of at most 20 mentions an hour.
- **Watch Page** sends a notification of new comments (comments that arrive together come as one notification, such as **3 new comments on Backups**) and, at most every 15 minutes, of changes to the page. Every watcher who may read the page is told, however many there are. Commenting on a page watches it. **Stop Watching** always works, even for a page you can no longer open.

Notifications are sent by Docs' background work just after the comment or change is saved. Each is decided when it is sent, with the person's rights as they would have them signing in at that moment: inside a tenant nobody counts as an instance administrator, and only active people of the organisation or tenant are told. A person who may not read the page at that moment is never told about it.

Comments stay with the page in WeManageIt: they are not part of exports, Git sync, search, Knowledge or public sites.

## Page Health

**Page Health** in a space's tools lists the pages of the space that need care. Only pages you may read are checked and listed:

- **Review Overdue** and **Review Due Soon** (within 14 days), from each page's review-by date, with the longest overdue first;
- **No Owner**: pages without an owner;
- **Orphaned**: top-level pages with no subpages that no page you can read links to (the space's home page never is);
- **Mention Decommissioned Hosts**: pages that name a host [Inventory](INVENTORY.md) lists as removed, retired or disposed. Inventory is read as you, so only hosts you may see count;
- **Dead Runbook Links**: pages with a Runbook block that leads to no runbook you can open, whether it was deleted or is hidden from you.

The report checks at most 2,000 pages, 500 decommissioned host names and 50 runbooks; when Inventory does not answer, or a limit is reached, the report says what was not checked. A person can ask for it 10 times a minute.

### Weekly Digest

Once a week, every page owner whose pages are past their review-by date, or reach it within seven days, gets one notification listing them (up to 15, then how many more). Only pages the owner may still read are listed, and an owner who may read none of them gets nothing.

Comments, watching, Page Health and the digest are in the full WeManageIt edition, with the rest of Docs.

## AI Clients

An [AI client](MCP.md#read-tools) with the **Docs Spaces** domain may list spaces, search pages and read a page, only through the space and page rules as the person it acts for, and only where the [AI permission rules](AI.md#permissions) allow the Spaces page (`read.personal` for page text, which also decides Docs passages from the Knowledge store, Search by Meaning and AI helpers that read Docs). Secrets in pages are masked. AI clients cannot write, move or delete pages. Restricted spaces stay away from cloud models: an AI client (whose model WeManageIt cannot see) and the assistant on a cloud provider never see them in lists or search results, and their pages are refused; only the assistant on a local provider reads them, as the person. AI clients and the assistant cannot use live blocks or page actions (running a block, making a Runbook from a page).

## Tenants

Spaces and pages belong to their tenant and are never visible from another. Members of a tenant have Docs of their own on the tenant's **Docs** page, with **Spaces**, **Trash** and **Settings**:

- Operators create spaces, and Tenant Owners and Tenant Admins administer every space and the settings, as administrators do on the platform. Viewers read internal spaces and whatever a rule opens to them, and write where a rule lets them.
- Rules name the tenant's own [groups](TENANTS.md#groups) and members, and nobody else.
- Mentions, comments and watched pages reach people's notifications in that tenant.
- Only Tenant Owners and Tenant Admins turn on a [public site](#public-sites). It shows the logo, icon and light accent colour from the tenant's **Branding**, also on its password and sign-in pages; **Accent Colour** offers the palette instead of **From Your Branding**. The site is not found once the platform archives the tenant or withholds its Docs section.
- The malware scanner is the installation's. Your provider can limit how many bytes of files the tenant keeps (**Docs File Storage**, [quotas](TENANTS.md#plans-quotas-and-usage)).
- Live blocks, linked assets, Runbooks from a page, imports, Git sync and Route Through work with the platform's own modules, so they do not exist inside a tenant. A live block shows there as the code it is.

## API

Everything here is in the API under `/api/docs` (see the [API reference](API.md)): spaces, the page tree, pages, templates, versions, drafts, rights, attachments, properties, aliases, backlinks, link checks, tags, search, recent searches, live blocks, linked assets, Runbooks made from pages, imports, Git sync, exports, public sites, page health, comments, watching and the trash.
