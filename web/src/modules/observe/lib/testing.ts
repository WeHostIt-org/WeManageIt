// A minimal test harness for scripts/test-unit.mjs (tests run in Node):
// test() queues a case; the runner awaits every case and prints failures.
// assert is Node's strict assert, loaded through the require the runner's
// bundle defines (the web app has no Node types).
declare const require: (id: string) => any;

type Assert = {
  (value: unknown, message?: string): void;
  ok(value: unknown, message?: string): void;
  equal<T>(actual: T, expected: T, message?: string): void;
  notEqual<T>(actual: T, expected: T, message?: string): void;
  deepEqual<T>(actual: T, expected: T, message?: string): void;
  match(value: string, re: RegExp, message?: string): void;
  doesNotMatch(value: string, re: RegExp, message?: string): void;
  throws(fn: () => unknown, expected?: RegExp, message?: string): void;
};

export const assert: Assert = require("node:assert/strict");

type Case = { name: string; fn: () => void | Promise<void> };
const cases: Case[] = [];

export function test(name: string, fn: () => void | Promise<void>) {
  cases.push({ name, fn });
}

(globalThis as any).__runUnitTests = async (file: string) => {
  let failed = 0;
  for (const c of cases) {
    try {
      await c.fn();
    } catch (e) {
      failed++;
      console.error(`  FAIL ${c.name}\n    ${(e as Error).stack ?? e}`);
    }
  }
  console.log(
    `${failed ? "FAIL" : "ok  "} ${file}: ${cases.length - failed}/${cases.length} passed`,
  );
  if (failed) (globalThis as any).process.exitCode = 1;
};
