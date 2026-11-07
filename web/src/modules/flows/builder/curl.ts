// Importing a cURL command into an HTTP Request node (core.http): the
// method, URL, query parameters, headers and body. Credentials in the
// command (Authorization, cookies, -u, API key headers) are left out, with
// a notice: a Credential holds secrets, never the node's parameters.

export type CurlImport = {
  // parameters are the node's request parameters to set; the others
  // (timeout, pagination) stay as they are.
  parameters: Record<string, unknown>;
  notices: string[];
};

type Pair = { name: string; value: string };

// The parameters an import replaces.
export const CURL_PARAMS = [
  "method",
  "url",
  "query",
  "headers",
  "bodyType",
  "json",
  "raw",
  "contentType",
  "bodyFields",
];

const METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"];

// Headers that carry a secret: dropped, with a notice.
const SECRET_HEADER =
  /^(authorization|proxy-authorization|cookie|x-api-key|api-key|apikey|x-auth-token|x-access-token|x-csrf-token|x-xsrf-token)$/i;

// Flags with no value that change nothing here.
const IGNORED = new Set([
  "-s",
  "--silent",
  "-S",
  "--show-error",
  "-L",
  "--location",
  "-k",
  "--insecure",
  "-v",
  "--verbose",
  "-i",
  "--include",
  "--compressed",
  "-f",
  "--fail",
  "-#",
  "--progress-bar",
  "-N",
  "--no-buffer",
  "--http1.1",
  "--http2",
]);
// Flags whose value is not imported.
const SKIPPED_WITH_VALUE = new Set([
  "-o",
  "--output",
  "-m",
  "--max-time",
  "--connect-timeout",
  "--retry",
  "-w",
  "--write-out",
  "-x",
  "--proxy",
  "--cacert",
  "--cert",
  "--key",
  "-c",
  "--cookie-jar",
]);

// words splits a shell command into its words: single and double quotes,
// backslash escapes, and lines continued with \, ^ (cmd) or ` (PowerShell).
export function words(command: string): string[] {
  const s = command.replace(/[\\^`]\r?\n/g, " ");
  const out: string[] = [];
  let cur = "";
  let has = false;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === "'") {
      const end = s.indexOf("'", i + 1);
      if (end < 0) throw new Error("A single quote is not closed.");
      cur += s.slice(i + 1, end);
      has = true;
      i = end;
    } else if (c === '"') {
      i++;
      for (; i < s.length && s[i] !== '"'; i++) {
        if (s[i] === "\\" && i + 1 < s.length && '"\\$`'.includes(s[i + 1]))
          i++;
        cur += s[i];
      }
      if (i >= s.length) throw new Error("A double quote is not closed.");
      has = true;
    } else if (c === "$" && s[i + 1] === "'") {
      // $'…' keeps \n and \t as what they stand for.
      let j = i + 2;
      for (; j < s.length && s[j] !== "'"; j++) {
        if (s[j] === "\\" && j + 1 < s.length) {
          j++;
          cur += { n: "\n", t: "\t", r: "\r" }[s[j]] ?? s[j];
        } else cur += s[j];
      }
      if (j >= s.length) throw new Error("A quote is not closed.");
      has = true;
      i = j;
    } else if (c === "\\" && i + 1 < s.length) {
      cur += s[++i];
      has = true;
    } else if (/\s/.test(c)) {
      if (has) out.push(cur);
      cur = "";
      has = false;
    } else {
      cur += c;
      has = true;
    }
  }
  if (has) out.push(cur);
  return out;
}

function splitQuery(q: string): Pair[] {
  return q
    .split("&")
    .filter(Boolean)
    .map((part) => {
      const at = part.indexOf("=");
      const raw = (v: string) => {
        try {
          return decodeURIComponent(v.replace(/\+/g, " "));
        } catch {
          return v;
        }
      };
      return at < 0
        ? { name: raw(part), value: "" }
        : { name: raw(part.slice(0, at)), value: raw(part.slice(at + 1)) };
    });
}

// parseCurl reads a cURL command. It throws when it is not one.
export function parseCurl(command: string): CurlImport {
  const w = words(command.trim());
  if (w[0]?.toLowerCase() === "curl" || w[0]?.toLowerCase() === "curl.exe")
    w.shift();
  if (!w.length)
    throw new Error(
      "Paste a cURL command, such as curl https://api.example.com.",
    );
  const notices: string[] = [];
  const headers: Pair[] = [];
  const data: string[] = [];
  const form: Pair[] = [];
  const dropped = new Set<string>();
  const ignored = new Set<string>();
  let url = "";
  let method = "";
  let get = false;
  let jsonFlag = false;

  const header = (h: string) => {
    const at = h.indexOf(":");
    if (at <= 0) return;
    const name = h.slice(0, at).trim();
    const value = h.slice(at + 1).trim();
    if (SECRET_HEADER.test(name)) dropped.add(`the ${name} header`);
    else headers.push({ name, value });
  };

  for (let i = 0; i < w.length; i++) {
    let flag = w[i];
    let value: string | undefined;
    const next = () => {
      if (value !== undefined) return value;
      if (i + 1 >= w.length) throw new Error(`${flag} needs a value.`);
      return w[++i];
    };
    if (flag.startsWith("--") && flag.includes("=")) {
      value = flag.slice(flag.indexOf("=") + 1);
      flag = flag.slice(0, flag.indexOf("="));
    } else if (/^-[A-Za-z]./.test(flag) && !flag.startsWith("--")) {
      // -XPOST, -H'…', or bundled flags such as -sSL.
      const letter = flag.slice(0, 2);
      if ("XHdFuAebo".includes(flag[1])) {
        value = flag.slice(2);
        flag = letter;
      } else {
        const rest = flag.slice(1).split("");
        if (rest.every((c) => IGNORED.has("-" + c) || c === "G" || c === "I")) {
          for (const c of rest) {
            if (c === "G") get = true;
            if (c === "I") method = "HEAD";
          }
          continue;
        }
      }
    }
    if (!flag.startsWith("-") || flag === "-") {
      if (!url) url = flag;
      else ignored.add(flag);
      continue;
    }
    switch (flag) {
      case "-X":
      case "--request":
        method = next().toUpperCase();
        break;
      case "--url":
        url = next();
        break;
      case "-H":
      case "--header":
        header(next());
        break;
      case "-A":
      case "--user-agent":
        headers.push({ name: "User-Agent", value: next() });
        break;
      case "-e":
      case "--referer":
        headers.push({ name: "Referer", value: next() });
        break;
      case "-d":
      case "--data":
      case "--data-raw":
      case "--data-binary":
      case "--data-ascii":
      case "--data-urlencode": {
        const v = next();
        if (v.startsWith("@") && flag !== "--data-raw") {
          notices.push(
            `The body read from the file ${v.slice(1)} is not imported.`,
          );
          break;
        }
        data.push(
          flag === "--data-urlencode" && !v.includes("=")
            ? encodeURIComponent(v)
            : flag === "--data-urlencode"
              ? v.slice(0, v.indexOf("=") + 1) +
                encodeURIComponent(v.slice(v.indexOf("=") + 1))
              : v,
        );
        break;
      }
      case "--json":
        jsonFlag = true;
        data.push(next());
        break;
      case "-F":
      case "--form":
      case "--form-string": {
        const v = next();
        const at = v.indexOf("=");
        if (at <= 0) break;
        const name = v.slice(0, at);
        const val = v.slice(at + 1);
        if (val.startsWith("@") || val.startsWith("<"))
          notices.push(
            `The file in the form field ${name} is not imported; send a file from the item with File field.`,
          );
        else form.push({ name, value: val });
        break;
      }
      case "-u":
      case "--user":
        next();
        dropped.add("the user and password (-u)");
        break;
      case "-b":
      case "--cookie":
        next();
        dropped.add("the cookies (-b)");
        break;
      case "--oauth2-bearer":
        next();
        dropped.add("the bearer token");
        break;
      case "-G":
      case "--get":
        get = true;
        break;
      case "-I":
      case "--head":
        method = "HEAD";
        break;
      default:
        if (IGNORED.has(flag)) break;
        if (SKIPPED_WITH_VALUE.has(flag)) {
          next();
          ignored.add(flag);
          break;
        }
        ignored.add(flag);
    }
  }

  if (!url) throw new Error("The command has no URL.");
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(url)) url = "https://" + url;
  let query: Pair[] = [];
  const q = url.indexOf("?");
  if (q >= 0) {
    const hash = url.indexOf("#", q);
    query = splitQuery(url.slice(q + 1, hash < 0 ? undefined : hash));
    url = url.slice(0, q);
  }
  if (get && data.length) {
    query.push(...splitQuery(data.join("&")));
    data.length = 0;
  }
  if (!method) method = data.length || form.length ? "POST" : "GET";
  if (!METHODS.includes(method)) {
    notices.push(
      `The method ${method} is not one HTTP Request sends; it is GET.`,
    );
    method = "GET";
  }

  const p: Record<string, unknown> = { method, url };
  const typeAt = headers.findIndex(
    (h) => h.name.toLowerCase() === "content-type",
  );
  const contentType = typeAt >= 0 ? headers[typeAt].value : "";
  const withBody = ["POST", "PUT", "PATCH", "DELETE"].includes(method);
  const body = data.join("&");
  if ((data.length || form.length) && !withBody) {
    notices.push(
      `A ${method} request sends no body here; the body is left out.`,
    );
    p.bodyType = "none";
  } else if (form.length) {
    p.bodyType = "multipart";
    p.bodyFields = form;
    if (typeAt >= 0) headers.splice(typeAt, 1);
  } else if (data.length) {
    let parsed: unknown;
    let isJSON = false;
    try {
      parsed = JSON.parse(body);
      isJSON = true;
    } catch {
      /* Not JSON. */
    }
    if (
      jsonFlag ||
      /json/i.test(contentType) ||
      (!contentType && isJSON && /^\s*[[{]/.test(body))
    ) {
      p.bodyType = "json";
      p.json = isJSON ? JSON.stringify(parsed, null, 2) : body;
      if (typeAt >= 0) headers.splice(typeAt, 1);
      if (jsonFlag) {
        const accept = headers.findIndex(
          (h) => h.name.toLowerCase() === "accept",
        );
        if (accept >= 0 && headers[accept].value === "application/json")
          headers.splice(accept, 1);
      }
    } else if (!contentType || /x-www-form-urlencoded/i.test(contentType)) {
      p.bodyType = "form";
      p.bodyFields = splitQuery(body);
      if (typeAt >= 0) headers.splice(typeAt, 1);
    } else {
      p.bodyType = "raw";
      p.raw = body;
      p.contentType = contentType;
      headers.splice(typeAt, 1);
    }
  } else p.bodyType = "none";
  p.query = query;
  p.headers = headers;

  if (dropped.size)
    notices.unshift(
      `Left out ${[...dropped].join(", ")}: choose a Credential under Authentication for the secret instead.`,
    );
  if (ignored.size) notices.push(`Not imported: ${[...ignored].join(", ")}.`);
  return { parameters: p, notices };
}
