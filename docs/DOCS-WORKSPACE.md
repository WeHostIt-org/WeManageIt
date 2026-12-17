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
  - **Public**: everyone who signs in can read it, and it is marked for publishing as a public site once public docs sites are available. Nothing is published yet, and no page is ever public without a publishing step;
- an **owner**, who always has Admin rights. The creator owns a new space; the owner or an administrator can hand it to someone else;
- an optional **home page**, opened when someone opens the space. Without one, the space shows an overview of its top pages.

**Space Settings** changes these. **Move to Trash** (owner or administrator) takes the space and its pages out of the list; restore it from **Docs → Trash**.

## Pages

A space's pages form a tree, shown beside the page. **New Page** adds a page at the top or under another page. A page has a title and a **slug**, the last part of its address, made from the title and unique among its sibling pages.

**Reordering and moving.** Drag a page in the tree before, after or into another page. From the keyboard, a page's actions menu (the **…** button beside History) has **Move Up**, **Move Down** and **Move To…**, which picks the new parent and place. A page cannot move under itself, and pages nest at most 20 deep.

**Moving changes inherited rights.** A page inherits the rights set on the pages above it. A move that changes those inherited rights for anyone needs **Admin** on the page and on the new place, and a move never gives you more access to the page than you had before. Reordering under the same parent needs only **Edit**.

**Addresses keep working.** When a page is renamed (a new slug) or moved, its old address, and the old addresses of the pages under it, are kept and lead to the page's new place.

**Trash.** **Move to Trash** takes a page and every page under it to **Docs → Trash**. **Restore** brings them all back under their old parent, with a new slug if the old one was taken in the meantime. To restore a page you need **Edit** on every page that went to the trash with it, which is also what the trash lists for you.

When the page above it is in the trash too, the page does not come back on its own, since it would leave that page's rights behind. The trash offers two choices instead: **Restore With Its Parents** brings back the pages above it as well, and **Choose a Place** restores it somewhere else. Choosing a place shows the rights the page inherits now and the rights it would inherit there, and follows the rules of a move.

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
- **Visual**: edit the page as it looks. Only the blocks you change are turned back into Markdown; every other block keeps its exact text. A block this view cannot turn back into the same Markdown (for example a list item holding a code block, or a code block or diagram) is shown framed and read-only, with **Edit In Write**, which opens Write with that block selected. Pasted and dropped content is taken in as plain text.

The toolbar and shortcuts add headings, **bold** (Ctrl+B), *italic* (Ctrl+I), strikethrough, inline code (Ctrl+E), links (Ctrl+K), bulleted, numbered and task lists, quotes, callouts, tables, code blocks, Mermaid diagrams and dividers. **Ctrl+S** saves. On a Mac, use Cmd for Ctrl.

What pages support:

- tables, task lists (`- [ ]` and `- [x]`) and strikethrough;
- code blocks with syntax highlighting (` ```bash `);
- **callouts**: a quote starting with `[!NOTE]`, `[!TIP]`, `[!IMPORTANT]`, `[!WARNING]` or `[!CAUTION]`;
- **Mermaid diagrams** in a ` ```mermaid ` block, drawn as a picture;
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

A live block shows current data from WeManageIt on a page: an **Inventory Asset**, an **Uptime Check** (its status, response time and uptime, with a chart of the last 24 hours), an **SLO** from Observe (target, achieved and error budget left), a **Runbook**, an **Action**, a **Flow** or a **Recovery Plan**. Add one with **Live Block** in the editor's toolbar: choose the kind and give the item's ID. In the page's text it is a code block:

````markdown
```live
runbook 6f1c0d7e-…
```
````

Only a block exactly like this is live: it starts at the beginning of a line (not indented, not in a quote or a list), with ```` ``` ```` or `~~~` and the word `live` alone, and its first line is a kind (`asset`, `monitor`, `slo`, `runbook`, `action`, `flow` or `recovery-plan`, in lower case) and an ID, with nothing else in it. Any other block, such as a code sample in a language called `live`, stays an ordinary code block, so a page or draft is never refused for one.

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

The search box beside a page searches its space. Either way, search lists only pages you may read, up to 50 of them.

## Settings

**Docs → Settings** (administrators change it; everyone can read it):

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

## AI Clients

An [AI client](MCP.md#read-tools) with the **Docs Spaces** domain may list spaces, search pages and read a page, only through the space and page rules as the person it acts for, and only where the [AI permission rules](AI.md#permissions) allow the Spaces page (`read.personal` for page text). Secrets in pages are masked. AI clients cannot write, move or delete pages. Restricted spaces stay away from cloud models: an AI client (whose model WeManageIt cannot see) and the assistant on a cloud provider never see them in lists or search results, and their pages are refused; only the assistant on a local provider reads them, as the person. AI clients and the assistant cannot use live blocks or page actions (running a block, making a Runbook from a page).

## Tenants

Spaces and pages belong to their tenant and are never visible from another. The Docs workspace is not yet opened to tenants; see [Tenancy](TENANCY.md).

## API

Everything here is in the API under `/api/docs` (see the [API reference](API.md)): spaces, the page tree, pages, templates, versions, drafts, rights, attachments, properties, aliases, backlinks, link checks, tags, search, recent searches, live blocks, linked assets, Runbooks made from pages and the trash.
