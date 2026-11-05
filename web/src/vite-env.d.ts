/// <reference types="vite/client" />

// The Wiki's documents by file name (vite.config.ts, wikiDocs).
declare module "virtual:wiki-docs" {
  const docs: Record<string, string>;
  export default docs;
}
