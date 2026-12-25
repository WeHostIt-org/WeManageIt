import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { ErrorSummary } from "./ErrorSummary";
import { seconds, shortError } from "../lib/errorSummary";

const explained = {
  code: "repository-locked",
  summary: "The repository is locked by another operation.",
  fix: "Wait for the other operation to end.",
  section: "Repository Locked",
};

test("an explained error leads with its summary and guide, and keeps the original", () => {
  const html = renderToStaticMarkup(
    <ErrorSummary text="unable to create lock: PID 7" explained={explained} />,
  );
  assert(html.includes(explained.summary) && html.includes(explained.fix));
  assert(html.includes('href="#wiki/common-errors/repository-locked"'));
  assert(html.includes("unable to create lock: PID 7"));
  assert(html.indexOf(explained.summary) < html.indexOf("<details"));
});

test("a short unknown error is shown whole, a long one folded", () => {
  const short = renderToStaticMarkup(<ErrorSummary text="exit status 1" />);
  assert(short.includes("exit status 1") && !short.includes("<details"));
  const long = renderToStaticMarkup(<ErrorSummary text={"a\nsecond line"} />);
  assert(long.includes("<details") && long.includes("second line"));
  assert(renderToStaticMarkup(<ErrorSummary text=" " />) === "");
});

test("a first line is cut at a word, a long token at the limit", () => {
  const words = shortError("word ".repeat(60));
  assert(words.text.length <= 161 && words.text.endsWith("word…"));
  assert(!words.whole && shortError("x".repeat(400)).text.length === 161);
  assert(shortError(" one line \n").whole);
});

test("times read in whole units", () => {
  assert(seconds(0.4) === "less than a second");
  assert(seconds(1.2) === "1 second" && seconds(45.6) === "46 seconds");
  assert(seconds(125) === "2 min 5 s" && seconds(3600) === "1 h");
  assert(seconds(59.7) === "1 min" && seconds(5430) === "1 h 30 min");
});
