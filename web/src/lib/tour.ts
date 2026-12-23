// startTour opens the guided tour (modules/tour/Tour.tsx), which App shows,
// from anywhere.
export const tourEvent = "wmi:tour";
export const startTour = () => window.dispatchEvent(new Event(tourEvent));
