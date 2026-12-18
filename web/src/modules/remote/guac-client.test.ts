import { assert, test } from "../observe/lib/testing";
import {
  Parser,
  StreamIndexes,
  base64Bytes,
  headOf,
  imageSize,
  streamIndex,
  chunks,
  composite,
  encode,
  keysym,
  maxElements,
  maxInstruction,
  mouseMask,
  type Instruction,
} from "./guac-client";

const parse = (...pieces: string[]) => {
  const got: Instruction[] = [];
  const p = new Parser((i) => got.push(i));
  for (const s of pieces) p.push(s);
  return got;
};

test("instructions encode lengths in code points", () => {
  assert.equal(encode("key", 65, 1), "3.key,2.65,1.1;");
  assert.equal(encode("clipboard", "1", "é😀;"), "9.clipboard,1.1,3.é😀;;");
  const got = parse(encode("clipboard", "1", "é😀;") + encode("nop"));
  assert.deepEqual(got, [
    { opcode: "clipboard", args: ["1", "é😀;"] },
    { opcode: "nop", args: [] },
  ]);
});

test("instructions may arrive in pieces", () => {
  const whole = encode("size", 0, 1024, 768) + encode("sync", 99);
  const got = parse(whole.slice(0, 5), whole.slice(5, 17), whole.slice(17));
  assert.deepEqual(
    got.map((i) => i.opcode),
    ["size", "sync"],
  );
});

test("malformed or oversized input is refused, never guessed", () => {
  for (const bad of [
    "x.nop;",
    "3.nop:",
    "-1.x;",
    "99999999.x;",
    `${maxInstruction + 1}.x`,
    "1.x" + ",1.a".repeat(maxElements + 1) + ";",
  ])
    assert.throws(() => parse(bad), undefined, bad.slice(0, 20));
  // A run of text with no instruction in it is not kept forever.
  assert.throws(() => parse("5.hello,".repeat(5000)));
});

test("keys map to X11 keysyms", () => {
  assert.equal(keysym({ key: "a", code: "KeyA" }), 0x61);
  assert.equal(keysym({ key: "Enter", code: "Enter" }), 0xff0d);
  assert.equal(keysym({ key: "F5", code: "F5" }), 0xffc2);
  assert.equal(keysym({ key: "Shift", code: "ShiftLeft" }), 0xffe1);
  assert.equal(keysym({ key: "€", code: "KeyE" }), 0x010020ac);
  assert.equal(keysym({ key: "Unidentified", code: "" }), 0);
});

test("pointer buttons map to Guacamole's", () => {
  assert.equal(mouseMask(1), 1);
  assert.equal(mouseMask(2), 4);
  assert.equal(mouseMask(4), 2);
  assert.equal(mouseMask(7), 7);
});

test("uploads split into blobs that round-trip", () => {
  const bytes = new Uint8Array(20000).map((_, i) => i % 251);
  const parts = chunks(bytes);
  assert.equal(parts.length, 4);
  const back = parts.flatMap((p) => [...(base64Bytes(p) ?? [])]);
  assert.deepEqual(back, [...bytes]);
  assert.equal(base64Bytes("not base64!"), null);
  for (const p of parts)
    assert.ok(encode("blob", "1", p).length < maxInstruction);
});

test("channel masks map to canvas operations", () => {
  assert.equal(composite(0xe), "source-over");
  assert.equal(composite(0xc), "copy");
  assert.equal(composite(0x99), "source-over");
});

test("stream indexes are canonical 0 to 63", () => {
  for (const ok of ["0", "1", "63"]) assert.ok(streamIndex(ok), ok);
  for (const bad of ["01", "64", "-1", "+1", " 1", "", "a", undefined])
    assert.ok(!streamIndex(bad), String(bad));
});

test("the page's own streams take free indexes and wait for answers", async () => {
  const ix = new StreamIndexes();
  const a = ix.take(),
    b = ix.take();
  assert.equal(a, "0");
  assert.equal(b, "1");
  const waiting = ix.wait("1", 1000);
  ix.answer("1", false);
  assert.equal(await waiting, false);
  ix.release("0");
  assert.equal(ix.take(), "0");
  for (let i = 0; i < 62; i++) ix.take();
  assert.equal(ix.take(), null);
});

test("image sizes are read from headers before decoding", () => {
  const png = new Uint8Array(24);
  png.set([0x89, 0x50, 0x4e, 0x47], 0);
  png.set([0, 0, 0x10, 0, 0, 0, 0x08, 0], 16);
  assert.deepEqual(imageSize("image/png", png), { width: 4096, height: 2048 });
  const jpeg = new Uint8Array([
    0xff, 0xd8, 0xff, 0xc0, 0, 17, 8, 0x01, 0x00, 0x02, 0x00, 3, 0, 0, 0, 0,
  ]);
  assert.deepEqual(imageSize("image/jpeg", jpeg), { width: 512, height: 256 });
  assert.equal(imageSize("image/png", new Uint8Array(8)), null);
  assert.deepEqual(
    Array.from(headOf([new Uint8Array([1, 2]), new Uint8Array([3, 4])], 3)),
    [1, 2, 3],
  );
});
