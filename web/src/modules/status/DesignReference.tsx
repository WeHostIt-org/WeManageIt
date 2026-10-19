import { useState, type ReactNode } from "react";
import { Check, Copy, Plus, Search } from "lucide-react";
import { examples, type Example, type Reference } from "./design";

const slotTag = (name: string) =>
  name.startsWith("wmi-") ? name : "wmi-" + name;

// DesignReference lists everything a template and its CSS can use: the
// slots WeManageIt fills, the classes its output carries, the custom
// properties the themes read, and examples to start from.
export default function DesignReference({
  reference,
  readOnly,
  onInsert,
  onExample,
}: {
  reference: Reference;
  readOnly: boolean;
  onInsert: (text: string) => void;
  onExample: (example: Example) => void;
}) {
  const [q, setQ] = useState("");
  const [copied, setCopied] = useState("");
  const [copyError, setCopyError] = useState("");
  const text = q.trim().toLowerCase();
  const has = (...parts: string[]) =>
    !text || parts.some((p) => p.toLowerCase().includes(text));

  const slots = reference.slots.filter((s) =>
    has(
      s.name,
      s.description,
      ...s.attributes.map((a) => a.name + " " + a.description),
    ),
  );
  const classes = reference.classes.filter((c) =>
    has(c.selector, c.description),
  );
  const variables = reference.variables.filter((v) =>
    has(v.name, v.description),
  );
  const shownExamples = examples.filter((e) => has(e.name, e.description));

  async function copy(key: string, value: string) {
    try {
      await navigator.clipboard.writeText(value);
      setCopyError("");
      setCopied(key);
      setTimeout(() => setCopied((c) => (c === key ? "" : c)), 2500);
    } catch {
      setCopyError(`Copy ${value} by hand; the clipboard is blocked.`);
    }
  }
  const copyButton = (key: string, value: string, what: string) => (
    <button
      type="button"
      className="text-button st-ref-copy"
      onClick={() => copy(key, value)}
    >
      {copied === key ? (
        <Check size={14} aria-hidden="true" />
      ) : (
        <Copy size={14} aria-hidden="true" />
      )}
      {copied === key ? "Copied" : "Copy"}
      <span className="sr-only"> {what}</span>
    </button>
  );

  return (
    <div className="st-ref">
      <label className="st-search st-ref-search">
        <Search size={16} aria-hidden="true" />
        <span className="sr-only">Filter the reference</span>
        <input
          type="search"
          placeholder="Filter slots, classes and properties"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
      </label>
      <p className="sr-only" role="status">
        {copied ? "Copied to the clipboard." : copyError}
      </p>
      {copyError && <p className="st-quiet">{copyError}</p>}

      {!text && (
        <RefSection title="How templates work">
          <div className="st-ref-prose">
            <p>
              A template is ordinary HTML with <strong>slots</strong>:{" "}
              <code>&lt;wmi-…&gt;</code> elements that WeManageIt fills with the
              page's live content, rendered and escaped by Core. Slots do the
              repeating, so there are no loops, conditions or expressions. An
              empty template uses the built-in layout.
            </p>
            <p>
              Templates are cleaned on save and again on every render. Scripts,
              styles, frames, forms and inputs are removed with their content,
              and so are event handlers and <code>style</code> attributes:
              styling belongs in the CSS.
            </p>
            <p>
              Links may be <code>http</code>, <code>https</code>,{" "}
              <code>mailto</code>, <code>#…</code> or relative. Images may be
              the page's own files (<code>assets/&lt;id&gt;</code>), inline PNG,
              JPEG, GIF and WebP images, and <code>https:</code> images when
              External images is on. Anything removed is listed under the editor
              with its line.
            </p>
          </div>
        </RefSection>
      )}

      {shownExamples.length > 0 && (
        <RefSection title="Examples">
          <ul className="st-ref-list">
            {shownExamples.map((ex) => (
              <li key={ex.id} className="st-ref-item">
                <div className="st-ref-head">
                  <strong>{ex.name}</strong>
                  {!readOnly && (
                    <button type="button" onClick={() => onExample(ex)}>
                      <Plus size={16} aria-hidden="true" />
                      {ex.template ? "Insert" : "Add to CSS"}
                      <span className="sr-only"> {ex.name}</span>
                    </button>
                  )}
                </div>
                <p>{ex.description}</p>
                <details>
                  <summary>Show the code</summary>
                  {ex.template && (
                    <pre className="st-ref-code">{ex.template}</pre>
                  )}
                  {ex.css && <pre className="st-ref-code">{ex.css}</pre>}
                </details>
              </li>
            ))}
          </ul>
        </RefSection>
      )}

      <RefSection title="Slots" count={slots.length}>
        {slots.length === 0 ? (
          <p className="st-quiet">
            {text ? "No slot matches." : "The slot list is not available."}
          </p>
        ) : (
          <ul className="st-ref-list">
            {slots.map((s) => {
              const tag = slotTag(s.name);
              return (
                <li key={s.name} className="st-ref-item">
                  <div className="st-ref-head">
                    <code className="st-ref-name">&lt;{tag}&gt;</code>
                    {readOnly
                      ? copyButton(
                          "slot:" + s.name,
                          s.example,
                          `the example of ${tag}`,
                        )
                      : s.example && (
                          <button
                            type="button"
                            onClick={() => onInsert(s.example)}
                          >
                            <Plus size={16} aria-hidden="true" />
                            Insert
                            <span className="sr-only">
                              {" "}
                              {tag} at the cursor
                            </span>
                          </button>
                        )}
                  </div>
                  <p>{s.description}</p>
                  {s.attributes.length > 0 && (
                    <dl className="st-ref-attrs">
                      {s.attributes.map((a) => (
                        <div key={a.name}>
                          <dt>
                            <code>{a.name}</code>
                          </dt>
                          <dd>
                            {a.description}
                            {a.values && (
                              <small>
                                Values: <code>{a.values}</code>
                              </small>
                            )}
                          </dd>
                        </div>
                      ))}
                    </dl>
                  )}
                  {s.example && <pre className="st-ref-code">{s.example}</pre>}
                </li>
              );
            })}
          </ul>
        )}
      </RefSection>

      <RefSection title="Classes" count={classes.length}>
        {classes.length === 0 ? (
          <p className="st-quiet">
            {text ? "No class matches." : "The class list is not available."}
          </p>
        ) : (
          <ul className="st-ref-rows">
            {classes.map((c) => (
              <li key={c.selector}>
                <code>{c.selector}</code>
                <span>{c.description}</span>
                {copyButton("class:" + c.selector, c.selector, c.selector)}
              </li>
            ))}
          </ul>
        )}
      </RefSection>

      <RefSection title="CSS custom properties" count={variables.length}>
        {variables.length === 0 ? (
          <p className="st-quiet">
            {text
              ? "No property matches."
              : "The property list is not available."}
          </p>
        ) : (
          <ul className="st-ref-rows">
            {variables.map((v) => (
              <li key={v.name}>
                <code>{v.name}</code>
                <span>{v.description}</span>
                {copyButton(
                  "var:" + v.name,
                  `var(${v.name})`,
                  `var(${v.name})`,
                )}
              </li>
            ))}
          </ul>
        )}
      </RefSection>
    </div>
  );
}

function RefSection({
  title,
  count,
  children,
}: {
  title: string;
  count?: number;
  children: ReactNode;
}) {
  return (
    <section className="st-ref-section">
      <h3>
        {title}
        {count !== undefined && <span className="tab-badge">{count}</span>}
      </h3>
      {children}
    </section>
  );
}
