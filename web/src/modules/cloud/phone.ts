// usePhone follows the width at which tables become cards.
import { useEffect, useState } from "react";
import { CARDS_QUERY } from "../../lib/tableCards";

export function usePhone() {
  const [phone, setPhone] = useState(
    () =>
      typeof window !== "undefined" && window.matchMedia(CARDS_QUERY).matches,
  );
  useEffect(() => {
    const m = window.matchMedia(CARDS_QUERY);
    const on = () => setPhone(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return phone;
}
