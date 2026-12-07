import { assert, test } from "../observe/lib/testing";
import { cleanConfiguration, emptyConfiguration } from "./StackConfiguration";

test("a Stack of host files taken over keeps its directory and env files", () => {
  const c = cleanConfiguration({
    ...emptyConfiguration(),
    source: "host",
    hostFiles: [" /opt/mailcow-dockerized/docker-compose.yml ", ""],
    hostEnvFiles: ["/opt/mailcow-dockerized/.env", " "],
    workingDirectory: "/opt/mailcow-dockerized/",
  });
  assert.deepEqual(c.hostFiles, ["/opt/mailcow-dockerized/docker-compose.yml"]);
  assert.deepEqual(c.hostEnvFiles, ["/opt/mailcow-dockerized/.env"]);
  assert.equal(c.workingDirectory, "/opt/mailcow-dockerized");
});

test("editor Stacks drop host-only settings", () => {
  const c = cleanConfiguration({
    ...emptyConfiguration(),
    hostEnvFiles: ["/opt/app/.env"],
    workingDirectory: "/opt/app",
  });
  assert.equal(c.hostEnvFiles, undefined);
  assert.equal(c.workingDirectory, undefined);
});
