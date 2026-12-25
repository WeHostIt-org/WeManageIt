// The steps of each page's setup checklist (components/SetupChecklist.tsx),
// from facts the page already reads. A fact that is null is not known and is
// never shown as missing. Links name the resource, so its page opens on it.
import { after, stateOf, type SetupStep } from "../components/SetupChecklist";

/** pageLink is a page's address, with what it opens on. */
export function pageLink(page: string, query: Record<string, string> = {}) {
  const q = new URLSearchParams(query).toString();
  return "#" + encodeURIComponent(page) + (q ? "?" + q : "");
}

const some = (n: number | null | undefined) =>
  n === null || n === undefined ? null : n > 0;
const many = (n: number, one: string, more = one + "s") =>
  `${n} ${n === 1 ? one : more}`;

export function environmentSteps(
  e: { id: string; name: string; agent: boolean },
  f: {
    connected: boolean | null;
    metrics: boolean | null;
    policies: number | null;
  },
  edit: () => void,
): SetupStep[] {
  return [
    {
      id: "connect",
      label: "Connect the Engine",
      state: stateOf(f.connected),
      detail: f.connected
        ? "WeManageIt reaches it."
        : "WeManageIt cannot reach it now.",
      go: e.agent ? pageLink("Servers") : edit,
    },
    {
      id: "agent",
      label: "Run the WeManageIt Agent",
      state: stateOf(e.agent),
      optional: true,
      detail: e.agent
        ? "Connected through its agent."
        : "The agent adds metrics, host details and backups.",
      go: pageLink("Servers"),
    },
    {
      id: "metrics",
      label: "Collect Metrics",
      state: after(e.agent, stateOf(f.metrics)),
      optional: true,
      detail: f.metrics
        ? "CPU, memory and disk are sampled."
        : e.agent
          ? "No sample has arrived yet."
          : "Needs the agent on the Server.",
      go: pageLink("Monitoring"),
    },
    {
      id: "backups",
      label: "Back Up This Server",
      state: after(e.agent, stateOf(some(f.policies))),
      optional: true,
      detail: f.policies
        ? many(f.policies, "enabled policy", "enabled policies")
        : `No enabled backup policy covers ${e.name}.`,
      go: pageLink("Backups", { tab: "policies", server: e.id }),
    },
  ];
}

export function backupSteps(f: {
  repositories: number;
  policies: number;
  copied: boolean | null;
  tested: boolean | null;
  objectives: boolean | null;
  drilled: boolean | null;
}): SetupStep[] {
  const repository = stateOf(f.repositories > 0),
    policy = after(repository, stateOf(f.policies > 0)),
    copied = after(policy, stateOf(f.copied));
  return [
    {
      id: "repository",
      label: "Add a Repository",
      state: repository,
      detail: f.repositories
        ? many(f.repositories, "repository", "repositories")
        : "Where backups are kept.",
      go: pageLink("Backups", { tab: "repositories" }),
    },
    {
      id: "policy",
      label: "Add a Backup Policy",
      state: policy,
      detail: f.policies
        ? many(f.policies, "policy", "policies")
        : "What to back up, from which Server and when.",
      go: pageLink("Backups", { tab: "policies" }),
    },
    {
      id: "run",
      label: "Finish a First Backup",
      state: copied,
      detail: f.copied
        ? "At least one recovery point exists."
        : "Run a policy, or wait for its schedule.",
      go: pageLink("Backups", { tab: "policies" }),
    },
    {
      id: "restore",
      label: "Pass a Restore Test",
      state: after(copied, stateOf(f.tested)),
      optional: true,
      detail: "Reads a snapshot back to prove it restores.",
      go: pageLink("Backups", { tab: "snapshots" }),
    },
    {
      id: "objective",
      label: "Set Recovery Objectives",
      state: stateOf(f.objectives),
      optional: true,
      detail: "How much data and time each service may lose.",
      go: pageLink("Recovery objectives"),
    },
    {
      id: "drill",
      label: "Run a Recovery Drill",
      state: after(copied, stateOf(f.drilled)),
      optional: true,
      detail: "Rehearses a recovery plan in a separate place.",
      go: pageLink("Recovery drills"),
    },
  ];
}

export function gitStackSteps(
  f: { environments: number; repositories: number; stacks: number },
  create: () => void,
): SetupStep[] {
  const environment = stateOf(f.environments > 0),
    repository = stateOf(f.repositories > 0);
  return [
    {
      id: "environment",
      label: "Connect a Docker Environment",
      state: environment,
      detail: "Where the Stack runs.",
      go: pageLink("Environments"),
    },
    {
      id: "repository",
      label: "Add the Git Repository",
      state: repository,
      detail: f.repositories
        ? many(f.repositories, "repository", "repositories")
        : "The repository that holds the Compose file.",
      go: pageLink("Git repositories"),
    },
    {
      id: "stack",
      label: "Create a Stack From It",
      state: after(
        environment === "done" ? repository : environment,
        stateOf(f.stacks > 0),
      ),
      detail: "Choose Git as the source of the new Stack.",
      go: create,
    },
  ];
}

export function notifySteps(f: {
  channels: number | null;
  routes: number | null;
  sending: number | null;
  sent: boolean | null;
}): SetupStep[] {
  const channel = stateOf(some(f.channels)),
    route = stateOf(some(f.routes)),
    sending = after(route, stateOf(some(f.sending)));
  return [
    {
      id: "channel",
      label: "Add a Channel",
      state: channel,
      detail: f.channels
        ? many(f.channels, "enabled Channel")
        : "Where messages go, such as email or chat.",
      go: pageLink("Channels"),
    },
    {
      id: "route",
      label: "Turn On a Route",
      state: route,
      detail: f.routes
        ? many(f.routes, "enabled route")
        : "Which events are sent, and what happens to them.",
      go: pageLink("Routes"),
    },
    {
      id: "send",
      label: "Send to a Channel or an Audience",
      state: sending,
      detail: f.sending
        ? many(f.sending, "route sends", "routes send") + " messages."
        : "No enabled route has a Send step with a recipient.",
      go: pageLink("Routes"),
    },
    {
      id: "delivered",
      label: "See a Message Arrive",
      state: after(sending, stateOf(f.sent)),
      optional: true,
      detail: f.sent
        ? "A route delivered in the last 7 days."
        : "Send a test from Channels.",
      go: pageLink("Channels"),
    },
  ];
}

export function databaseSteps(
  i: { source: string; status: string; hasLogin: boolean },
  f: { sampled: boolean | null; missing: number | null },
  go: { login: () => void; grants: () => void },
): SetupStep[] {
  const found = stateOf(i.status !== "gone"),
    login = after(found, stateOf(i.source === "core" || i.hasLogin)),
    sampled = after(login, stateOf(f.sampled));
  return [
    {
      id: "found",
      label: "Reach the Database",
      state: found,
      detail:
        i.status === "gone"
          ? "Its container is no longer on the Server."
          : "WeManageIt knows where it is.",
      go: go.login,
    },
    {
      id: "login",
      label: "Add a Monitoring Login",
      state: login,
      detail: "A login that can only read is enough.",
      go: go.login,
    },
    {
      id: "sample",
      label: "Read a First Sample",
      state: sampled,
      detail: f.sampled
        ? "Samples arrive."
        : "Check the address and the login if none arrives.",
      go: go.login,
    },
    {
      id: "grants",
      label: "Allow Every Reading",
      state: after(
        sampled,
        stateOf(f.missing === null ? null : f.missing === 0),
      ),
      optional: true,
      detail: f.missing
        ? many(f.missing, "reading is", "readings are") + " refused."
        : "The login may read what the page shows.",
      go: go.grants,
    },
  ];
}

export function siteSteps(
  s: {
    environmentId: string;
    environment: string;
    container: string;
    image: string;
    checkUrl: string;
    domains: string[];
    previewEnvironmentId: string;
  },
  edit: () => void,
): SetupStep[] {
  const server = stateOf(!!s.environmentId),
    runs = after(server, stateOf(!!s.container && !!s.image));
  return [
    {
      id: "source",
      label: "Connect the Git Repository",
      state: "done",
      detail: "Content is edited and published through it.",
      go: edit,
    },
    {
      id: "server",
      label: "Choose the Server",
      state: server,
      detail: s.environment || "Where the website's container runs.",
      go: edit,
    },
    {
      id: "container",
      label: "Name the Container and Image",
      state: runs,
      detail:
        s.container && s.image
          ? `${s.container} from ${s.image}`
          : "What a release replaces.",
      go: edit,
    },
    {
      id: "check",
      label: "Set the Address to Check",
      state: stateOf(!!s.checkUrl || s.domains.length > 0),
      optional: true,
      detail: "Opened after a release to see that the site answers.",
      go: edit,
    },
    {
      id: "preview",
      label: "Set Up Previews",
      state: stateOf(!!s.previewEnvironmentId),
      optional: true,
      detail: "Shows drafts on a Server before they go live.",
      go: edit,
    },
  ];
}

export function websiteSteps(
  f: { repositories: number | null; environments: number | null },
  connect: () => void,
): SetupStep[] {
  const repository = stateOf(some(f.repositories));
  return [
    {
      id: "repository",
      label: "Add the Git Repository",
      state: repository,
      detail: "The repository that holds the website's source.",
      go: pageLink("Git repositories"),
    },
    {
      id: "environment",
      label: "Connect a Docker Environment",
      state: stateOf(some(f.environments)),
      optional: true,
      detail: "Needed to publish: the website's container runs there.",
      go: pageLink("Environments"),
    },
    {
      id: "site",
      label: "Connect the Website",
      state: after(repository, "missing"),
      detail: "Choose the repository, its branch and its content folder.",
      go: connect,
    },
  ];
}

export function iacSteps(
  f: {
    images: number;
    projects: number;
    environments: number;
    runs: number;
  },
  create: string | (() => void) = pageLink("IaC projects"),
): SetupStep[] {
  const image = stateOf(f.images > 0),
    project = after(image, stateOf(f.projects > 0)),
    environment = after(project, stateOf(f.environments > 0));
  return [
    {
      id: "image",
      label: "Add a Runner Image",
      state: image,
      detail: "The tool that plans, such as OpenTofu, pinned by its digest.",
      go: pageLink("IaC runners"),
    },
    {
      id: "project",
      label: "Create a Project",
      state: project,
      detail: "A folder of a Git repository.",
      go: create,
    },
    {
      id: "environment",
      label: "Add an Environment",
      state: environment,
      detail: "The runner, network, limits and Credential of its plans.",
      go: pageLink("IaC projects"),
    },
    {
      id: "plan",
      label: "Run a First Plan",
      state: after(environment, stateOf(f.runs > 0)),
      detail: "A plan changes nothing.",
      go: pageLink("IaC projects"),
    },
  ];
}

export function iacProjectSteps(
  p: {
    image: string;
    repository: string;
    environments: { credentialId: string }[] | null;
    lastRun?: { state: string };
    webhook: boolean;
    pushPlans: boolean;
    mergeRequestPlans: boolean;
  },
  go: { edit: () => void; environment: () => void; plan: () => void },
): SetupStep[] {
  const environments = p.environments ?? [],
    environment = stateOf(environments.length > 0);
  return [
    {
      id: "source",
      label: "Choose the Repository and Image",
      state: stateOf(!!p.repository && !!p.image),
      detail: [p.repository, p.image].filter(Boolean).join(" with "),
      go: go.edit,
    },
    {
      id: "environment",
      label: "Add an Environment",
      state: environment,
      detail: environments.length
        ? many(environments.length, "environment")
        : "The runner, network and limits of its plans.",
      go: go.environment,
    },
    {
      id: "credential",
      label: "Give It a Credential",
      state: after(
        environment,
        stateOf(environments.some((e) => !!e.credentialId)),
      ),
      optional: true,
      detail: "Needed when the provider asks for a login.",
      go: go.plan,
    },
    {
      id: "plan",
      label: "Run a First Plan",
      state: after(environment, stateOf(!!p.lastRun)),
      detail: "A plan changes nothing.",
      go: go.plan,
    },
    {
      id: "webhook",
      label: "Plan on Push or Merge Request",
      state: stateOf(p.webhook && (p.pushPlans || p.mergeRequestPlans)),
      optional: true,
      detail: "A webhook starts plans when the repository changes.",
      go: go.edit,
    },
  ];
}

export function aiSteps(
  o: {
    killSwitch: boolean;
    canUse: boolean;
    cloudEnabled: number;
    localReady: number;
    rules: number;
    me: { calls: number };
  },
  open: (
    page: "AI policy" | "AI providers" | "AI permissions" | "AI assistant",
  ) => void,
): SetupStep[] {
  const on = stateOf(!o.killSwitch),
    provider = after(on, stateOf(o.cloudEnabled + o.localReady > 0));
  return [
    {
      id: "on",
      label: "Keep AI Turned On",
      state: on,
      detail: o.killSwitch
        ? "The kill switch is on, so nobody can use AI."
        : "The kill switch is off.",
      go: () => open("AI policy"),
    },
    {
      id: "right",
      label: "Hold the Use AI Right",
      state: stateOf(o.canUse),
      detail: "Given to people or groups in Identity & Access.",
      go: pageLink("Identity & access"),
    },
    {
      id: "provider",
      label: "Set Up a Provider",
      state: provider,
      detail: "A local model, or a cloud provider with a key.",
      go: () => open("AI providers"),
    },
    {
      id: "rules",
      label: "Choose What AI May Read",
      state: stateOf(o.rules > 0),
      optional: true,
      detail: o.rules
        ? many(o.rules, "permission rule")
        : "Without a rule, AI may do nothing on any page.",
      go: () => open("AI permissions"),
    },
    {
      id: "ask",
      label: "Ask the Assistant",
      state: after(
        provider === "done" ? stateOf(o.canUse) : provider,
        stateOf(o.me.calls > 0),
      ),
      optional: true,
      detail: "Try one question.",
      go: () => open("AI assistant"),
    },
  ];
}

export function costSteps(
  f: { plugins: number; manual: number; currency: string },
  go: { manual: () => void; settings: () => void },
): SetupStep[] {
  return [
    {
      id: "plugin",
      label: "Connect a Provider That Reports Costs",
      state: stateOf(f.plugins > 0),
      optional: f.manual > 0,
      detail: "Provider plugins read the bill every few hours.",
      go: pageLink("Marketplace"),
    },
    {
      id: "manual",
      label: "Add a Manual Cost",
      state: stateOf(f.manual > 0),
      optional: true,
      detail: "For licences, colocation or hardware no plugin reports.",
      go: go.manual,
    },
    {
      id: "currency",
      label: "Choose the Currency",
      state: stateOf(!!f.currency),
      optional: true,
      detail: `Totals are in ${f.currency}. Other currencies are converted.`,
      go: go.settings,
    },
  ];
}
