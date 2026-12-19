# Migrating from Wiki.js

This guide moves a Wiki.js wiki into the [Docs workspace](DOCS-WORKSPACE.md). An import never changes the wiki itself, can be repeated as often as needed while both run side by side, and can be undone.

## 1. Plan the Spaces

Each import goes into one space. A wiki with public and internal pages usually becomes two or more spaces:

- an **internal** space, which every signed-in person may read;
- a **restricted** space for pages only some people may read, with rules for its groups (see Rights in the [Docs workspace](DOCS-WORKSPACE.md)).

Docs has no anonymous readers. Pages the wiki showed to guests become pages every signed-in person may read.

Create the spaces first. You need to administer a space to import into it.

## 2. Choose a Source

| Source | Use it when | What it brings |
| --- | --- | --- |
| Wiki.js API | The wiki is still running and you have an administrator's API key. | Pages, titles, tags, authors, publication state, uploads, which pages guests may read, and, with **Bring Earlier Versions**, each new page's earlier versions. |
| Git Repository | The wiki uses Git storage and that repository is in WeManageIt's Git integration. | Pages, titles, tags, publication state and uploads kept in the repository. |
| Archive | You have a copy of the Git storage folder or a Markdown export. | The same as Git Repository. |

Only the API says which pages guests may read. Pages from Git storage and archives all import as private, and you open them up afterwards.

For the API, store the key as a [Credential](CREDENTIALS.md) of the Bearer Token type, with the wiki's host as its only allowed host. In Wiki.js, create the key under Administration, API Access. The key stays in the Credential: the page never shows it, and Core sends it only to that host.

## 3. Preview

Open the space, choose **Import Pages**, then **New Import**. Pick the source, the folder that holds the wiki (empty when it is at the top) and the language (such as `en`) when the wiki has several. For the API, tick **Bring Earlier Versions** to give each new page its history from the wiki (the newest 25 versions; versions that look like they hold a secret are left out). Do it on the first import: pages that exist already get no earlier versions. **Read Source** reads it in the background. Then check the preview:

- **To Create** and **To Update**: what the import will write.
- **Private**: pages that will be for the space's administrators only.
- **Possible Secrets**: pages holding what looks like a key, token or password. Only the kind of secret and its line are shown. Remove the secret in the wiki or after the import.
- **Not Carried Over**: scripts, embedded frames and forms, links that are not to the web, mail or the wiki, other languages, and files that could not be read safely. Each issue is named with its page.

**Download Report** gives the whole list as a CSV file.

## 4. Import

**Start Import** writes the pages, in small steps that carry on after a restart. Pages keep their place in the tree. Links between them and to uploads point at the new pages, and old addresses that changed are kept as aliases. Pages written in the visual editor are converted to Markdown, so check their layout.

When the import is done, **Download Redirect Map** gives each old address with its new one. Use it to redirect the wiki's old addresses at your web server.

## 5. Open Up and Check

1. Review the private pages and give them rules, or move them to the space they belong in.
2. Use **Check Links** in the space for links that lead nowhere.
3. Look at pages that were converted from the visual editor.

## Importing Again

Run the same import again to bring in what changed in the wiki since the last one. A page changed in the wiki is updated, unless it was also changed here; then it is kept as it is and reported. New wiki pages are created. Nothing is duplicated. A page the wiki now keeps from guests becomes private here too.

## Undoing

**Undo Import** puts back what the import changed:

- pages it created go to the trash, where they can be restored;
- pages it updated get their earlier text and tags back, as a new version;
- pages changed here since the import are kept, and the dialog lists them.

Any administrator of the space can undo an import for 30 days after it finished.

## Keeping a Repository in Step

After the move, **Git Sync** can keep a space and a repository folder in step as Markdown files. Restricted pages stay out of the repository unless an instance administrator chooses otherwise. See Git Sync in the [Docs workspace](DOCS-WORKSPACE.md).
