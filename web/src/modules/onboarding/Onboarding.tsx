// What the app shell shows of onboarding, in one place: it reads the
// person's state, opens the welcome page at a first sign-in, plays tours and
// What's New, and offers a page's own tour above the page. App.tsx tells it
// who is signed in and which pages they are offered.
import { useEffect, useMemo, useRef, useState } from "react";
import { message } from "../../lib/api";
import { leave } from "../../lib/leave-guard";
import { useLive } from "../../lib/live";
import { pageHash, pageTitle, type Page } from "../../lib/workspaces";
import { ErrorBox } from "../../components/ui";
import {
  clearOnboarding,
  loadOnboarding,
  openNewsEvent,
  openTourEvent,
  saveTour,
  startTour,
  useOnboarding,
} from "./model";
import { english, fill, tourLanguage, type TourLanguage } from "./languages";
import TourPlayer from "./Tour";
import {
  coreTour,
  findTour,
  fromPlugin,
  linkedTour,
  minutesText,
  offered,
  stepsFor,
  translated,
  type Tour,
  type TourContext,
  type TourStep,
} from "./tours";
import WhatsNew from "./WhatsNew";

// What the checklist reads, so it ticks itself while the page is open.
const checklistKeys = [
  "api:/me/onboarding",
  "api:/environments",
  "api:/uptime",
  "api:/alerters",
  "api:/backup-policies",
  "api:/git",
  "api:/auth",
  "api:/iam",
];

export function Onboarding({
  userId,
  page,
  context,
  onOpen,
  extraTours = [],
}: {
  userId: string;
  page: Page;
  context: TourContext;
  onOpen: (page: Page) => void;
  /** Tours from elsewhere, such as plugins. */
  extraTours?: readonly Tour[];
}) {
  const s = useOnboarding();
  const [playing, setPlaying] = useState<{
    tour: Tour;
    steps: TourStep[];
  } | null>(null);
  const [news, setNews] = useState(false);
  const [notice, setNotice] = useState("");
  const latest = useRef({ context, extraTours, goals: s?.goals ?? [], onOpen });
  latest.current = { context, extraTours, goals: s?.goals ?? [], onOpen };

  useEffect(() => {
    void loadOnboarding("/me/onboarding").catch(() => {});
    return clearOnboarding;
  }, [userId]);
  const unfinished = !!s && s.checklist.finished < s.checklist.total;
  useLive(checklistKeys, () => loadOnboarding().catch(() => undefined), {
    enabled: unfinished,
    poll: 60_000,
  });
  // Coming back from the page that did it is when a tick is expected.
  useEffect(() => {
    if (unfinished) void loadOnboarding().catch(() => {});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [page]);

  useEffect(() => {
    let live = true;
    const play = async (e: Event) => {
      const id = String((e as CustomEvent).detail || "core");
      // Its words first: the tour must not change language once it shows.
      const language = await tourLanguage();
      if (!live) return;
      const now = latest.current;
      const found = findTour(
        id,
        () => coreTour(now.goals, now.context.shown),
        now.extraTours,
      );
      const tour = found && translated(found, language);
      const steps = tour ? stepsFor(tour, now.context) : [];
      if (!tour || steps.length === 0)
        return setNotice("That tour is not available to you.");
      setNotice("");
      // A page tour starts on its page; unsaved input is asked about before
      // anything dims.
      leave(() => {
        if (tour.page) now.onOpen(tour.page);
        setPlaying({
          tour,
          steps: tour.page
            ? steps.map((x) => ({ ...x, page: x.page ?? tour.page }))
            : steps,
        });
      });
    };
    const show = () => setNews(true);
    window.addEventListener(openTourEvent, play);
    window.addEventListener(openNewsEvent, show);
    return () => {
      live = false;
      window.removeEventListener(openTourEvent, play);
      window.removeEventListener(openNewsEvent, show);
    };
  }, []);

  // A plugin's tour is about its page alone: it ends when that page is left,
  // and no link starts it, not even one followed on that page, where the
  // tour is still known while the address already names another.
  const strayed =
    !!playing &&
    fromPlugin(playing.tour.id) &&
    !extraTours.some((t) => t.id === playing.tour.id);
  useEffect(() => {
    if (strayed) setPlaying(null);
  }, [strayed]);
  const follow = useRef<() => boolean>(() => false);
  follow.current = () => {
    // A link that names a tour: /tour/<id>, kept as #Welcome?tour=<id>.
    const id = linkedTour(location.hash);
    if (!id) return false;
    history.replaceState(null, "", pageHash("Welcome"));
    if (fromPlugin(id))
      setNotice("A plugin's tour starts from the plugin's own page.");
    else startTour(id);
    return true;
  };

  // What opens by itself, once per sign-in: the welcome page on a first
  // visit, unless a link was followed; else the main tour where an
  // administrator asks for it; else What's New.
  const opened = useRef("");
  useEffect(() => {
    if (!s || opened.current === userId) return;
    opened.current = userId;
    if (follow.current()) return;
    if (s.showWelcome) {
      if (!location.hash) onOpen("Welcome");
    } else if (
      s.requireTour &&
      s.tours.core?.outcome !== "completed" &&
      !location.hash.startsWith(pageHash("Welcome"))
    )
      startTour();
    else if (s.showNews) setNews(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s, userId]);
  // The same link followed while signed in.
  useEffect(() => {
    const on = () => void follow.current();
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);

  return (
    <>
      {notice && (
        <div className="notice live-notice" role="status">
          <span>{notice}</span>
          <button type="button" onClick={() => setNotice("")}>
            Dismiss
          </button>
        </div>
      )}
      {playing && (
        <TourPlayer
          key={playing.tour.id}
          tour={playing.tour}
          steps={playing.steps}
          onOpen={onOpen}
          onEnd={(how) => {
            const { tour } = playing;
            setPlaying(null);
            // A tour that could not be noted is only offered again.
            void saveTour(tour.id, tour.version, how).catch(() => {});
          }}
        />
      )}
      {news && !playing && (
        <WhatsNew shown={context.shown} onClose={() => setNews(false)} />
      )}
    </>
  );
}

/** The language tours are in here: undefined for English, null until it is
 * known. */
function useTourLanguage(): TourLanguage | undefined | null {
  const [language, setLanguage] = useState<TourLanguage | undefined | null>(
    null,
  );
  useEffect(() => {
    let live = true;
    void tourLanguage().then((l) => live && setLanguage(l));
    return () => {
      live = false;
    };
  }, []);
  return language;
}

/** PageTourBanner offers the open page's tour once per version. */
export function PageTourBanner({
  tour,
  context,
}: {
  tour?: Tour;
  context: TourContext;
}) {
  const s = useOnboarding();
  const [error, setError] = useState("");
  const language = useTourLanguage();
  const words = useMemo(
    () => tour && language !== null && translated(tour, language),
    [tour, language],
  );
  if (
    !s?.hints ||
    !words ||
    s.showWelcome ||
    !offered(words, s.tours) ||
    stepsFor(words, context).length === 0
  )
    return null;
  const name = words.place ?? (words.page ? pageTitle(words.page) : "");
  const { code, banner } = words.language ?? english;
  return (
    <section className="tour-banner" aria-label="Page tour" lang={code}>
      <div>
        <strong>{fill(banner.question, { page: name })}</strong>
        <p>
          {fill(banner.about, { minutes: words.minutes, about: words.about })}
        </p>
        <ErrorBox error={error} />
      </div>
      <div className="tour-banner-actions">
        <button
          type="button"
          onClick={() => startTour(words.id)}
          title={minutesText(words)}
        >
          {banner.take}
        </button>
        <button
          type="button"
          onClick={() => {
            // The button goes away: focus moves to the page it was on.
            document.getElementById("main-content")?.focus();
            void saveTour(words.id, words.version, "dismissed").catch((e) =>
              setError(message(e)),
            );
          }}
        >
          {banner.later}
        </button>
      </div>
    </section>
  );
}
