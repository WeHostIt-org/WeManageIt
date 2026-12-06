import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { Brand, Field, TableWrap } from "./ui";
import { nextTabIndex } from "./workspace";

const html = (el: React.ReactElement) => renderToStaticMarkup(el);

test("a required control's Field says Required in words", () => {
  const out = html(
    <Field label="Name">
      <input required />
    </Field>,
  );
  assert.match(
    out,
    /<label for="[^"]+">Name<span class="field-required" aria-hidden="true"> Required<\/span><\/label>/,
  );
  assert.match(out, /<input required="" id="/);
});

test("an optional control's Field has no marker", () => {
  assert.doesNotMatch(
    html(
      <Field label="Name">
        <input />
      </Field>,
    ),
    /field-required/,
  );
});

test("required on Field marks a group and tells assistive technology", () => {
  const group = html(
    <Field label="Members" required>
      <>
        <input />
        <input />
      </>
    </Field>,
  );
  assert.match(group, /<span class="field-required"> Required<\/span>/);
  const single = html(
    <Field label="Port" required>
      <input />
    </Field>,
  );
  assert.match(single, /aria-required="true"/);
  assert.doesNotMatch(single, /aria-hidden/);
});

test("labels that already say required or optional are not marked twice", () => {
  for (const label of [
    "Note (optional)",
    "Email (Required)",
    "id (query, required)",
  ])
    assert.doesNotMatch(
      html(
        <Field label={label}>
          <input required />
        </Field>,
      ),
      /field-required/,
    );
});

test("arrow keys, Home and End move between tabs and wrap", () => {
  assert.equal(nextTabIndex("ArrowRight", 0, 3), 1);
  assert.equal(nextTabIndex("ArrowRight", 2, 3), 0);
  assert.equal(nextTabIndex("ArrowLeft", 0, 3), 2);
  assert.equal(nextTabIndex("Home", 2, 3), 0);
  assert.equal(nextTabIndex("End", 0, 3), 2);
  assert.equal(nextTabIndex("Enter", 0, 3), -1);
  assert.equal(nextTabIndex("ArrowRight", 0, 0), -1);
});

test("a table wrapper is a named, focusable scroll region", () => {
  assert.equal(
    html(
      <TableWrap label="Containers">
        <table />
      </TableWrap>,
    ),
    '<div class="table-wrap" tabindex="0" role="region" aria-label="Containers"><table></table></div>',
  );
  assert.match(
    html(
      <TableWrap label="Ports" className="compact">
        <table />
      </TableWrap>,
    ),
    /class="table-wrap compact"/,
  );
});

test("a long hint is help text; a short or kept one always shows", () => {
  const long = "The claim whose value names new accounts, such as email.";
  assert.match(
    html(
      <Field label="Claim" hint={long}>
        <input />
      </Field>,
    ),
    /<small id="[^"]+" class="help-text">/,
  );
  assert.doesNotMatch(
    html(
      <Field label="Tenants" hint="One per line.">
        <input />
      </Field>,
    ),
    /help-text/,
  );
  assert.doesNotMatch(
    html(
      <Field label="Claim" hint={long} keepHint>
        <input />
      </Field>,
    ),
    /help-text/,
  );
});

test("the wordmark links home only where asked", () => {
  assert.match(html(<Brand home />), /^<a class="brand" href="\/"/);
  assert.match(html(<Brand />), /^<div class="brand">/);
});
