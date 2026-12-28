import { assert, test } from "../observe/lib/testing";
import type { Service } from "./StackServices";
import { held, type Held } from "./changes";
import { emptyConfiguration } from "./StackConfiguration";
import { allRunning } from "./StackControls";

const opened: Held = {
  name: "shop",
  env: "e1",
  definition: "services: {}\n",
  // As an older Core sends it, without what is empty.
  configuration: { ...emptyConfiguration(), links: undefined },
};
const same = (over: Partial<Held>) =>
  held({ ...opened, ...over }) === held(opened);

test("an undone change is no change", () => {
  assert.ok(!same({ definition: "services: {web: {}}\n" }));
  assert.ok(same({ definition: "services: {}\n" }));
});

test("a setting switched on and off again, or listed empty, is no change", () => {
  const set = (over: object) =>
    same({ configuration: { ...opened.configuration, ...over } });
  assert.ok(!set({ prePull: true }));
  assert.ok(set({ prePull: false }));
  assert.ok(!set({ ignoredServices: ["web"] }));
  assert.ok(set({ ignoredServices: [] }));
  assert.ok(set({ links: [] }));
  assert.ok(!set({ envFile: "A=1" }));
});

test("a Stack all of whose containers run has nothing to start", () => {
  const services = (...states: string[]) => [
    { containers: states.map((State) => ({ State })) } as unknown as Service,
  ];
  assert.ok(allRunning(services("running", "running")));
  assert.ok(!allRunning(services("running", "exited")));
  assert.ok(!allRunning(services()));
  assert.ok(!allRunning([]));
});
