// The status-page design editor's data: drafts, published versions,
// starters, the reference of slots, and the preview.

export type Theme = "auto" | "dark" | "light";

export type Design = {
  version?: number;
  template: string;
  css: string;
  theme: string;
  author: string;
  updatedAt: string;
};

export type Starter = {
  id: string;
  name: string;
  description: string;
  template: string;
  css: string;
  theme?: string;
};

export type SlotAttribute = {
  name: string;
  values: string;
  description: string;
};

export type Reference = {
  slots: {
    name: string;
    attributes: SlotAttribute[];
    description: string;
    example: string;
  }[];
  classes: { selector: string; description: string }[];
  variables: { name: string; description: string }[];
};

export type DesignState = {
  published: Design | null;
  draft: Design | null;
  starters: Starter[];
  reference: Reference;
};

export type DesignVersion = {
  version: number;
  author: string;
  createdAt: string;
  theme: string;
};

// A finding is something the sanitizer removed or could not read, with
// where it was.
export type Finding = {
  kind: string;
  message: string;
  line: number;
  column: number;
};

export type Source = "template" | "css";

export type DesignInput = { template: string; css: string; theme: string };

// findingSource says which editor a finding belongs to. Kinds are
// removed-element, removed-attribute, removed-url, slot, limit (template)
// and css.
export const findingSource = (f: Finding): Source =>
  f.kind === "css" ? "css" : "template";

// DesignError keeps the findings the server returns with a refusal.
export class DesignError extends Error {
  constructor(
    text: string,
    readonly status: number,
    readonly findings: Finding[] = [],
  ) {
    super(text);
  }
}

// call is api() for the design routes: it keeps a refusal's findings, and
// can send a last save while the page is closing.
export async function call<T>(
  path: string,
  method = "GET",
  body?: unknown,
  keepalive = false,
): Promise<T> {
  const response = await fetch("/api/uptime/pages/" + path, {
    method,
    credentials: "same-origin",
    keepalive,
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await response
    .json()
    .catch(() => ({ error: "The server returned an unreadable response" }));
  if (!response.ok) {
    if (response.status === 401)
      window.dispatchEvent(new Event("session-expired"));
    throw new DesignError(
      data?.error || "Request failed",
      response.status,
      Array.isArray(data?.findings) ? data.findings : [],
    );
  }
  return data as T;
}

export const themeLabel = (t: string) =>
  t === "auto"
    ? "Follow the visitor"
    : t === "dark"
      ? "Dark"
      : t === "light"
        ? "Light"
        : t.charAt(0).toUpperCase() + t.slice(1);

// starterTheme is the theme a starter is drawn for.
export const starterTheme = (s: Starter, current: string) =>
  s.theme || (/light/i.test(s.id) ? "light" : current);

export type Example = {
  id: string;
  name: string;
  description: string;
  template?: string;
  css?: string;
};

// Examples are written only with documented slots, classes and
// properties (internal/modules/uptime/statuspage/base.css).
export const examples: Example[] = [
  {
    id: "light",
    name: "One big status light",
    description:
      "The verdict as one large light in the middle of the page, with open incidents under it.",
    template: `<main class="big-light">
  <wmi-logo></wmi-logo>
  <h1><wmi-text field="title"></wmi-text></h1>
  <wmi-overall></wmi-overall>
  <p class="big-light-updated"><wmi-updated></wmi-updated></p>
  <wmi-incidents limit="3"></wmi-incidents>
</main>
`,
    css: `/* One big status light */
.big-light {
  display: grid;
  justify-items: center;
  gap: 1.5rem;
  max-width: 40rem;
  margin: 0 auto;
  padding: 4rem 1rem;
  text-align: center;
}
.big-light .st-overall {
  flex-direction: column;
  padding: 2.5rem 3rem;
  border-radius: 999px;
  font-size: 1.5rem;
}
.big-light .st-overall .st-icon {
  width: 6rem;
  height: 6rem;
}
.big-light-updated {
  color: var(--st-text-muted);
}
`,
  },
  {
    id: "cards",
    name: "Grid of service cards",
    description:
      "Every monitor as its own card in a responsive grid, one column on phones.",
    template: `<section class="service-cards">
  <h2>Services</h2>
  <wmi-groups bars="30" uptime="30d"></wmi-groups>
</section>
`,
    css: `/* Grid of service cards */
.service-cards .st-monitors {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(16rem, 1fr));
  gap: 1rem;
}
.service-cards .st-monitor {
  padding: 1rem;
  border: 1px solid var(--st-edge);
  border-radius: var(--st-radius, 12px);
  background: var(--st-surface);
}
`,
  },
  {
    id: "brand",
    name: "Brand colours only (CSS)",
    description:
      "Keep the built-in layout and change only its colours, through the theme's custom properties.",
    css: `/* Brand colours only */
:root {
  --st-accent: #ff6a00;
  --st-canvas: #101418;
  --st-surface: #171c21;
}
:root[data-theme="light"] {
  --st-accent: #b34a00;
  --st-canvas: #fbf8f5;
  --st-surface: #ffffff;
}
`,
  },
];
