// Shortcuts lists the keys that work on every page and in the switcher. A
// page with keys of its own (the Flow builder, dashboards) lists them there.
import { Fragment } from "react";
import { Modal } from "../ui";

export const shortcuts: {
  title: string;
  keys: { keys: string[]; does: string }[];
}[] = [
  {
    title: "Anywhere",
    keys: [
      { keys: ["Ctrl", "K"], does: "Open or close search and the switcher" },
      { keys: ["/"], does: "Go to search, when you are not typing" },
      { keys: ["Esc"], does: "Close what is open" },
    ],
  },
  {
    title: "In The Switcher",
    keys: [
      { keys: ["↑"], does: "Go up a row, and from the top to search" },
      { keys: ["↓"], does: "Go down a row" },
      { keys: ["←"], does: "Go to the workspace before" },
      { keys: ["→"], does: "Go to the next workspace" },
      { keys: ["Enter"], does: "Open" },
    ],
  },
  {
    title: "While Searching",
    keys: [
      { keys: ["Ctrl", "Enter"], does: "Open the Search page" },
      { keys: ["Tab"], does: "Show the actions of a result" },
      { keys: [">"], does: "Type first to find commands" },
      { keys: ["#"], does: "Type first to find pages and settings" },
      { keys: ["?"], does: "Type first to find documentation" },
      { keys: ["@"], does: "Type first to find people" },
    ],
  },
];

export default function Shortcuts({ onClose }: { onClose: () => void }) {
  return (
    <Modal title="Keyboard Shortcuts" onClose={onClose} closeOnBackdrop>
      <div className="shortcut-list">
        {shortcuts.map((g) => (
          <section key={g.title}>
            <h3>{g.title}</h3>
            <dl>
              {g.keys.map((k) => (
                <div key={k.does}>
                  <dt>
                    {k.keys.map((key, i) => (
                      <Fragment key={key}>
                        {i > 0 && "+"}
                        <kbd>{key}</kbd>
                      </Fragment>
                    ))}
                  </dt>
                  <dd>{k.does}</dd>
                </div>
              ))}
            </dl>
          </section>
        ))}
        <p className="muted small">On a Mac, use Command in place of Ctrl.</p>
      </div>
    </Modal>
  );
}
