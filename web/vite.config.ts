import fs from "node:fs";
import path from "node:path";
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";

// wikiDocs serves virtual:wiki-docs, the Markdown of every docs/*.md but
// the ones src/modules/wiki/catalog-spec.json excludes, every
// docs/flow-nodes/*.md (as flow-nodes/<name>.md), and README.md, by path
// below docs/. A glob cannot read its exclusions from the spec, and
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
        docs[file] = fs.readFileSync(full, "utf8");
      };
      for (const file of fs.readdirSync(path.join(repo, "docs")).sort())
        if (file.endsWith(".md") && !excluded.has(file))
          read(file, path.join(repo, "docs", file));
      const nodes = path.join(repo, "docs", "flow-nodes");
      for (const file of fs.readdirSync(nodes).sort())
        if (file.endsWith(".md"))
          read("flow-nodes/" + file, path.join(nodes, file));
      read("README.md", path.join(repo, "README.md"));
      this.addWatchFile(specFile);
      return `export default ${JSON.stringify(docs)};`;
    },
  };
}

export default defineConfig({
  plugins: [react(), wikiDocs()],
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
    },
  },
  build: {
    sourcemap: false,
    // The File Share page (/files/) is its own small app beside the main one.
    rollupOptions: {
      input: {
        main: path.resolve(__dirname, "index.html"),
        files: path.resolve(__dirname, "files.html"),
      },
    },
  },
});
