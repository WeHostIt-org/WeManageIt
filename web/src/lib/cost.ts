// costText is what one AI request cost: small amounts keep the digits that
// say something, and a model without a price has no cost to show.
export function costText(usd?: number): string {
  if (usd === undefined) return "";
  if (usd > 0 && usd < 0.0001) return "under $0.0001";
  return "$" + usd.toFixed(usd > 0 && usd < 0.1 ? 4 : 2);
}
