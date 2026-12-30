package appbuild

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Frameworks are the app templates.
var Frameworks = []string{"visual", "react", "svelte", "vanilla"}

// Template returns the starting files of a new app.
func Template(framework, name string) (map[string]string, error) {
	slug := strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 32
		}
		return '-'
	}, name), "-")
	if slug == "" {
		slug = "app"
	}
	files := map[string]string{
		"backend/hello.ts": `// A backend: the app calls it as backend.hello({ name }). It runs on
// WeManageIt's workers, with the app's execution policy.
export async function main(name: string = "world") {
  return { message: ` + "`Hello, ${name}!`" + `, at: new Date().toISOString() };
}
`,
		"src/app.css": `:root {
  font-family: system-ui, sans-serif;
  color-scheme: light dark;
}
body {
  margin: 0;
  padding: 24px;
}
button {
  font: inherit;
  padding: 6px 14px;
}
`,
	}
	if framework == "visual" {
		return map[string]string{
			VisualFile: `{
  "version": 1,
  "components": [],
  "queries": [],
  "state": {}
}
`,
			VisualCSS: `/* CSS for the whole app. The colors and corners below are the app's own;
   #name styles one component. */
:root {
  --accent: #1f5fd0;
  --radius: 8px;
}
`,
		}, nil
	}
	deps := map[string]string{}
	index := func(entry string) string {
		return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
</head>
<body>
<div id="app"></div>
<script type="module" src="/%s"></script>
</body>
</html>
`, escape(name), entry)
	}
	switch framework {
	case "react":
		deps["react"], deps["react-dom"] = "18.3.1", "18.3.1"
		files["index.html"] = index("src/main.tsx")
		files["src/main.tsx"] = `import { createRoot } from "react-dom/client";
import App from "./App";
import "./app.css";

createRoot(document.getElementById("app")!).render(<App />);
`
		files["src/App.tsx"] = `import { useState } from "react";
import { backend, user } from "wmi";

export default function App() {
  const [name, setName] = useState("world");
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  async function greet() {
    try {
      const who = await user();
      const result = await backend.hello<{ message: string }>({ name: name || who.username });
      setMessage(result.message);
      setError("");
    } catch (e) {
      setError((e as Error).message);
    }
  }
  return (
    <main>
      <h1>` + escape(name) + `</h1>
      <input value={name} onChange={(e) => setName(e.target.value)} aria-label="Name" />{" "}
      <button onClick={greet}>Greet</button>
      {message && <p role="status">{message}</p>}
      {error && <p role="alert">{error}</p>}
    </main>
  );
}
`
		files["tsconfig.json"] = `{
  "compilerOptions": {
    "target": "ES2020",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "jsx": "react-jsx",
    "strict": true,
    "skipLibCheck": true
  },
  "include": ["src", "wmi.d.ts"]
}
`
	case "svelte":
		deps["svelte"] = "5.1.0"
		files["index.html"] = index("src/main.ts")
		files["src/main.ts"] = `import { mount } from "svelte";
import App from "./App.svelte";
import "./app.css";

mount(App, { target: document.getElementById("app")! });
`
		files["src/App.svelte"] = `<script lang="ts">
  import { backend } from "wmi";

  let name = $state("world");
  let message = $state("");
  let error = $state("");

  async function greet() {
    try {
      const result = await backend.hello<{ message: string }>({ name });
      message = result.message;
      error = "";
    } catch (e) {
      error = (e as Error).message;
    }
  }
</script>

<main>
  <h1>` + escape(name) + `</h1>
  <input bind:value={name} aria-label="Name" />
  <button onclick={greet}>Greet</button>
  {#if message}<p role="status">{message}</p>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
</main>

<style>
  h1 {
    margin-top: 0;
  }
</style>
`
		files["tsconfig.json"] = `{
  "compilerOptions": {
    "target": "ES2020",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "strict": true,
    "skipLibCheck": true
  },
  "include": ["src", "wmi.d.ts"]
}
`
	case "vanilla":
		files["index.html"] = index("src/main.ts")
		files["src/main.ts"] = `import { backend } from "wmi";
import "./app.css";

const app = document.getElementById("app")!;
app.innerHTML = '<h1></h1><button>Greet</button><p role="status"></p>';
app.querySelector("h1")!.textContent = ` + fmt.Sprintf("%q", name) + `;
app.querySelector("button")!.addEventListener("click", async () => {
  const result = await backend.hello<{ message: string }>({ name: "world" });
  app.querySelector("p")!.textContent = result.message;
});
`
	default:
		return nil, fmt.Errorf("choose a framework: %s", strings.Join(Frameworks, ", "))
	}
	p := map[string]any{"name": slug, "private": true, "type": "module"}
	if len(deps) > 0 {
		p["dependencies"] = deps
	}
	raw, _ := json.MarshalIndent(p, "", "  ")
	files["package.json"] = string(raw) + "\n"
	return files, nil
}
