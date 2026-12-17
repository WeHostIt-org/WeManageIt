# Docs workspace

The Docs workspace holds the pages your team writes: runbooks in prose, how-tos, onboarding notes, service documentation and customer-facing guides. Pages are grouped in **spaces**, each with its own owner, icon, visibility and rights. Every page is Markdown, keeps every version, and goes to a trash you can restore from; nothing is deleted for good.

Open it from the workspace switcher: **Docs → Spaces**. **Docs → Trash** and **Docs → Settings** sit beside it.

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
- **images**: paste or drop an image into the editor, or use the Image button, to store it with the page (PNG, JPEG, GIF or WebP, up to the size in Settings, and at most 20,000 pixels a side and 40 megapixels). The images of one page and of one space are also capped in all (see Settings). Images at other addresses show as links and are never loaded, so a page cannot track its readers.

Pages are untrusted text: HTML in a page is shown as text, links with other schemes (such as `javascript:`) are shown as plain text, and diagrams are drawn as pictures that cannot run anything.

**Change note.** Add an optional note when saving; it shows in the page's history.

**Drafts.** While you edit, a draft is saved for you every few seconds (see Settings). It is yours alone. If you leave without saving, the page offers **Restore Draft** or **Discard Draft** the next time you edit it. If someone saved the page after your draft began, restoring it merges your draft with their save, as when two people edit at once, so their changes are kept. Saving the page removes the draft.

**When two people edit at once.** Each save says which version it was made from. If someone saved the page while you were editing, nothing is overwritten: the editor merges their changes with yours and asks you to check before saving again. Where you both changed the same lines, both versions are shown between `<<<<<<<`, `=======` and `>>>>>>>` markers; keep what you want and remove the markers. A page with markers left in cannot be saved.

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

The search box on **Spaces** searches every space you can read; the one beside a page searches its space. It matches titles and text and lists only pages you may read, up to 50 of them, newest changes first, with titles that match before text that matches.

## Settings

**Docs → Settings** (administrators change it; everyone can read it):

- **Who Can Create Spaces**: everyone, Operators and Administrators (the default), or Administrators only;
- **New Spaces Start As**: Restricted (the default) or Internal. Public is never the default;
- **Largest Page**: 16 to 1536 KB of text (1024 by default);
- **Largest Image**: 1 to 20 MB (5 by default);
- **Images per Page**: 1 to 1024 MB in all (50 by default);
- **Images per Space**: 10 to 102400 MB in all (1024 by default), at least the images per page;
- **Draft Autosave**: every 2 to 120 seconds (5 by default).

## AI Clients

An [AI client](MCP.md#read-tools) with the **Docs Spaces** domain may list spaces, search pages and read a page, only through the space and page rules as the person it acts for, and only where the [AI permission rules](AI.md#permissions) allow the Spaces page (`read.personal` for page text). Secrets in pages are masked. AI clients cannot write, move or delete pages. Keeping restricted spaces from cloud models altogether is not built yet.

## Tenants

Spaces and pages belong to their tenant and are never visible from another. The Docs workspace is not yet opened to tenants; see [Tenancy](TENANCY.md).

## API

Everything here is in the API under `/api/docs` (see the [API reference](API.md)): spaces, the page tree, pages, versions, drafts, rights, images, search and the trash.
