// The workspace's own fields: what they hold, how a value reads, and the
// filters that a list of companies keeps in its address.
import { day, type Values } from "./model";

export type Target = "company" | "contact" | "deal" | "person";
export type FieldKind =
  "text" | "number" | "date" | "yesno" | "one" | "many" | "link" | "person";
export type Option = { id: string; name: string };
export type OwnFieldInput = {
  target: Target;
  name: string;
  kind: FieldKind;
  choices: Option[];
  inTable: boolean;
  required: boolean;
  revision: number;
};
export type OwnField = OwnFieldInput & { id: string; used: number };

export const targets: readonly (readonly [Target, string])[] = [
  ["company", "Companies"],
  ["contact", "Contacts"],
  ["deal", "Deals"],
  ["person", "People"],
];
export const fieldKinds: readonly (readonly [FieldKind, string])[] = [
  ["text", "Text"],
  ["number", "Number"],
  ["date", "Date"],
  ["yesno", "Yes or No"],
  ["one", "One of a List"],
  ["many", "Several of a List"],
  ["link", "Link"],
  ["person", "Person"],
];
export const isList = (kind: FieldKind) => kind === "one" || kind === "many";

/** choicesOf reads choices written one a line. A line that stays, or takes
 * the place of a choice that is gone, keeps that choice's ID: it is renamed
 * everywhere. */
export function choicesOf(text: string, before: Option[]): Option[] {
  const names = text
      .split("\n")
      .map((s) => s.trim())
      .filter(Boolean),
    same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase(),
    gone = before.filter((c) => !names.some((n) => same(n, c.name)));
  // Only as many lines as before: then a new name replaced an old one.
  const renamed = names.length === before.length;
  return names.map((name, i) => {
    const kept = before.find((c) => same(c.name, name));
    if (kept) return { id: kept.id, name };
    const was = renamed && gone.includes(before[i]) ? before[i] : undefined;
    return { id: was?.id ?? "", name };
  });
}

/** lostChoices are those a change takes away from the records that have
 * them. */
export const lostChoices = (before: Option[], after: Option[]) =>
  before.filter((c) => !after.some((x) => x.id === c.id));

/** valueText is a value as people read it. */
export function valueText(
  f: Pick<OwnField, "kind" | "choices">,
  value: string | undefined,
  people: Option[] = [],
): string {
  if (f.kind === "yesno") return value === "true" ? "Yes" : "No";
  if (!value) return "";
  switch (f.kind) {
    case "date":
      return day(value);
    case "number":
      return new Intl.NumberFormat(undefined, {
        maximumFractionDigits: 6,
      }).format(Number(value));
    case "one":
    case "many": {
      const ids = value.split(",");
      return f.choices
        .filter((c) => ids.includes(c.id))
        .map((c) => c.name)
        .join(", ");
    }
    case "person":
      return people.find((p) => p.id === value)?.name ?? "Someone who left";
  }
  return value;
}

/** sent are the values of a form: those of fields it knows. */
export function sent(fields: OwnField[] | undefined, values: Values) {
  // A form whose fields did not load sends none, and changes none.
  if (!fields) return undefined;
  return Object.fromEntries(
    fields.map((f) => [f.id, values[f.id] ?? ""]).filter(([, v]) => v),
  );
}

export type SavedListInput = {
  name: string;
  query: string;
  shared: boolean;
  revision: number;
};
export type SavedList = SavedListInput & {
  id: string;
  mine: boolean;
  by: string;
  total: number;
};
export type SavedLists = { lists: SavedList[]; atRisk: number; all: number };

const kept = ["q", "kind", "owner", "archived", "health", "sort"];

/** filtersIn are the parts of an address that say which companies a list
 * shows, and in which order. */
export const filtersIn = (address: Record<string, string>) =>
  Object.fromEntries(
    Object.entries(address)
      .filter(([k, v]) => v && (kept.includes(k) || k.startsWith("field.")))
      .sort(([a], [b]) => (a < b ? -1 : 1)),
  );

/** queryOf writes filters the one way, so that two can be compared. */
export const queryOf = (filters: Record<string, string>) =>
  new URLSearchParams(filtersIn(filters)).toString();

/** switched is an address with other filters: those there now go. */
export const switched = (
  address: Record<string, string>,
  query: string,
  list: string,
): Record<string, string> => ({
  ...Object.fromEntries(Object.keys(filtersIn(address)).map((k) => [k, ""])),
  ...filtersIn(Object.fromEntries(new URLSearchParams(query))),
  list,
});

export type Scheme = { id: string; name: string; example: string };
/** schemes are the kinds of tax numbers that are checked, by country. */
export const schemes: Scheme[] = [
  {
    id: "ca-gst",
    name: "Canada, GST/HST",
    example: "123456782 RT0001",
  },
  { id: "ca-qst", name: "Canada, QST", example: "1234567890 TQ0001" },
  { id: "us-ein", name: "United States, EIN", example: "12-3456789" },
  { id: "gb-vat", name: "United Kingdom, VAT", example: "980 7806 84" },
  ...(
    [
      ["at", "Austria", "U12345678"],
      ["be", "Belgium", "0123456789"],
      ["bg", "Bulgaria", "123456789"],
      ["hr", "Croatia", "12345678901"],
      ["cy", "Cyprus", "12345678X"],
      ["cz", "Czechia", "12345678"],
      ["dk", "Denmark", "12345678"],
      ["ee", "Estonia", "123456789"],
      ["fi", "Finland", "12345678"],
      ["fr", "France", "12345678901"],
      ["de", "Germany", "123456789"],
      ["el", "Greece", "123456789"],
      ["hu", "Hungary", "12345678"],
      ["ie", "Ireland", "1234567WA"],
      ["it", "Italy", "12345678901"],
      ["lv", "Latvia", "12345678901"],
      ["lt", "Lithuania", "123456789"],
      ["lu", "Luxembourg", "12345678"],
      ["mt", "Malta", "12345678"],
      ["nl", "Netherlands", "123456789B01"],
      ["xi", "Northern Ireland", "123456789"],
      ["pl", "Poland", "1234567890"],
      ["pt", "Portugal", "123456789"],
      ["ro", "Romania", "1234567890"],
      ["sk", "Slovakia", "1234567890"],
      ["si", "Slovenia", "12345678"],
      ["es", "Spain", "X12345678"],
      ["se", "Sweden", "123456789001"],
    ] as const
  ).map(([id, country, example]) => ({
    id: "eu-" + id,
    name: country + ", VAT",
    example,
  })),
  { id: "other", name: "Another Country", example: "" },
];
export const schemeName = (id: string) =>
  schemes.find((s) => s.id === id)?.name ?? id;

/** taxNumberText is a number with the letters it goes by. */
export function taxNumberText(scheme: string, number: string) {
  if (scheme.startsWith("eu-"))
    return scheme.slice(3).toUpperCase() + " " + number;
  if (scheme === "gb-vat") return "GB " + number;
  if (scheme === "ca-gst" || scheme === "ca-qst")
    return number.replace(/([A-Z]{2}\d{4})$/, " $1");
  return number;
}

export const termsText = (days: number) =>
  days === 0 ? "Due at Once" : days === 1 ? "1 Day" : `${days} Days`;
export const usualTerms = [0, 15, 30, 45, 60];
