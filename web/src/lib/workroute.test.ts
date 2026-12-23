import { assert, test } from "../modules/observe/lib/testing";
import {
  flatTarget,
  inWorkSidebar,
  isProjectPage,
  lastProject,
  projectSettingsHash,
  workHash,
  workRoute,
  workTabs,
} from "./workroute";
import { pageAreas, type Page } from "./workspaces";

test("a project's link names its tab and section", () => {
  assert.equal(workRoute("#Work projects"), null);
  assert.equal(workRoute("#work/OPS-1"), null);
  assert.equal(workRoute("#work-project/no spaces/board"), null);
  assert.equal(workRoute("#work-project/%E0%A4%A/board"), null);
  assert.equal(workRoute("#work-project/OPS")?.tab, "summary");
  assert.equal(workRoute("#work-project/ops/nonsense")?.tab, "summary");
  for (const t of workTabs)
    assert.equal(workRoute(workHash("OPS", t.id))?.tab, t.id);
  const board = workRoute(workHash("OPS", "board", { board: "b1", x: "" }));
  assert.equal(board?.key, "OPS");
  assert.equal(board?.params.get("board"), "b1");
  assert.equal(board?.params.has("x"), false);
  assert.equal(
    workRoute(projectSettingsHash("OPS", "workflows"))?.section,
    "workflows",
  );
  // The Change Calendar's link of a release.
  const release = workRoute("#work-project/OPS/versions");
  assert.deepEqual([release?.tab, release?.section], ["settings", "versions"]);
});

test("old flat links open the project they mean", () => {
  const projects = [
    { key: "OPS", viewedAt: "2026-12-01T10:00:00Z" },
    { key: "WEB", viewedAt: "2026-12-02T10:00:00Z" },
    {
      key: "OLD",
      viewedAt: "2026-12-03T10:00:00Z",
      archivedAt: "2026-12-04T10:00:00Z",
    },
    { key: "HELP", desk: true, viewedAt: "2026-11-01T10:00:00Z" },
  ];
  assert.equal(lastProject(projects)?.key, "WEB");
  assert.equal(lastProject([]), null);
  const to = (page: Page, hash: string) =>
    flatTarget(page, hash, projects, [{ id: "b1", projectKey: "OPS" }]);
  assert.equal(to("Work boards", "#Work%20boards"), "#work-project/WEB/board");
  assert.equal(
    to("Work boards", "#Work%20boards?board=b1"),
    "#work-project/OPS/board?board=b1",
  );
  assert.equal(
    to("Issues", "#Issues?project=OPS&type=t1"),
    "#work-project/OPS/list?type=t1",
  );
  // Filters over every project stay over every project.
  assert.equal(
    to("Issues", "#Issues?assignee=me"),
    "#Work filters?filter=all&category=open&assignee=me",
  );
  assert.equal(to("Issues", "#Issues"), "#work-project/WEB/list");
  assert.equal(to("Work queues", "#Work queues"), "#work-project/HELP/queues");
  assert.equal(flatTarget("Backlog", "#Backlog", []), "#Work projects");
});

test("the sidebar lists the Work level only", () => {
  const work = (Object.keys(pageAreas) as Exclude<Page, "Settings">[]).filter(
    (p) => pageAreas[p] === "Work",
  );
  assert.deepEqual(work.filter(inWorkSidebar), [
    "Your work",
    "Work projects",
    "Work filters",
    "Work dashboards",
    "Work plans",
    "Work goals",
    "Work teams",
    "Work settings",
  ]);
  assert.equal(work.filter(isProjectPage).length, workTabs.length);
});
