import { test } from "../modules/observe/lib/testing";
import { mayHoldText, warning } from "./secret-check";

function equal(got: unknown, want: unknown, what: string) {
  if (JSON.stringify(got) !== JSON.stringify(want))
    throw new Error(`${what}: ${JSON.stringify(got)}`);
}

test("a text with a secret is saved only when the person says so", async () => {
  const found = [{ line: 3, what: "Private key" }];
  let asked = "";
  const ask = (answer: boolean) => (o: { body?: string }) => {
    asked = o.body ?? "";
    return Promise.resolve(answer);
  };
  const check = () => Promise.resolve(found);
  equal(await mayHoldText("x", ask(false), check), false, "refused");
  equal(asked.includes("Private key on line 3"), true, "names the line");
  equal(await mayHoldText("x", ask(true), check), true, "saved anyway");
});

test("a clean text, an empty one or a failed check asks nothing", async () => {
  const never = () => {
    throw new Error("asked");
  };
  equal(
    await mayHoldText("x", never, () => Promise.resolve([])),
    true,
    "clean",
  );
  equal(await mayHoldText(" ", never, never), true, "empty");
  equal(
    await mayHoldText("x", never, () => Promise.reject(new Error("down"))),
    true,
    "failed",
  );
});

test("a long list is cut", () => {
  const many = Array.from({ length: 7 }, (_, i) => ({
    line: i,
    what: "Token",
  }));
  equal(warning(many).includes("and 2 more"), true, "the rest is counted");
});
