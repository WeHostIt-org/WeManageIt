import { assert, test } from "../../observe/lib/testing";
import {
  blankNetwork,
  blankProfile,
  bootstrapWarning,
  createProblem,
  inCIDR,
  moveStep,
  networkProblem,
  paramBlocks,
  placeholders,
  previewName,
  toggleWord,
  undefinedVariables,
  type CreateInput,
  type Step,
} from "./model";

test("placeholders lists each variable once, filters left out", () => {
  assert.deepEqual(
    placeholders("echo {{ guest.name }} {{dns|q}} {{guest.name}} {{x"),
    ["guest.name", "dns"],
  );
});

test("previewName renders the naming pattern and says what is missing", () => {
  assert.deepEqual(
    previewName("{{role}}-{{node}}-{{guest.vmid}}", {
      role: "qemu",
      node: "PVE1",
    }),
    { name: "qemu-pve1-", missing: ["guest.vmid"] },
  );
});

test("undefinedVariables finds what no profile, value or built-in gives", () => {
  const step = {
    id: "s1",
    apply: "set {{ntp}} {{guest.name}} {{port}} {{token}}",
    check: "test {{missing}}",
    params: [{ name: "port", label: "Port", type: "number", default: "22" }],
  } as Step;
  const profile = {
    ...blankProfile(),
    variables: [{ name: "ntp", value: "pool.example.org" }],
    steps: [{ step: "s1", values: [{ name: "token", value: "", set: true }] }],
  };
  assert.deepEqual(undefinedVariables(profile, [step]), ["missing"]);
  assert.deepEqual(
    undefinedVariables(profile, [step], [{ name: "missing", value: "x" }]),
    [],
  );
});

test("inCIDR and networkProblem check a guest network", () => {
  assert.ok(inCIDR("10.0.0.20", "10.0.0.0/24"));
  assert.ok(!inCIDR("10.0.1.1", "10.0.0.0/24"));
  const n = {
    ...blankNetwork(),
    name: "lab",
    cidr: "10.0.0.0/24",
    gateway: "10.0.0.1",
    dns: ["10.0.0.2"],
    reserved: ["10.0.0.1-10.0.0.9"],
    pools: ["10.0.0.100-10.0.0.199"],
  };
  assert.equal(networkProblem(n), "");
  assert.equal(
    networkProblem({ ...n, gateway: "10.0.1.1" }),
    "The gateway is outside 10.0.0.0/24",
  );
  assert.equal(
    networkProblem({ ...n, pools: ["10.0.0.200-10.0.0.100"] }),
    "10.0.0.200-10.0.0.100 ends before it starts",
  );
  assert.equal(
    networkProblem({ ...n, cidr: "10.0.0.0" }),
    "Give the network as an address and prefix, such as 10.0.0.0/24",
  );
});

test("createProblem checks the create wizard", () => {
  const ok: CreateInput = {
    kind: "qemu",
    profile: "",
    template: 9000,
    osTemplate: "",
    node: "pve1",
    storage: "local-lvm",
    bridge: "vmbr0",
    vlan: 0,
    cores: 2,
    memoryMiB: 2048,
    diskGiB: 20,
    tags: ["web"],
    name: "",
    ipMode: "static",
    network: "",
    address: "10.0.0.20",
    cidr: "10.0.0.0/24",
    gateway: "10.0.0.1",
    sshKeys: ["ssh-ed25519 AAAAC3Nza admin@example.org"],
    cloudInit: "",
    start: true,
    consoleLogin: false,
  };
  assert.equal(createProblem(ok), "");
  assert.equal(
    createProblem({ ...ok, template: 0 }),
    "Choose a virtual machine template",
  );
  assert.equal(
    createProblem({ ...ok, kind: "lxc", osTemplate: "debian.tar" }).startsWith(
      "Choose the container template",
    ),
    true,
  );
  assert.equal(
    createProblem({ ...ok, tags: ["Web"] }),
    "Tags are lower-case letters, digits and . _ + -",
  );
  assert.equal(
    createProblem({ ...ok, address: "10.0.1.20" }),
    "10.0.1.20 is outside 10.0.0.0/24",
  );
  assert.equal(
    createProblem({ ...ok, ipMode: "pool" }),
    "Choose the network whose pool gives the address",
  );
  assert.equal(createProblem({ ...ok, ipMode: "dhcp", address: "" }), "");
});

test("moveStep reorders a profile's steps within bounds", () => {
  const s = [
    { step: "a", values: [] },
    { step: "b", values: [] },
  ];
  assert.deepEqual(
    moveStep(s, 0, 1).map((x) => x.step),
    ["b", "a"],
  );
  assert.equal(moveStep(s, 0, -1), s);
});

test("bootstrapWarning speaks only when a guest's script went wrong", () => {
  for (const state of ["waiting", "running", "finished"] as const)
    assert.equal(bootstrapWarning({ state }), null);
  assert.equal(bootstrapWarning(undefined), null);
  assert.equal(
    bootstrapWarning({ state: "notFetched" })?.label,
    "Script Not Fetched",
  );
  assert.ok(
    bootstrapWarning({
      state: "failed",
      error: "no value for token",
    })?.text.includes("no value for token"),
  );
  assert.equal(
    bootstrapWarning({ state: "unfinished" })?.label,
    "Script Unfinished",
  );
});

test("undefinedVariables names required parameters only", () => {
  const step = {
    id: "s1",
    params: [
      { name: "servers", label: "Servers", type: "list", required: true },
      { name: "search", label: "Search Domain", type: "text" },
    ],
    apply: "dns {{servers}} {{search|q}}",
    check: "",
  } as Step;
  const profile = { ...blankProfile(), steps: [{ step: "s1", values: [] }] };
  assert.deepEqual(undefinedVariables(profile, [step]), ["servers"]);
});

test("paramBlocks groups checkboxes by heading and keeps the order", () => {
  const p = (name: string, type: string, group?: string) => ({
    name,
    label: name,
    type,
    group,
  });
  assert.deepEqual(
    paramBlocks([
      p("docker", "checkbox", "Services"),
      p("agent", "checkbox", "Services"),
      p("tools", "multiselect"),
      p("more", "list"),
      p("port", "number"),
      p("restart", "checkbox"),
    ]).map((b) => [
      b.kind,
      b.kind === "choices" ? b.param.name : b.params.map((x) => x.name),
    ]),
    [
      ["checks", ["docker", "agent"]],
      ["choices", "tools"],
      ["fields", ["more", "port"]],
      ["checks", ["restart"]],
    ],
  );
});

test("toggleWord keeps a multiselect's value in the options' order", () => {
  const options = ["sudo", "curl", "git"];
  assert.equal(toggleWord("git", "sudo", true, options), "sudo git");
  assert.equal(toggleWord("sudo git", "git", false, options), "sudo");
  assert.equal(toggleWord("sudo", "sudo", false, options), "");
});
