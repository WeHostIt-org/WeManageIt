import "./app.css";

const before = document.getElementById("before") as HTMLTextAreaElement;
const after = document.getElementById("after") as HTMLTextAreaElement;
const summary = document.getElementById("summary")!;
const result = document.getElementById("result")!;

type Line = { sign: " " | "-" | "+"; text: string };

// The longest common lines, found from the end, then read from the start.
function compare(a: string[], b: string[]): Line[] {
  const common = Array.from({ length: a.length + 1 }, () => new Uint32Array(b.length + 1));
  for (let i = a.length - 1; i >= 0; i--)
    for (let j = b.length - 1; j >= 0; j--)
      common[i][j] =
        a[i] === b[j] ? common[i + 1][j + 1] + 1 : Math.max(common[i + 1][j], common[i][j + 1]);
  const out: Line[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      out.push({ sign: " ", text: a[i++] });
      j++;
    } else if (j >= b.length || (i < a.length && common[i + 1][j] >= common[i][j + 1]))
      out.push({ sign: "-", text: a[i++] });
    else out.push({ sign: "+", text: b[j++] });
  }
  return out;
}

function show() {
  result.replaceChildren();
  if (!before.value && !after.value) {
    summary.textContent = "Paste a text on each side.";
    return;
  }
  const a = before.value.split("\n");
  const b = after.value.split("\n");
  if (a.length * b.length > 16_000_000) {
    summary.textContent = "These texts are too long to compare here.";
    return;
  }
  const lines = compare(a, b);
  const count = (sign: string) => lines.filter((l) => l.sign === sign).length;
  summary.textContent =
    count("-") + count("+") === 0
      ? "Both texts are the same."
      : `${count("-")} lines removed, ${count("+")} added.`;
  for (const l of lines) {
    const row = document.createElement("span");
    row.className = l.sign === "-" ? "removed" : l.sign === "+" ? "added" : "";
    row.textContent = `${l.sign} ${l.text}\n`;
    result.append(row);
  }
}

before.addEventListener("input", show);
after.addEventListener("input", show);
show();
