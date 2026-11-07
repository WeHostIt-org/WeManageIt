import { assert, test } from "../observe/lib/testing";
import {
  baseName,
  crumbs,
  decodeText,
  deleteConfirmation,
  editable,
  encodeText,
  joinPath,
  maxEdit,
  maxUpload,
  nameProblem,
  parentPath,
  resolvePath,
  tooLarge,
} from "./paths";

test("crumbs splits a path into clickable segments", () => {
  assert.deepEqual(crumbs("/"), [{ name: "/", path: "/" }]);
  assert.deepEqual(crumbs("/etc/nginx/"), [
    { name: "/", path: "/" },
    { name: "etc", path: "/etc" },
    { name: "nginx", path: "/etc/nginx" },
  ]);
  assert.deepEqual(
    crumbs("//var//log").map((c) => c.path),
    ["/", "/var", "/var/log"],
  );
});

test("joinPath, parentPath and baseName handle the root", () => {
  assert.equal(joinPath("/", "etc"), "/etc");
  assert.equal(joinPath("/etc", "hosts"), "/etc/hosts");
  assert.equal(joinPath("/etc/", "hosts"), "/etc/hosts");
  assert.equal(parentPath("/etc/hosts"), "/etc");
  assert.equal(parentPath("/etc"), "/");
  assert.equal(parentPath("/"), "/");
  assert.equal(baseName("/etc/hosts"), "hosts");
  assert.equal(baseName("/"), "/");
});

test("resolvePath takes relative input from the current folder", () => {
  assert.equal(resolvePath("/srv/www/", "/etc"), "/srv/www");
  assert.equal(resolvePath("backup", "/etc"), "/etc/backup");
  assert.equal(resolvePath("../tmp", "/etc/nginx"), "/etc/tmp");
  assert.equal(resolvePath("./a/./b", "/"), "/a/b");
  assert.equal(resolvePath("../../..", "/etc"), "/");
});

test("nameProblem refuses names that are not a single segment", () => {
  assert.equal(nameProblem("notes.txt"), "");
  assert.ok(nameProblem(""));
  assert.ok(nameProblem("  "));
  assert.ok(nameProblem(".."));
  assert.ok(nameProblem("a/b"));
  assert.ok(nameProblem("x".repeat(256)));
});

test("editable allows regular files up to 1 MiB", () => {
  assert.equal(editable({ type: "file", size: 0 }), true);
  assert.equal(editable({ type: "file", size: maxEdit }), true);
  assert.equal(editable({ type: "file", size: maxEdit + 1 }), false);
  assert.equal(editable({ type: "directory", size: 10 }), false);
  assert.equal(editable({ type: "symlink", size: 10 }), false);
});

test("decodeText round-trips UTF-8 and refuses binary content", () => {
  const text = "héllo — 世界\n";
  assert.equal(decodeText(encodeText(text)), text);
  assert.equal(decodeText(new Uint8Array()), "");
  // A byte order mark is kept, so saving writes it back.
  assert.equal(decodeText(new Uint8Array([0xef, 0xbb, 0xbf, 0x41])), "﻿A");
  assert.equal(decodeText(new Uint8Array([0x41, 0x00, 0x42])), null);
  assert.equal(decodeText(new Uint8Array([0xc3, 0x28])), null);
  assert.equal(decodeText(new Uint8Array([0xff, 0xfe])), null);
});

test("deleteConfirmation asks for a folder's name or for delete", () => {
  const file = { name: "a.txt", type: "file" as const },
    link = { name: "current", type: "symlink" as const },
    folder = { name: "logs", type: "directory" as const };
  assert.equal(deleteConfirmation([file]), "");
  assert.equal(deleteConfirmation([link]), "");
  assert.equal(deleteConfirmation([folder]), "logs");
  assert.equal(deleteConfirmation([file, link]), "");
  assert.equal(deleteConfirmation([file, folder]), "delete");
});

test("tooLarge lists files over 64 MiB", () => {
  assert.deepEqual(
    tooLarge([
      { name: "ok", size: maxUpload },
      { name: "big", size: maxUpload + 1 },
    ]),
    ["big"],
  );
});
