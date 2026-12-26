// How .env contents are coloured (EnvEditor.tsx), as rules for the editor's
// tokenizer, after what Core accepts (docs/STACKS.md, Environment and shared
// values): comments, KEY=value and single-line quoted values, with
// $VARIABLES and bao:// references inside them. What Core refuses, such as
// "export", is marked. Every colour comes from the editor's own theme.
const variable = /\$\{[^}\s]*\}|\$[A-Za-z_]\w*/;

export const dotenv = {
  defaultToken: "attribute.value",
  tokenizer: {
    root: [
      [/^\s*#.*$/, "comment"],
      [/[A-Za-z_][\w.-]*(?=\s*=)/, "variable"],
      [/\s*=\s*/, { token: "delimiter", next: "@value" }],
      [/\s+/, "white"],
      [/[^\s=]+/, "invalid"],
    ],
    // A value ends with its line, closed quotes or not.
    value: [
      [/^/, { token: "", next: "@pop" }],
      [/\s+#.*$/, "comment"],
      [/(bao|azurekv|awssm):\/\/\S+/, "keyword"],
      [/"/, { token: "string", next: "@double" }],
      [/'/, { token: "string", next: "@single" }],
      [variable, "variable"],
      [/\s+/, "white"],
      [/[^\s"'$]+|./, "attribute.value"],
    ],
    double: [
      [/^/, { token: "", next: "@pop" }],
      [/\\./, "string.escape"],
      [variable, "variable"],
      [/"/, { token: "string", next: "@pop" }],
      [/[^\\"$]+|./, "string"],
    ],
    single: [
      [/^/, { token: "", next: "@pop" }],
      [/'/, { token: "string", next: "@pop" }],
      [/[^']+/, "string"],
    ],
  },
};
