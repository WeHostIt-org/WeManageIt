import { assert, test } from "../observe/lib/testing";
import type { StackConfiguration } from "../../lib/api";
import {
  cleanCommands,
  commandFor,
  envToText,
  scriptActions,
  textToEnv,
} from "./commands";

const config = (commands: StackConfiguration["commands"]) =>
  ({
    source: "host",
    files: [],
    hostFiles: ["/opt/mailcow-dockerized/docker-compose.yml"],
    envFile: "",
    bindings: {},
    arguments: {},
    ignoredServices: [],
    workingDirectory: "/opt/mailcow-dockerized",
    commands,
  }) as StackConfiguration;

test("Compose is the default; only a script with a command counts", () => {
  const c = config({
    update: { mode: "script", command: "./update.sh --force" },
    deploy: { mode: "compose", command: "./deploy.sh" },
    stop: { mode: "script", command: "  " },
  });
  assert.equal(commandFor(c, "update")?.command, "./update.sh --force");
  assert.equal(commandFor(c, "deploy"), undefined);
  assert.equal(commandFor(c, "stop"), undefined);
  assert.equal(commandFor(c, "down"), undefined);
  assert.deepEqual(scriptActions(c), ["Update"]);
  assert.deepEqual(scriptActions(undefined), []);
});

test("variables round-trip as KEY=value lines", () => {
  assert.deepEqual(textToEnv("A=1\n# note\n\nTOKEN=bao://kv/x#y\nB=c=d"), {
    A: "1",
    TOKEN: "bao://kv/x#y",
    B: "c=d",
  });
  assert.equal(envToText({ A: "1", B: "2" }), "A=1\nB=2");
});

test("cleaning keeps scripts and kept commands, drops empty Compose", () => {
  assert.deepEqual(
    cleanCommands({
      update: {
        mode: "script",
        command: " ./update.sh --force ",
        timeoutSeconds: 3600,
      },
      pull: { mode: "compose" },
      deploy: { mode: "", command: "./deploy.sh" },
    }),
    {
      update: {
        mode: "script",
        command: "./update.sh --force",
        timeoutSeconds: 3600,
      },
      deploy: { mode: "compose", command: "./deploy.sh" },
    },
  );
  assert.equal(cleanCommands({ pull: { mode: "compose" } }), undefined);
});

test("stored commands round-trip unchanged, including Compose with a timeout", () => {
  const stored: StackConfiguration["commands"] = {
    deploy: { mode: "compose", timeoutSeconds: 600 },
    update: { mode: "script", command: "./update.sh", timeoutSeconds: 3600 },
    pull: { mode: "compose", env: { A: "1" } },
    down: { mode: "compose", command: "./down.sh" },
  };
  assert.deepEqual(cleanCommands(stored), stored);
  assert.deepEqual(cleanCommands(cleanCommands(stored)), stored);
});
