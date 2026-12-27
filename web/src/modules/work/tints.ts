/** The colours a person or an epic may have; red and green stay for what
 * they mean elsewhere. */
export const tints = ["violet", "pink", "teal", "blue", "amber"] as const;

/** tintOf gives the same id the same colour everywhere and every time. */
export function tintOf(id: string): (typeof tints)[number] {
  let sum = 0;
  for (const c of id) sum = (sum * 31 + c.charCodeAt(0)) >>> 0;
  return tints[sum % tints.length];
}
