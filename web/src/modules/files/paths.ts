// Pure helpers for the Files Manager: paths, limits, text decoding and the
// delete confirmation rule. They have no React or network dependencies, so
// paths.test.ts runs them in Node.
import type { HostEntry } from "../../lib/api";

/** Uploads and SFTP downloads are refused above this size. */
export const maxUpload = 64 << 20;
/** The editor opens files up to this size. */
export const maxEdit = 1 << 20;
/** Agent downloads read the file as base64 content, up to this size. */
export const maxAgentDownload = 8 << 20;

export type Crumb = { name: string; path: string };

/** crumbs splits an absolute path into breadcrumb segments, each with the
 * path it opens: "/etc/nginx" is /, etc and nginx. */
export function crumbs(path: string): Crumb[] {
  const out: Crumb[] = [{ name: "/", path: "/" }];
  let at = "";
  for (const part of path.split("/").filter(Boolean)) {
    at += "/" + part;
    out.push({ name: part, path: at });
  }
  return out;
}

/** joinPath puts a name inside a folder: ("/", "etc") is /etc. */
export function joinPath(folder: string, name: string) {
  return (folder.replace(/\/+$/, "") || "") + "/" + name.replace(/^\/+/, "");
}

/** parentPath is the folder holding a path; the root's parent is itself. */
export function parentPath(path: string) {
  return path.replace(/\/+$/, "").replace(/\/[^/]*$/, "") || "/";
}

/** baseName is the last segment of a path. */
export function baseName(path: string) {
  return path.replace(/\/+$/, "").split("/").pop() || "/";
}

/** resolvePath turns what someone typed into an absolute, clean path:
 * relative input is taken from the current folder, and . and .. apply. */
export function resolvePath(input: string, from: string) {
  const raw = input.trim();
  const full = raw.startsWith("/") ? raw : joinPath(from, raw);
  const parts: string[] = [];
  for (const part of full.split("/")) {
    if (!part || part === ".") continue;
    if (part === "..") parts.pop();
    else parts.push(part);
  }
  return "/" + parts.join("/");
}

/** nameProblem says why a new file or folder name can't be used, or "" when
 * it can. */
export function nameProblem(name: string) {
  const n = name.trim();
  if (!n) return "Enter a name.";
  if (n === "." || n === "..") return "Choose a different name.";
  if (n.includes("/")) return "A name can't contain /.";
  if (n.includes("\0")) return "A name can't contain a NUL character.";
  if (n.length > 255) return "Use a name up to 255 characters.";
  return "";
}

/** editable reports whether the editor may open an entry: a regular file
 * up to 1 MiB. Whether it is text is checked once it is read. */
export const editable = (e: Pick<HostEntry, "type" | "size">) =>
  e.type === "file" && e.size <= maxEdit;

/** base64Bytes decodes a base64 string into bytes. */
export function base64Bytes(content: string) {
  const raw = atob(content),
    data = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) data[i] = raw.charCodeAt(i);
  return data;
}

/** decodeText decodes UTF-8 file content for the editor, or returns null
 * when it is binary: it contains a NUL byte or isn't valid UTF-8. */
export function decodeText(data: Uint8Array): string | null {
  if (data.includes(0)) return null;
  try {
    return new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(
      data,
    );
  } catch {
    return null;
  }
}

/** encodeText is the UTF-8 bytes the editor saves. */
export const encodeText = (text: string) => new TextEncoder().encode(text);

/** deleteConfirmation is the text someone must type before a delete goes
 * ahead, or "" when a click is enough: one file needs nothing, one folder
 * its name, and several items "delete" when any of them is a folder. */
export function deleteConfirmation(items: Pick<HostEntry, "name" | "type">[]) {
  const folders = items.filter((i) => i.type === "directory");
  if (!folders.length) return "";
  if (items.length === 1) return folders[0].name;
  return "delete";
}

/** tooLarge lists the files over the upload limit. */
export const tooLarge = (files: { name: string; size: number }[]) =>
  files.filter((f) => f.size > maxUpload).map((f) => f.name);
