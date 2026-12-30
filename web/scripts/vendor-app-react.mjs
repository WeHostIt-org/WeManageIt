// Writes the React that drag-and-drop apps run on, from web/node_modules,
// into internal/appbuild/visual/vendor, where Core embeds it: such an app
// then builds without installing packages. Run it after changing React's
// version in package.json; a test compares the two.
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import path from "node:path";
import { transformSync } from "esbuild";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const out = path.join(web, "../internal/appbuild/visual/vendor");
const from = {
  react: "react/cjs/react.production.js",
  "react-jsx-runtime": "react/cjs/react-jsx-runtime.production.js",
  "react-dom": "react-dom/cjs/react-dom.production.js",
  "react-dom-client": "react-dom/cjs/react-dom-client.production.js",
  scheduler: "scheduler/cjs/scheduler.production.js",
};
for (const [name, file] of Object.entries(from)) {
  const source = readFileSync(path.join(web, "node_modules", file), "utf8");
  const { code } = transformSync(source, {
    minify: true,
    legalComments: "inline",
  });
  writeFileSync(path.join(out, name + ".js"), code);
}
writeFileSync(
  path.join(out, "LICENSE"),
  readFileSync(path.join(web, "node_modules/react/LICENSE")),
);
const version = JSON.parse(
  readFileSync(path.join(web, "node_modules/react/package.json"), "utf8"),
).version;
writeFileSync(path.join(out, "VERSION"), version + "\n");
console.log("React " + version);
