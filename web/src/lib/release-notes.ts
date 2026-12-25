// The repository's documents outside docs/ that the Wiki shows. vite.config.ts,
// scripts/docs-bundle.mjs and scripts/search-static.mjs read this too, so it
// imports nothing.
export const rootDocs = ["README.md", "CHANGELOG.md"];

// repoPath is where a Wiki document is in the repository.
export const repoPath = (file: string) =>
  rootDocs.includes(file) ? file : "docs/" + file;

const intro = `# Release Notes

Every release, newest first. A release's own notes are written after it is built, so the newest one here can be the release before yours. **Help → What's New** has what matters most in the version you run.
`;

// releaseNotes is CHANGELOG.md as the Wiki shows it. The release job writes
// that file for the repository: its links lead to commits only maintainers
// can open, and its opening lines say how versions are chosen.
export function releaseNotes(changelog: string) {
  const text = changelog.replace(/\r\n/g, "\n");
  const first = text.search(/^## /m);
  return (
    intro +
    "\n" +
    (first < 0 ? "" : text.slice(first)).replace(
      / \(\[`[0-9a-f]{7,40}`\]\([^\s()]+\)\)/g,
      "",
    )
  );
}

// wikiText is a document's Markdown as the Wiki reads it.
export const wikiText = (file: string, markdown: string) =>
  file === "CHANGELOG.md" ? releaseNotes(markdown) : markdown;
