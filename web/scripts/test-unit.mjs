// Runs the unit tests (src/**/*.test.ts) without a test framework: each
// file is bundled with esbuild (already installed with Vite) and run in
// Node, where tests use node:assert. Set WMI_UNIT_OUT to choose where the
// bundles go (default: a folder in the system temp directory).
import { build } from "esbuild";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const out = process.env.WMI_UNIT_OUT || path.join(os.tmpdir(), "wmi-unit");
const filter = process.argv[2];

// The Wiki's documents come from a Vite plugin (vite.config.ts); tests that
// reach its Markdown reader get an empty set.
const virtualDocs = {
  name: "virtual-wiki-docs",
  setup(b) {
    b.onResolve({ filter: /^virtual:wiki-docs$/ }, () => ({
      path: "wiki-docs",
      namespace: "virtual",
    }));
    b.onLoad({ filter: /.*/, namespace: "virtual" }, () => ({
      contents: "export default {};",
      loader: "js",
    }));
  },
};

// The code editor needs a browser. Tests only render pages up to it, so it
// is left out: pages load it lazily, and its workers are Vite's own.
const noEditor = {
  name: "no-editor",
  setup(b) {
    b.onResolve({ filter: /^monaco-editor\// }, () => ({
      path: "monaco",
      namespace: "no-editor",
    }));
    b.onLoad({ filter: /.*/, namespace: "no-editor" }, () => ({
      contents: "module.exports = {};",
      loader: "js",
    }));
  },
};

function find(dir) {
  const found = [];
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) found.push(...find(p));
    else if (/\.test\.tsx?$/.test(e.name)) found.push(p);
  }
  return found;
}

const files = find(path.join(root, "src")).filter(
  (f) => !filter || f.includes(filter),
);
if (!files.length) {
  console.log("No unit tests found.");
  process.exit(0);
}
fs.mkdirSync(out, { recursive: true });
let failed = 0;
for (const file of files) {
  const rel = path.relative(root, file);
  const outfile = path.join(
    out,
    rel.replace(/[\/]/g, "_").replace(/\.tsx?$/, ".mjs"),
  );
  try {
    await build({
      stdin: {
        contents: `import ${JSON.stringify(pathToFileURL(file).pathname.replace(/^\/([A-Za-z]:)/, "$1"))};\nawait globalThis.__runUnitTests(${JSON.stringify(rel)});\n`,
        resolveDir: path.dirname(file),
        loader: "ts",
      },
      bundle: true,
      platform: "node",
      format: "esm",
      target: "node20",
      outfile,
      jsx: "automatic",
      loader: { ".css": "empty" },
      logLevel: "error",
      plugins: [virtualDocs, noEditor],
      banner: {
        js: "import { createRequire as __cr } from 'node:module'; const require = __cr(import.meta.url);",
      },
    });
  } catch (e) {
    console.error(`FAIL ${rel}: could not bundle\n${e.message}`);
    failed++;
    continue;
  }
  const r = spawnSync(process.execPath, [outfile], { stdio: "inherit" });
  if (r.status !== 0) failed++;
}
console.log(
  failed
    ? `\n${failed} test file(s) failed.`
    : `\nAll ${files.length} test files passed.`,
);
process.exit(failed ? 1 : 0);
