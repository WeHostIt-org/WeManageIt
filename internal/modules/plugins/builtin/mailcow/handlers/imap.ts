// A small IMAP client for mailbox links: it signs in to mailcow's Dovecot
// as a mailbox through the Dovecot master user (user*master), and shares,
// subscribes and reads folders with the ACL extension (RFC 4314), the same
// way SOGo shares folders. It reaches mailcow's own host on the IMAP port,
// over TLS unless mailcow's address is plain http (tests).

import { Ctx } from "./lib.ts";

const enc = new TextEncoder();
const dec = new TextDecoder();

// Dovecot's ACL rights as RFC 4314 letters: lookup, read, write-seen,
// write, insert, post, write-deleted, expunge, create, delete.
export const RIGHTS: Record<string, string> = { full: "lrswipkxte", read: "lr" };

export function masterLogin(ctx: Ctx): { user: string; password: string } {
  const c = ctx.connection as Record<string, unknown>;
  const user = String(c.masterUser ?? "").trim();
  const password = String(c.masterPassword ?? "");
  if (!user || !password) {
    throw new Error(
      "Mailbox links need mailcow's Dovecot master user. Set DOVECOT_MASTER_USER and DOVECOT_MASTER_PASS in mailcow.conf, run docker compose up -d, and enter them in this plugin's Connection.",
    );
  }
  return { user: user.includes("@") ? user : `${user}@mailcow.local`, password };
}

export function quote(s: string): string {
  if (/[\r\n\0]/.test(s)) throw new Error(`Invalid IMAP name: ${JSON.stringify(s)}`);
  return `"${s.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`;
}

export class Imap {
  private buf = new Uint8Array(0);
  private tag = 0;
  private constructor(private conn: Deno.Conn) {}

  // open signs in as mailbox, through the master user.
  static async open(ctx: Ctx, mailbox: string): Promise<Imap> {
    const { user, password } = masterLogin(ctx);
    const url = new URL(String(ctx.connection.url));
    const port = Number((ctx.connection as Record<string, unknown>).imapPort) || 993;
    let conn: Deno.Conn;
    try {
      conn =
        url.protocol === "http:"
          ? await Deno.connect({ hostname: url.hostname, port })
          : await Deno.connectTls({ hostname: url.hostname, port });
    } catch (e) {
      throw new Error(`Could not reach mailcow's IMAP at ${url.hostname}:${port}: ${(e as Error).message}`);
    }
    const imap = new Imap(conn);
    try {
      const greeting = await imap.line();
      if (!greeting.startsWith("* OK")) throw new Error(`Dovecot greeted with ${greeting}`);
      await imap.run(`LOGIN ${quote(`${mailbox}*${user}`)} ${quote(password)}`).catch((e) => {
        throw new Error(
          `Dovecot refused the master login for ${mailbox} (${(e as Error).message}). Check the master user and password, and that ${mailbox} exists.`,
        );
      });
    } catch (e) {
      imap.close();
      throw e;
    }
    return imap;
  }

  close() {
    try {
      this.conn.close();
    } catch {
      // Already closed.
    }
  }

  async logout() {
    await this.run("LOGOUT").catch(() => {});
    this.close();
  }

  private async fill(): Promise<boolean> {
    const chunk = new Uint8Array(16384);
    const n = await this.conn.read(chunk);
    if (n === null) return false;
    const next = new Uint8Array(this.buf.length + n);
    next.set(this.buf);
    next.set(chunk.subarray(0, n), this.buf.length);
    this.buf = next;
    return true;
  }

  private async bytes(n: number): Promise<Uint8Array> {
    while (this.buf.length < n) if (!(await this.fill())) throw new Error("Dovecot closed the connection");
    const out = this.buf.slice(0, n);
    this.buf = this.buf.slice(n);
    return out;
  }

  // line reads one response line, with any literals ({n}) inlined as
  // quoted strings so callers parse one form.
  async line(): Promise<string> {
    let out = "";
    for (;;) {
      let i = this.buf.indexOf(10);
      while (i < 0) {
        if (!(await this.fill())) throw new Error("Dovecot closed the connection");
        i = this.buf.indexOf(10);
      }
      const part = dec.decode(this.buf.slice(0, i)).replace(/\r$/, "");
      this.buf = this.buf.slice(i + 1);
      const literal = part.match(/\{(\d+)\}$/);
      if (!literal) return out + part;
      const body = dec.decode(await this.bytes(Number(literal[1])));
      out += part.slice(0, -literal[0].length) + quote(body);
    }
  }

  // run sends a command and returns its untagged lines; a NO or BAD answer
  // is an error with Dovecot's text.
  async run(command: string): Promise<string[]> {
    const tag = `w${++this.tag}`;
    await this.conn.write(enc.encode(`${tag} ${command}\r\n`));
    const lines: string[] = [];
    for (;;) {
      const l = await this.line();
      if (l.startsWith(tag + " ")) {
        const rest = l.slice(tag.length + 1);
        if (!rest.startsWith("OK")) throw new Error(rest.replace(/^(NO|BAD)\s*/, "") || rest);
        return lines;
      }
      lines.push(l);
    }
  }

  // folders lists the signed-in mailbox's own selectable folders, without
  // other users' shared folders.
  async folders(): Promise<string[]> {
    const out: string[] = [];
    for (const l of await this.run(`LIST "" "*"`)) {
      const m = l.match(/^\* LIST \(([^)]*)\) (?:"(?:[^"\\]|\\.)*"|NIL) (.+)$/i);
      if (!m) continue;
      if (/\\Noselect|\\NonExistent/i.test(m[1])) continue;
      const name = unquote(m[2]);
      if (name === "Shared" || name.startsWith("Shared/")) continue;
      out.push(name);
    }
    return out.sort((a, b) => (a === "INBOX" ? -1 : b === "INBOX" ? 1 : a.localeCompare(b)));
  }

  // rights reads the rights an identifier has on a folder.
  async rights(folder: string, who: string): Promise<string> {
    for (const l of await this.run(`GETACL ${quote(folder)}`)) {
      const tokens = tokenize(l.replace(/^\* ACL /i, ""));
      for (let i = 1; i + 1 < tokens.length; i += 2) if (tokens[i].toLowerCase() === who.toLowerCase()) return tokens[i + 1];
    }
    return "";
  }

  async subscriptions(prefix: string): Promise<string[]> {
    const out: string[] = [];
    for (const l of await this.run(`LSUB "" ${quote(prefix + "*")}`)) {
      const m = l.match(/^\* LSUB \(([^)]*)\) (?:"(?:[^"\\]|\\.)*"|NIL) (.+)$/i);
      if (m) out.push(unquote(m[2]));
    }
    return out;
  }
}

function unquote(s: string): string {
  s = s.trim();
  if (!s.startsWith('"')) return s;
  return s.slice(1, -1).replace(/\\(.)/g, "$1");
}

// tokenize splits an IMAP response into atoms and quoted strings.
function tokenize(s: string): string[] {
  const out: string[] = [];
  const re = /"((?:[^"\\]|\\.)*)"|(\S+)/g;
  for (let m; (m = re.exec(s)); ) out.push(m[1] !== undefined ? m[1].replace(/\\(.)/g, "$1") : m[2]);
  return out;
}
