// The services of an open Stack: a line each, in words. The menus and the
// narrow layout are in tests/stack-services.mjs, in a browser.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import type { Container } from "../../lib/api";
import StackServices, {
  portsText,
  serviceStatus,
  shortImage,
  type Service,
} from "./StackServices";

const container = (over: Partial<Container> = {}): Container =>
  ({
    Id: "0123456789abcdef",
    Names: ["/shop-web-1"],
    Image: "registry.example.com/web:1",
    State: "running",
    Status: "Up 2 hours",
    Ports: [],
    Labels: {},
    ...over,
  }) as Container;
const service = (over: Partial<Service> = {}): Service => ({
  name: "web",
  state: "healthy",
  ignored: false,
  containers: [container()],
  ...over,
});
const none = () => {};
const list = (services: Service[]) =>
  renderToStaticMarkup(
    <StackServices
      services={services}
      health="healthy"
      error=""
      busy={false}
      dirty={false}
      blocked=""
      onRefresh={none}
      onLogs={none}
      onAction={none}
      onPull={none}
      onIgnore={none}
      onTerminal={none}
    />,
  );

test("a service's state is told in words", () => {
  const stopped = container({ State: "exited" });
  assert.equal(serviceStatus(service()).text, "Healthy");
  assert.equal(serviceStatus(service({ state: "starting" })).text, "Starting");
  assert.equal(serviceStatus(service({ state: "unhealthy" })).tone, "bad");
  assert.equal(
    serviceStatus(service({ state: "unhealthy", containers: [stopped] })).text,
    "Stopped",
  );
  assert.equal(
    serviceStatus(
      service({ state: "unhealthy", containers: [container(), stopped] }),
    ).text,
    "Partly Running",
  );
});

test("published ports are listed once, and an older Core sends none", () => {
  const port = (PublicPort: number | undefined, Type = "tcp") => ({
    PublicPort,
    PrivatePort: 80,
    Type,
  });
  assert.deepEqual(
    portsText([
      { Ports: [port(8080), port(8080), port(undefined), port(53, "udp")] },
    ]),
    ["53:80/udp", "8080:80"],
  );
  assert.deepEqual(
    portsText([{ Ports: undefined } as unknown as Container]),
    [],
  );
});

test("a line leaves out an image's registry", () => {
  assert.equal(shortImage("registry.example.com:5000/a/b:1"), "a/b:1");
  assert.equal(shortImage("library/nginx:1"), "library/nginx:1");
  assert.equal(shortImage("nginx"), "nginx");
});

test("each service is one closed line with Logs and a menu", () => {
  const out = list(
    Array.from({ length: 30 }, (_, i) => service({ name: "svc-" + i })),
  );
  assert.equal(out.match(/class="stack-service"/g)?.length, 30);
  assert.equal(out.match(/aria-expanded="false" title/g)?.length, 30);
  assert.equal(out.match(/aria-label="Logs svc-\d+"/g)?.length, 30);
  assert.equal(out.match(/More actions for svc-\d+/g)?.length, 30);
  assert.match(out, /aria-label="Find a Service"/);
  // The rest is in the menu or in the opened line.
  assert.doesNotMatch(out, /Ignore for Health|Pull Image|Terminal/);
});

test("a short list has no search", () => {
  assert.doesNotMatch(list([service()]), /Find a Service/);
});
