import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { fieldFor, labelTerm, splitError } from "./formErrors";
import { Field } from "../components/ui";

const signIn = {
  token: ["setup token", "token"],
  username: "username",
  password: "password",
};

test("an error naming one field goes to that field", () => {
  assert.equal(
    fieldFor("Password must contain 12–72 bytes", signIn),
    "password",
  );
  assert.equal(
    fieldFor("Invalid setup token. Check the server startup log.", signIn),
    "token",
  );
});

test("an error naming several fields, or none, stays on the form", () => {
  assert.equal(fieldFor("Invalid username or password", signIn), undefined);
  assert.equal(
    fieldFor(
      "Use a username of 3–64 characters and a password of 12–72 bytes",
      signIn,
    ),
    undefined,
  );
  assert.equal(fieldFor("Account unavailable", signIn), undefined);
});

test("terms match whole words only", () => {
  assert.equal(fieldFor("The passwords do not match", signIn), undefined);
  assert.equal(fieldFor("Unknown tokenizer", signIn), undefined);
});

test("a term inside another field's longer term does not count", () => {
  const terms = {
    current: ["current password"],
    next: ["new password", "password"],
  };
  assert.equal(fieldFor("Current password is incorrect", terms), "current");
  assert.equal(fieldFor("New password is too short", terms), "next");
  assert.equal(fieldFor("Password is too short", terms), "next");
});

test("patterns and hyphenated phrases match", () => {
  assert.equal(
    fieldFor(
      "Use five cron fields: minute hour day-of-month month day-of-week",
      {
        expression: /cron/i,
        timezone: "timezone",
      },
    ),
    "expression",
  );
  assert.equal(
    fieldFor("Use a valid missed-run policy", { policy: "missed run policy" }),
    "policy",
  );
});

test("splitError places the message and drops the request ID on a field", () => {
  const e = Object.assign(new Error("Password must contain 12–72 bytes"), {
    requestId: "req-1",
  });
  assert.deepEqual(splitError(e, signIn), {
    form: "",
    fields: { password: "Password must contain 12–72 bytes" },
  });
  const other = Object.assign(new Error("Account unavailable"), {
    requestId: "req-2",
  });
  assert.deepEqual(splitError(other, signIn), {
    form: "Account unavailable (Request ID: req-2)",
    fields: {},
  });
  assert.deepEqual(splitError("Unknown timezone", { timezone: "timezone" }), {
    form: "",
    fields: { timezone: "Unknown timezone" },
  });
});

test("Field shows an error under the control and links it", () => {
  const html = renderToStaticMarkup(
    <Field label="Username" hint="3 to 64 characters." error="Name taken">
      <input name="username" required />
    </Field>,
  );
  const id = /<input[^>]* id="([^"]+)"/.exec(html)?.[1];
  assert.ok(id, html);
  assert.match(html, /class="field field-invalid"/);
  assert.match(html, /aria-invalid="true"/);
  assert.match(
    html,
    new RegExp(`aria-describedby="${id}-hint ${id}-error"`),
    html,
  );
  assert.match(
    html,
    new RegExp(
      `<small id="${id}-error" class="field-error" role="alert"><svg[^>]*aria-hidden="true"[\\s\\S]*?<span>Name taken</span></small>`,
    ),
    html,
  );
  // The error comes before the hint, right under the control.
  assert.ok(html.indexOf("field-error") < html.indexOf(`${id}-hint"`));
});

test("Field works for selects and textareas, and keeps their own links", () => {
  const select = renderToStaticMarkup(
    <Field label="Role" error="Choose a role">
      <select aria-describedby="other">
        <option>Viewer</option>
      </select>
    </Field>,
  );
  assert.match(select, /<select aria-describedby="other [^"]+-error"/);
  assert.match(select, /aria-invalid="true"/);
  const area = renderToStaticMarkup(
    <Field label="Notes" error="Too long">
      <textarea />
    </Field>,
  );
  assert.match(area, /<textarea[^>]*aria-invalid="true"/);
});

test("Field without an error has no error marks", () => {
  const html = renderToStaticMarkup(
    <Field label="Username">
      <input />
    </Field>,
  );
  assert.doesNotMatch(html, /aria-invalid|field-error|field-invalid/);
  assert.doesNotMatch(html, /aria-describedby/);
});

test("Field marks a wrapped component's control after it renders", () => {
  // A non-native child is marked in an effect (not run on the server);
  // the message still shows and the control is not wrongly marked.
  const html = renderToStaticMarkup(
    <Field label="Pick" error="Choose one">
      <div>
        <input />
      </div>
    </Field>,
  );
  assert.match(html, /field-error/);
  assert.doesNotMatch(html, /<div aria-invalid/);
});

test("a Field label becomes the phrase an ErrorBox error is matched on", () => {
  assert.equal(labelTerm("Client private key (PEM)"), "Client private key");
  assert.equal(labelTerm("  SMTP   host "), "SMTP host");
  const terms = {
    0: labelTerm("SMTP host"),
    1: labelTerm("Port"),
    2: labelTerm("Sender"),
  };
  assert.equal(
    fieldFor("Enter the SMTP host, a port, and tls", terms),
    undefined,
  );
  assert.equal(fieldFor("Enter the sender address", terms), "2");
});
