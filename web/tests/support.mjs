// Shared helpers for the browser suites in this folder.

// fieldLabel matches a form control's label exactly, with or without the
// " Required" marker that Field adds to the label of a required control
// (components/ui.tsx). Use it as page.getByLabel(fieldLabel("Name")) where
// an exact label lookup is wanted.
export function fieldLabel(name) {
  return new RegExp(
    "^" + name.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&") + "( Required)?$",
  );
}
