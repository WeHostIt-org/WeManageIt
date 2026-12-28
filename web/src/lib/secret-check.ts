// Before a text is saved where many people read (Docs, Work), Core looks for
// secrets in it. This asks the person what to do when it finds some. The
// answer names lines and kinds, never a secret.
import { api } from "./api";
import {
  confirmAction,
  type ConfirmOptions,
} from "../components/ConfirmDialog";

export type TextFinding = { line: number; what: string };

/** warning is the sentence for what was found. */
export function warning(found: TextFinding[]): string {
  const list = found
    .slice(0, 5)
    .map((f) => `${f.what} on line ${f.line}`)
    .join("; ");
  const more = found.length > 5 ? `; and ${found.length - 5} more` : "";
  return `Everyone who can read this text could use it, and it stays in the history. Found: ${list}${more}.`;
}

/** mayHoldText is true when a text holds no secret Core can find, or the
 * person saves it anyway. It never stops a save because the check failed. */
export async function mayHoldText(
  text: string,
  ask: (o: ConfirmOptions) => Promise<boolean> = confirmAction,
  check: (text: string) => Promise<TextFinding[]> = (t) =>
    api<TextFinding[]>("/secret-check", "POST", { text: t }),
): Promise<boolean> {
  if (!text.trim()) return true;
  let found: TextFinding[];
  try {
    found = await check(text);
  } catch {
    return true;
  }
  if (!Array.isArray(found) || found.length === 0) return true;
  return ask({
    title: "Save a Text with a Secret?",
    body: warning(found),
    confirmLabel: "Save Anyway",
    danger: true,
  });
}
