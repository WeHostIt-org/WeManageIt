// searchEverything opens Global Search with a query, from another search
// box such as the Builder's command bar (GlobalSearch.tsx listens).
export const searchEverythingEvent = "wmi:search-everything";
export function searchEverything(query: string) {
  window.dispatchEvent(
    new CustomEvent(searchEverythingEvent, { detail: query }),
  );
}
