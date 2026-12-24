import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import {
  deliveryTone,
  deliveryWord,
  kindWord,
  type Policy,
  type Schedule,
  type Shift,
  type Swap,
} from "./model";
import { RequestSwap, swapChoices, swapLine } from "./OnCallPeople";
import { pageBody, PageNow, testLine } from "./PageNow";
import { moveStep, newStep, PolicyEditor, policyProblem } from "./PolicyEditor";

const html = (el: React.ReactElement) => renderToStaticMarkup(el);
const none = () => {};

test("a policy is refused until every step pages someone", () => {
  assert.match(policyProblem({ name: " ", steps: [] }), /name/);
  assert.match(policyProblem({ name: "Web", steps: [] }), /Add a step/);
  assert.match(
    policyProblem({ name: "Web", steps: [newStep("a"), newStep()] }),
    /whom step 2 pages/,
  );
  const empty = { ...newStep(), targets: [] };
  assert.match(policyProblem({ name: "Web", steps: [empty] }), /pages nobody/);
  // A voice call through an Alerter is enough by itself.
  assert.equal(
    policyProblem({ name: "Web", steps: [{ ...empty, alerterIds: ["v"] }] }),
    "",
  );
});

test("steps move within the policy only", () => {
  const steps = [newStep("a"), newStep("b")];
  const ids = (l: typeof steps) => l.map((s) => s.targets[0].id).join("");
  assert.equal(ids(moveStep(steps, 0, 1)), "ba");
  assert.equal(ids(moveStep(steps, 0, -1)), "ab");
  assert.equal(ids(moveStep(steps, 1, 1)), "ab");
  assert.equal(ids(steps), "ab");
});

const policy: Policy = {
  id: "p1",
  name: "Web",
  description: "",
  repeats: 2,
  ackTimeoutMinutes: 0,
  alerterIds: [],
  fallback: "admins",
  version: 3,
  steps: [
    { ...newStep("s1"), methods: ["push"] },
    {
      delayMinutes: 5,
      targets: [{ kind: "managers", id: "g1" }],
      methods: [],
      alerterIds: [],
    },
  ],
};
const schedule = {
  id: "s1",
  name: "Payments",
  timezone: "UTC",
} as Schedule;

test("the editor keeps every step of a policy, each control named", () => {
  const out = html(
    <PolicyEditor
      policy={policy}
      schedules={[schedule]}
      admin={false}
      onClose={none}
      onSaved={none}
    />,
  );
  assert.match(out, /Edit Web/);
  assert.match(out, /aria-label="Step 1, target 1: who"/);
  assert.match(out, /aria-label="Move step 2 up"/);
  assert.match(out, /A Group&#x27;s Managers/);
  // A group this person cannot list still shows as chosen.
  assert.match(out, /value="g1" selected=""/);
});

test("Page On-Call sends exactly one of policy, schedule and person", () => {
  assert.equal(pageBody("", "Down", "", 2), null);
  assert.equal(pageBody("team:1", "Down", "", 2), null);
  assert.deepEqual(pageBody("schedule:s1", " Down ", "", 1), {
    title: "Down",
    summary: "",
    severity: 1,
    scheduleId: "s1",
  });
  const out = html(
    <PageNow policies={[]} schedules={[schedule]} users={[]} onClose={none} />,
  );
  assert.match(out, /value="schedule:s1" selected=""/);
  assert.doesNotMatch(out, /Escalation Policies/);
});

test("test results name the person or the Alerter", () => {
  assert.equal(
    testLine({ username: "sam", kind: "webpush", ok: true, message: "" }),
    "sam, push: sent",
  );
  assert.equal(
    testLine({ alerter: "Voice", kind: "webhook", ok: false, message: "503" }),
    "Voice (webhook): failed, 503",
  );
});

const shift = (userId: string, day: number): Shift => ({
  layer: "Primary",
  userId,
  name: userId,
  starts: `2099-01-0${day}T09:00:00Z`,
  ends: `2099-01-0${day + 1}T09:00:00Z`,
});

test("only coming shifts of one's own can be given away", () => {
  const past = { ...shift("me", 1), starts: "2020-01-01T09:00:00Z" };
  const mine = swapChoices([past, shift("me", 2), shift("sam", 3)], "me");
  assert.deepEqual(
    mine.map((s) => s.starts),
    ["2099-01-02T09:00:00Z"],
  );
  const dialog = (shifts: Shift[]) =>
    html(
      <RequestSwap
        schedule={schedule}
        shifts={shifts}
        me="me"
        onClose={none}
        onSaved={none}
      />,
    );
  assert.match(dialog([shift("me", 2), shift("sam", 3)]), /Ask for the Swap/);
  assert.match(dialog([shift("sam", 3)]), /no coming shift here/);
});

test("a swap reads from the side of whoever looks at it", () => {
  const x = {
    fromUserId: "a",
    from: "alex",
    toUserId: "s",
    to: "sam",
    schedule: "Payments",
    starts: "2099-01-02T09:00:00Z",
    ends: "2099-01-03T09:00:00Z",
    returnStarts: null,
    returnEnds: null,
  } as Swap;
  assert.match(swapLine(x, "s"), /^alex asks you to take Payments/);
  assert.match(swapLine(x, "a"), /^You asked sam to take Payments/);
});

test("each delivery stage has a word and a tone", () => {
  assert.deepEqual(Object.keys(deliveryWord), Object.keys(deliveryTone));
  assert.equal(deliveryWord.acknowledged, "Acknowledged");
  assert.equal(kindWord("webpush"), "Push");
  assert.equal(kindWord("email"), "email");
});
