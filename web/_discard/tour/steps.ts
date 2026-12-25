// What the guided tour shows (docs/TOUR.md): data only, so any tour engine can
// use it. Titles are Title Case, texts are one or two plain sentences.
import type { Page } from "../../lib/workspaces";

export type TourStep = { page: Page; title: string; text: string };

export const tourSteps: TourStep[] = [
  {
    page: "Overview",
    title: "Start Here",
    text: "The Overview shows what needs you first: open alerts, approvals and servers with a problem.",
  },
  {
    page: "Servers",
    title: "Your Servers",
    text: "Each server runs an agent that connects out to WeManageIt. Open one for its usage, containers, logs and updates.",
  },
  {
    page: "Compose stacks",
    title: "Stacks",
    text: "A Stack is a Compose file with its containers. Edit it here or keep it in Git, and deploy it with a review first.",
  },
  {
    page: "Monitors",
    title: "Monitors",
    text: "Monitors check your sites and services from here and from your servers. Status pages show the results to others.",
  },
  {
    page: "Explore",
    title: "Metrics And Logs",
    text: "Search logs, draw metrics and set alert rules. The agents send the data without extra software.",
  },
  {
    page: "Backups",
    title: "Backups",
    text: "Policies say what to back up, when, and where to. A restore test shows that a backup really works.",
  },
  {
    page: "Actions",
    title: "Automation",
    text: "Actions run your scripts, and Flows join them into steps with approvals. Both can run on a schedule.",
  },
  {
    page: "Alerts",
    title: "Alerts",
    text: "Everything that goes wrong arrives here. Choose who hears about it, and how, in the notification routes.",
  },
];

/** stepsFor are the steps whose pages the person has. */
export const stepsFor = (pages: readonly string[]) =>
  tourSteps.filter((s) => pages.includes(s.page));
