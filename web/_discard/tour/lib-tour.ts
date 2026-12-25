// startTour opens the guided tour (modules/tour/Tour.tsx), which App shows,
// from anywhere. To be replaced by the Onboarding tour engine when it merges.
export const tourEvent = "wmi:tour";
export const startTour = () => window.dispatchEvent(new Event(tourEvent));

let offered = false;
/** offerTour keeps what Core said at sign-in: off unless WMI_GUIDED_TOUR=on. */
export const offerTour = (on: boolean) => {
  offered = on;
};
/** tourOffered says whether to show the tour and the buttons that start it. */
export const tourOffered = () => offered;
