import { assert, test } from "../observe/lib/testing";
import { bannerText, eventText, headline, list, type View } from "./model";

const sw = (id: string, title: string, stopped: boolean) => ({
  id,
  title,
  description: "",
  inAll: true,
  stopped,
  running: 0,
});
const work = (state: "stopping" | "finishing" | "unstopped") => ({
  jobId: state,
  label: "",
  actor: "",
  state,
  canStop: false,
});
const view = (states: ("stopping" | "finishing" | "unstopped")[]): View => ({
  switches: [sw("ai", "AI", true), sw("jobs", "Agent Jobs", true)],
  allStopped: true,
  log: [],
  current: {
    id: "1",
    stop: true,
    whole: true,
    switches: [],
    titles: [],
    actor: "alex",
    at: "",
    reason: "",
    stopped: 3,
    work: states.map(work),
  },
});

test("headline follows a stop until nothing is left", () => {
  assert.equal(
    headline(view(["stopping", "stopping", "finishing"])),
    "Stopping 2 Running Tasks…",
  );
  assert.equal(
    headline(view(["finishing", "unstopped"])),
    "Everything Is Stopped, Except 2",
  );
  assert.equal(headline(view([])), "Everything Is Stopped");
  const some = view([]);
  some.allStopped = false;
  some.switches[0].stopped = false;
  assert.equal(headline(some), "Agent Jobs Stopped");
});

test("log entries and lists read as words", () => {
  assert.equal(list(["A", "B", "C"]), "A, B and C");
  assert.equal(
    eventText({ stop: true, whole: true, titles: ["AI"] }),
    "Kill All Turned On",
  );
  assert.equal(
    eventText({ stop: false, whole: false, titles: ["AI", "Agent Jobs"] }),
    "AI and Agent Jobs Turned Back On",
  );
});

test("the banner names what is stopped", () => {
  assert.equal(
    bannerText({ stopped: ["ai"], titles: ["AI"], all: false }).title,
    "AI is stopped.",
  );
  assert.equal(
    bannerText({
      stopped: ["jobs"],
      titles: ["Agent Jobs"],
      all: false,
      by: "alex",
    }).title,
    "Agent Jobs are stopped by alex.",
  );
});
