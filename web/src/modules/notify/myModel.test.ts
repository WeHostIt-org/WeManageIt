import { assert, test } from "../observe/lib/testing";
import {
  dayList,
  itemLevel,
  itemTitle,
  itemTone,
  muteUntil,
  mutedNow,
  newRow,
  quietText,
  samePreferences,
  toggleFormat,
  validType,
  type PreferenceRow,
  type Preferences,
} from "./myModel";

const def: PreferenceRow = {
  eventType: "*",
  minLevel: "warning",
  formats: ["inbox", "email", "chat", "push"],
  digest: "off",
};

test("a row's boxes start from the default", () => {
  const row = newRow("gitlab.*", def);
  assert.deepEqual(row.formats, def.formats);
  const empty: PreferenceRow = { ...row, formats: [] };
  assert.deepEqual(toggleFormat(empty, def, "sms").formats, [
    "inbox",
    "email",
    "chat",
    "push",
    "sms",
  ]);
  assert.deepEqual(toggleFormat(row, def, "email").formats, [
    "inbox",
    "chat",
    "push",
  ]);
});

test("new rows name a type once", () => {
  assert.equal(validType(" GitLab.* ", []), "");
  assert.equal(validType("*", []), "Every type is the Default row.");
  assert.equal(validType("a b", []), "Event types have no spaces or slashes.");
  assert.equal(
    validType("gitlab.*", ["gitlab.*"]),
    "This event type already has a row.",
  );
});

test("quiet hours read briefly", () => {
  assert.equal(quietText(null), "Off");
  assert.equal(
    quietText({
      timezone: "Europe/London",
      days: [0, 1, 2, 3, 4, 5, 6],
      start: "22:00",
      end: "07:00",
    }),
    "22:00 – 07:00, every day · Europe/London",
  );
  assert.equal(dayList([5, 4, 3, 2, 1]), "weekdays");
  assert.equal(dayList([1, 3]), "Mon, Wed");
});

test("mutes end when chosen", () => {
  const now = new Date(2026, 10, 15, 21, 30);
  assert.equal(muteUntil("1h", now).getHours(), 22);
  const t = muteUntil("tomorrow", now);
  assert.equal(t.getDate(), 16);
  assert.equal(t.getHours(), 8);
  assert.equal(
    mutedNow({ mutedUntil: new Date(now.getTime() + 1000).toISOString() }, now),
    true,
  );
  assert.equal(mutedNow({ mutedUntil: null }, now), false);
});

test("the mute is not part of saving", () => {
  const p: Preferences = {
    default: def,
    types: [],
    quietHours: null,
    mutedUntil: null,
  };
  assert.equal(
    samePreferences(p, { ...p, mutedUntil: "2026-11-16T00:00:00Z" }),
    true,
  );
  assert.equal(samePreferences(p, { ...p, types: [newRow("x", def)] }), false);
});

test("inbox items read by event and level", () => {
  assert.equal(
    itemTitle({ event: "resolve", title: "Disk full" }),
    "Resolved: Disk full",
  );
  assert.equal(itemTone({ event: "resolve", level: "critical" }), "good");
  assert.equal(itemTone({ event: "event", level: "warning" }), "warn");
  assert.equal(itemTone({ event: "open", level: "info" }), "info");
  // The tone in words, so the inbox's dot is not colour alone.
  assert.equal(itemLevel({ event: "open", level: "critical" }), "Critical");
  assert.equal(itemLevel({ event: "event", level: "warning" }), "Warning");
  assert.equal(itemLevel({ event: "open", level: "info" }), "");
  assert.equal(itemLevel({ event: "resolve", level: "critical" }), "");
});
