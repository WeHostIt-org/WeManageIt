// The services of an open Stack: a line each, in words. The menus and the
// narrow layout are in tests/stack-services.mjs, in a browser.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import type { Container } from "../../lib/api";
import StackServices, {
  portsText,
  serviceStatus,
  shortImage,
  uptimeText,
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
const list = (services: Service[], over = {}) =>
  renderToStaticMarkup(
    <StackServices
      services={services}
      health="healthy"
      error=""
      busy={false}
      dirty={false}
      blocked=""
      environment="s1"
      onRefresh={none}
      onLogs={none}
      onAction={none}
      onPull={none}
      onIgnore={none}
      onTerminal={none}
      {...over}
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

test("a line says how long its containers are up", () => {
  const up = (Status: string, State = "running") => ({ Status, State });
  assert.equal(uptimeText([up("Up 2 hours (healthy)")]), "Up 2 hours");
  assert.equal(
    uptimeText([up("Up 5 seconds (health: starting)")]),
    "Up 5 seconds",
  );
  assert.equal(
    uptimeText([up("Up 2 hours"), up("Up 3 days"), up("Up 2 hours")]),
    "Up 2 hours +1",
  );
  // A stopped container beside a running one is in the state, not here.
  assert.equal(
    uptimeText([up("Exited (0) 1 hour ago", "exited"), up("Up 2 hours")]),
    "Up 2 hours",
  );
  assert.equal(
    uptimeText([up("Exited (0) 1 hour ago", "exited")]),
    "Exited (0) 1 hour ago",
  );
  assert.equal(uptimeText([]), "");
});

test("Restart shows for a running service, Start for a stopped one", () => {
  const running = list([service()]);
  assert.match(running, /aria-label="Restart web"/);
  assert.doesNotMatch(running, /aria-label="Start web"/);
  const stopped = list([
    service({ containers: [container({ State: "exited" })] }),
  ]);
  assert.match(stopped, /aria-label="Start web"/);
  assert.doesNotMatch(stopped, /aria-label="Restart web"/);
});

test("the container is a link until there are unsaved changes", () => {
  const link = 'href="#container/s1/shop-web-1/overview"';
  assert.ok(list([service()]).includes(link));
  const dirty = list([service()], { dirty: true });
  assert.ok(!dirty.includes(link));
  assert.match(dirty, /Save or discard your changes to act on a service/);
  assert.equal(dirty.match(/ disabled=""/g)?.length, 4);
});

test("each service has its buttons and a menu, and starts closed", () => {
  const out = list(
    Array.from({ length: 30 }, (_, i) => service({ name: "svc-" + i })),
  );
  assert.equal(out.match(/class="stack-service"/g)?.length, 30);
  assert.equal(out.match(/aria-expanded="false" title/g)?.length, 30);
  for (const a of ["Deploy", "Pull", "Restart", "Stop"])
    assert.equal(
      out.match(new RegExp(`aria-label="${a} svc-\\d+"`, "g"))?.length,
      30,
    );
  assert.equal(out.match(/More actions for svc-\d+/g)?.length, 30);
  assert.match(out, /aria-label="Find a Service"/);
  // The rest is in the menu or in the opened line.
  assert.doesNotMatch(out, /Ignore for Health|Logs svc|Terminal/);
});

test("a short list has no search", () => {
  assert.doesNotMatch(list([service()]), /Find a Service/);
});
