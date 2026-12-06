import { renderToStaticMarkup } from "react-dom/server";
import { Rocket } from "lucide-react";
import { assert, test } from "../modules/observe/lib/testing";
import { Button, Spinner } from "./Button";
import { LoadingPlaceholder, Skeleton } from "./Skeleton";
import {
  MIN_VISIBLE,
  nextVisibility,
  RouteLoading,
  SHOW_DELAY,
  TopProgress,
} from "./TopProgress";

const html = (el: React.ReactElement) => renderToStaticMarkup(el);

test("an idle Button is a plain button with its label", () => {
  const out = html(
    <Button className="primary" busyLabel="Deploying…">
      <Rocket size={16} />
      Deploy Changes
    </Button>,
  );
  assert.match(out, /^<button class="primary" data-busy-control="">/);
  assert.doesNotMatch(out, /aria-busy/);
  assert.match(out, /Deploy Changes<\/button>$/);
});

test("a busy Button shows the spinner and its in-progress wording", () => {
  const out = html(
    <Button busy busyLabel="Deploying…">
      <Rocket size={16} />
      Deploy Changes
    </Button>,
  );
  assert.match(out, /aria-busy="true"/);
  assert.match(
    out,
    /<span class="spinner " aria-hidden="true"><\/span>Deploying…/,
  );
  assert.doesNotMatch(out, /Deploy Changes|<svg/);
});

test("without busyLabel the spinner takes the leading icon's place", () => {
  const out = html(
    <Button busy>
      <Rocket size={16} />
      Pull
    </Button>,
  );
  assert.match(out, /class="spinner "/);
  assert.doesNotMatch(out, /<svg/);
  assert.match(out, /Pull<\/button>$/);
  // A lone label keeps its text after the spinner.
  assert.match(html(<Button busy>Save</Button>), /<\/span>Save<\/button>$/);
});

test("only an icon-only Button shows the spinner alone", () => {
  const out = html(
    <Button busy aria-label="Refresh">
      <Rocket size={16} />
    </Button>,
  );
  assert.match(
    out,
    /<span class="spinner " aria-hidden="true"><\/span><\/button>$/,
  );
  assert.doesNotMatch(out, /<svg/);
});

test("Spinner is hidden from screen readers", () => {
  assert.equal(
    html(<Spinner />),
    '<span class="spinner " aria-hidden="true"></span>',
  );
});

test("the placeholder is announced once, with the matching skeleton", () => {
  const table = html(<LoadingPlaceholder label="Loading Webhooks…" rows={2} />);
  assert.match(table, /role="status" aria-busy="true"/);
  assert.match(table, /<span class="sr-only">Loading Webhooks…<\/span>/);
  assert.match(table, /class="skeleton-table"/);
  // A header row and two rows of four columns.
  assert.equal(table.match(/class="skeleton /g)?.length, 12);
  for (const [kind, cls] of [
    ["card", "skeleton-card"],
    ["stats", "skeleton-stats"],
    ["detail", "skeleton-detail"],
    ["dialog", "skeleton-dialog"],
  ] as const)
    assert.match(html(<LoadingPlaceholder kind={kind} />), new RegExp(cls));
  assert.match(html(<LoadingPlaceholder inset />), /loading-placeholder inset/);
  assert.match(
    html(<Skeleton width={40} height={12} round />),
    /class="skeleton round " style="width:40px;height:12px" aria-hidden="true"/,
  );
});

test("the placeholder is a status named Loading", () => {
  const out = html(<LoadingPlaceholder />);
  assert.match(out, /role="status" aria-busy="true" aria-label="Loading…"/);
});

test("a table placeholder can show its real header, or none", () => {
  const out = html(
    <LoadingPlaceholder headers={["Name", "State", "Created"]} rows={2} />,
  );
  assert.match(
    out,
    /<span class="skeleton-th" aria-hidden="true">Name<\/span><span class="skeleton-th" aria-hidden="true">State<\/span>/,
  );
  assert.match(out, /grid-template-columns:2fr repeat\(2, 1fr\)/);
  // Two rows of three bars; the header is text, not bars.
  assert.equal(out.match(/class="skeleton /g)?.length, 6);
  const bare = html(
    <LoadingPlaceholder headers={false} columns={5} rows={3} />,
  );
  assert.doesNotMatch(bare, /skeleton-th/);
  assert.equal(bare.match(/class="skeleton /g)?.length, 15);
});

test("a list placeholder has rows of a mark and two lines", () => {
  const out = html(<LoadingPlaceholder kind="list" rows={3} />);
  assert.match(out, /<ul class="skeleton-list" aria-hidden="true">/);
  assert.equal(out.match(/<li>/g)?.length, 3);
  assert.equal(out.match(/class="skeleton round /g)?.length, 3);
});

test("the top bar waits before showing and stays a moment once shown", () => {
  // No indicator for loads under about 300ms; once shown, about 500ms.
  assert.equal(SHOW_DELAY, 300);
  assert.equal(MIN_VISIBLE, 500);
  assert.deepEqual(nextVisibility(true, false, 0, 0), {
    show: false,
    recheck: SHOW_DELAY,
  });
  assert.deepEqual(nextVisibility(true, false, SHOW_DELAY, 0), { show: true });
  assert.deepEqual(nextVisibility(false, false, 0, 0), { show: false });
  assert.deepEqual(nextVisibility(false, true, 0, 100), {
    show: true,
    recheck: MIN_VISIBLE - 100,
  });
  assert.deepEqual(nextVisibility(false, true, 0, MIN_VISIBLE), {
    show: false,
  });
});

test("the top bar starts hidden; a route fallback shows its skeleton", () => {
  assert.equal(html(<TopProgress />), '<div class="top-progress-track"></div>');
  assert.match(
    html(<RouteLoading label="Opening Traces…" kind="detail" />),
    /Opening Traces…[\s\S]*skeleton-detail/,
  );
});
