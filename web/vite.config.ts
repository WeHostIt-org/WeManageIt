import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { build as esbuild } from "esbuild";
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import { rootDocs, wikiText } from "./src/lib/release-notes";

// wikiDocs serves virtual:wiki-docs, the Markdown of every docs/*.md but
// the ones src/modules/wiki/catalog-spec.json excludes, every
// docs/flow-nodes/*.md (as flow-nodes/<name>.md), README.md and
// CHANGELOG.md, by path below docs/. A glob cannot read its exclusions from the spec, and
// filtering a glob's result would still bundle the excluded files.
function wikiDocs(): Plugin {
  const id = "virtual:wiki-docs";
  const repo = path.resolve(__dirname, "..");
  const specFile = path.join(__dirname, "src/modules/wiki/catalog-spec.json");
  return {
    name: "wiki-docs",
    resolveId: (source) => (source === id ? "\0" + id : undefined),
    load(resolved) {
      if (resolved !== "\0" + id) return;
      const spec = JSON.parse(fs.readFileSync(specFile, "utf8"));
      const excluded = new Set<string>(spec.exclude);
      const docs: Record<string, string> = {};
      const read = (file: string, full: string) => {
        this.addWatchFile(full);
        docs[file] = wikiText(file, fs.readFileSync(full, "utf8"));
      };
      for (const file of fs.readdirSync(path.join(repo, "docs")).sort())
        if (file.endsWith(".md") && !excluded.has(file))
          read(file, path.join(repo, "docs", file));
      const nodes = path.join(repo, "docs", "flow-nodes");
      for (const file of fs.readdirSync(nodes).sort())
        if (file.endsWith(".md"))
          read("flow-nodes/" + file, path.join(nodes, file));
      for (const file of rootDocs) read(file, path.join(repo, file));
      this.addWatchFile(specFile);
      return `export default ${JSON.stringify(docs)};`;
    },
  };
}

// bootScripts builds src/boot/appearance.ts as a small classic script and
// puts it first in each page's <head>, where it applies the stored theme
// before the first paint. Core's Content-Security-Policy (script-src 'self')
// allows no inline script, and a module script runs only after the first
// paint, so it is a file of its own: render-blocking on purpose, and about a
// kilobyte. Built files are named by content, like the rest of assets/.
function bootScripts(): Plugin {
  const entry = path.resolve(__dirname, "src/boot/appearance.ts");
  const compile = async () => {
    const out = await esbuild({
      entryPoints: [entry],
      bundle: true,
      format: "iife",
      minify: true,
      target: "es2020",
      write: false,
      logLevel: "silent",
    });
    return out.outputFiles[0].text;
  };
  let serve = false;
  let code = "";
  let file = "";
  return {
    name: "boot-scripts",
    configResolved(config) {
      serve = config.command === "serve";
    },
    async buildStart() {
      if (serve) return;
      code = await compile();
      const hash = createHash("sha256").update(code).digest("hex");
      file = `assets/appearance-${hash.slice(0, 8)}.js`;
    },
    configureServer(server) {
      server.middlewares.use("/@boot/appearance.js", (_req, res, next) => {
        compile().then((js) => {
          res.setHeader("Content-Type", "text/javascript");
          res.end(js);
        }, next);
      });
    },
    transformIndexHtml() {
      return [
        {
          tag: "script",
          attrs: { src: serve ? "/@boot/appearance.js" : "/" + file },
          injectTo: "head-prepend",
        },
      ];
    },
    generateBundle() {
      if (!serve)
        this.emitFile({ type: "asset", fileName: file, source: code });
    },
  };
}

export default defineConfig({
  plugins: [react(), wikiDocs(), bootScripts()],
  resolve: {
    // y-monaco imports the whole of monaco-editor; the Action editor loads
    // only the editor API and TypeScript, so point it at the same core.
    alias: [
      {
        find: /^monaco-editor$/,
        replacement: "monaco-editor/esm/vs/editor/editor.api",
      },
    ],
  },
  server: {
    proxy: {
      "/api": { target: "http://127.0.0.1:8080", ws: true },
      "/healthz": "http://127.0.0.1:8080",
      "/files-api": "http://127.0.0.1:8080",
      "/portal-api": "http://127.0.0.1:8080",
      "/public/api": "http://127.0.0.1:8080",
      "/hooks": "http://127.0.0.1:8080",
    },
  },
  build: {
    sourcemap: false,
    // The File Share page (/files/) is its own small app beside the main one.
    rollupOptions: {
      input: {
        main: path.resolve(__dirname, "index.html"),
        files: path.resolve(__dirname, "files.html"),
        // The service desk's customer portal (/support/).
        support: path.resolve(__dirname, "support.html"),
        // A public dashboard (/public/dashboards/<key>) and a render job's
        // page draw a dashboard without the app shell.
        "public-dashboard": path.resolve(__dirname, "public-dashboard.html"),
        // A Work form's public page (/public/forms/<key>).
        "public-form": path.resolve(__dirname, "public-form.html"),
      },
    },
  },
});
