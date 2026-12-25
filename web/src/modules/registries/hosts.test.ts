import { assert, test } from "../observe/lib/testing";
import { hostLines, parseHosts } from "./hosts";

test("sign-in hosts are one pair on each line", () => {
  const hosts = [
    { registry: "docker.io", host: "auth.docker.io" },
    { registry: "registry.example.com:5000", host: "git.example.com" },
  ];
  assert.deepEqual(parseHosts("\n  " + hostLines(hosts) + "  \n"), {
    hosts,
    bad: "",
  });
  assert.equal(parseHosts("docker.io").bad, "docker.io");
  assert.equal(parseHosts("a b c").bad, "a b c");
});
