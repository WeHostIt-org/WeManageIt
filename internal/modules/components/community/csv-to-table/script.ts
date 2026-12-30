// Splits CSV text into rows, with quoted cells as RFC 4180 has them.
function parse(text: string) {
  const rows: string[][] = [[]];
  let cell = "";
  let quoted = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quoted) {
      if (c === '"' && text[i + 1] === '"') cell += text[++i];
      else if (c === '"') quoted = false;
      else cell += c;
    } else if (c === '"' && cell === "") quoted = true;
    else if (c === ",") {
      rows.at(-1)!.push(cell);
      cell = "";
    } else if (c === "\n") {
      rows.at(-1)!.push(cell.replace(/\r$/, ""));
      cell = "";
      rows.push([]);
    } else cell += c;
  }
  if (cell !== "" || rows.at(-1)!.length > 0) rows.at(-1)!.push(cell);
  return rows.filter((r) => r.length > 1 || (r[0] ?? "") !== "");
}

const quote = (name: string) =>
  name
    .split(".")
    .map((p) => `"${p.replaceAll('"', '""')}"`)
    .join(".");

export async function main(file: { s3: string }, table: string, replace = false) {
  const [head, ...rows] = parse((await wmi.storage.readText(file)).replace(/^\ufeff/, ""));
  if (!head) throw new Error("The file is empty");
  const columns = head.map((h) => quote(h.trim())).join(", ");
  if (replace) await wmi.datatable.exec(`DELETE FROM ${quote(table)}`);
  // One statement for each batch of rows. PostgreSQL casts the texts to the
  // columns' types; empty cells become NULL.
  const batch = 500;
  for (let i = 0; i < rows.length; i += batch) {
    const part = rows
      .slice(i, i + batch)
      .map((r) => Object.fromEntries(head.map((h, n) => [h.trim(), r[n] === "" ? null : r[n] ?? null])));
    await wmi.datatable.exec(
      `INSERT INTO ${quote(table)} (${columns}) SELECT ${columns} FROM jsonb_populate_recordset(NULL::${quote(table)}, $1::jsonb)`,
      JSON.stringify(part),
    );
  }
  return { rows: rows.length };
}
