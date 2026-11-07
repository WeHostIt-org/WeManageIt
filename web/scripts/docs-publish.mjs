// Commits the docs bundle (scripts/docs-bundle.mjs) into the website's
// repository, so its wiki/ folder is exactly the bundle: new files are
// created, changed ones updated and ones the bundle no longer has deleted,
// in one commit through the GitLab Commits API. The release pipeline runs
// it after each release (publish-docs in .gitlab-ci.yml; docs/RELEASES.md).
//
//   WEBSITE_DOCS_TOKEN    a project access token on the website repository
//                         with api scope; without it nothing is published.
//   DOCS_PUBLISH_DRY_RUN  1: print the planned actions and call nothing that
//                         writes (the wiki/ tree is still listed when the
//                         token is set, so the plan is the real one).
//   VERSION               the release, for the commit message.
//   DOCS_BUNDLE_DIR       default dist/docs-bundle.
//   WEBSITE_PROJECT, WEBSITE_BRANCH, WEBSITE_DIR
//                         default wehostit_staff/wemanageit-website, main,
//                         wiki.
//   CI_API_V4_URL         GitLab's API (set in CI); default
//                         https://git.wehostit.org/api/v4.
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const env = process.env;
const api = (env.CI_API_V4_URL || "https://git.wehostit.org/api/v4").replace(
  /\/$/,
  "",
);
const project = env.WEBSITE_PROJECT || "wehostit_staff/wemanageit-website";
const branch = env.WEBSITE_BRANCH || "main";
const dir = (env.WEBSITE_DIR || "wiki").replace(/^\/+|\/+$/g, "");
const bundle = path.resolve(
  env.DOCS_BUNDLE_DIR || path.join(web, "dist", "docs-bundle"),
);
const token = env.WEBSITE_DOCS_TOKEN || "";
const dryRun = env.DOCS_PUBLISH_DRY_RUN === "1";

const manifestFile = path.join(bundle, "manifest.json");
if (!fs.existsSync(manifestFile)) {
  console.error(`No docs bundle at ${bundle}; run npm run docs:bundle first.`);
  process.exit(1);
}
const manifest = JSON.parse(fs.readFileSync(manifestFile, "utf8"));
const version = (env.VERSION || manifest.version).replace(/^v/, "");
const message = `Update docs to WeManageIt v${version}`;

if (!token && !dryRun) {
  console.log(
    "WEBSITE_DOCS_TOKEN is not set, so the docs are not published to " +
      `${project}. Add it as a masked, protected CI/CD variable (a project ` +
      "access token on the website repository with api scope).",
  );
  process.exit(0);
}

// The bundle's files, by their path in the website repository.
function walk(d, rel = "") {
  const found = [];
  for (const e of fs.readdirSync(d, { withFileTypes: true })) {
    const r = rel ? `${rel}/${e.name}` : e.name;
    if (e.isDirectory()) found.push(...walk(path.join(d, e.name), r));
    else found.push(r);
  }
  return found;
}
const local = new Map(
  walk(bundle)
    .sort()
    .map((r) => [`${dir}/${r}`, fs.readFileSync(path.join(bundle, r))]),
);

const enc = encodeURIComponent;
async function call(method, route, body) {
  const res = await fetch(`${api}/projects/${enc(project)}${route}`, {
    method,
    headers: {
      "PRIVATE-TOKEN": token,
      ...(body ? { "Content-Type": "application/json" } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (!res.ok && res.status !== 404) {
    const text = await res.text();
    throw new Error(`${method} ${route.split("?")[0]}: ${res.status} ${text}`);
  }
  return res;
}

// remote lists the blobs under dir with their git object ids; an empty or
// missing folder is an empty map.
async function remote() {
  const blobs = new Map();
  for (let page = "1"; page;) {
    const res = await call(
      "GET",
      `/repository/tree?path=${enc(dir)}&ref=${enc(branch)}&recursive=true&per_page=100&page=${page}`,
    );
    if (res.status === 404) break;
    for (const e of await res.json())
      if (e.type === "blob") blobs.set(e.path, e.id);
    page = res.headers.get("x-next-page") || "";
  }
  return blobs;
}

// Git's object id for a file, to skip ones the website already has.
const blobId = (content) =>
  crypto
    .createHash("sha1")
    .update(`blob ${content.length}\0`)
    .update(content)
    .digest("hex");

let existing = new Map();
if (token) existing = await remote();
else
  console.log(
    `Dry run without WEBSITE_DOCS_TOKEN: ${project}'s ${dir}/ is not listed, so every file is planned as a create.`,
  );

const actions = [];
for (const [file, content] of local) {
  const id = existing.get(file);
  if (id === blobId(content)) continue;
  actions.push({
    action: id ? "update" : "create",
    file_path: file,
    encoding: "base64",
    content: content.toString("base64"),
  });
}
for (const file of [...existing.keys()].sort())
  if (!local.has(file)) actions.push({ action: "delete", file_path: file });

const count = (a) => actions.filter((x) => x.action === a).length;
const unchanged = local.size - count("create") - count("update");
console.log(
  `${message}: ${project}@${branch} ${dir}/ — ${count("create")} to create, ` +
    `${count("update")} to update, ${count("delete")} to delete, ${unchanged} unchanged.`,
);
for (const a of actions) console.log(`  ${a.action.padEnd(6)} ${a.file_path}`);

// commit sends the actions as one commit; it returns the exit code. (Not
// process.exit: on Windows, exiting while fetch still holds its sockets
// trips a libuv assertion.)
async function commit() {
  if (dryRun) {
    console.log("Dry run (DOCS_PUBLISH_DRY_RUN=1): nothing was committed.");
    return 0;
  }
  if (!actions.length) {
    console.log(`${dir}/ already matches the bundle; nothing to commit.`);
    return 0;
  }
  const res = await call("POST", "/repository/commits", {
    branch,
    commit_message: message,
    actions,
  });
  if (res.status === 404) {
    console.error(
      `${project} or its branch ${branch} was not found, or the token cannot see it.`,
    );
    return 1;
  }
  const made = await res.json();
  console.log(
    `Committed ${made.short_id} to ${project}@${branch}: ${made.web_url}`,
  );
  return 0;
}
process.exitCode = await commit();
