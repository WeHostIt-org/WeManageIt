import { createServer } from "node:https";
import { execFileSync } from "node:child_process";
import { createSign, generateKeyPairSync } from "node:crypto";
import { readFileSync } from "node:fs";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's own identity provider through the browser (docs/TENANTS.md,
// "Sign-In") against a real, disposable Core and an OpenID Connect provider
// this test runs: adding and testing it, a new person's sign-in, group
// roles, connecting an account, an email domain, and turning the platform's
// sign-in off. Set WMI_BASE_URL, WMI_SETUP_TOKEN, WMI_FIXTURE_CERT and
// WMI_FIXTURE_KEY (a certificate for 127.0.0.1), and WMI_DATABASE_URL to
// mark the domain's DNS record as found, as there is no DNS here.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN, WMI_FIXTURE_CERT, WMI_FIXTURE_KEY, WMI_DATABASE_URL } =
  process.env;
if (!base || !WMI_SETUP_TOKEN || !WMI_FIXTURE_CERT || !WMI_DATABASE_URL)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({ path: `${shots}/sign-in-${name}.png`, fullPage: true });

// The provider: whoever `who` is, signs in at once.
const { privateKey, publicKey } = generateKeyPairSync("rsa", {
  modulusLength: 2048,
});
const b64 = (v) => Buffer.from(JSON.stringify(v)).toString("base64url");
let who = {},
  nonce = "";
const cert = readFileSync(WMI_FIXTURE_CERT, "utf8");
const idp = createServer(
  { cert, key: readFileSync(WMI_FIXTURE_KEY) },
  (req, res) => {
    const u = new URL(req.url, issuer);
    const json = (v) => {
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify(v));
    };
    if (u.pathname === "/.well-known/openid-configuration")
      return json({
        issuer,
        authorization_endpoint: issuer + "/authorize",
        token_endpoint: issuer + "/token",
        jwks_uri: issuer + "/keys",
        response_types_supported: ["code"],
        subject_types_supported: ["public"],
        id_token_signing_alg_values_supported: ["RS256"],
      });
    if (u.pathname === "/keys")
      return json({
        keys: [
          {
            ...publicKey.export({ format: "jwk" }),
            kid: "k",
            alg: "RS256",
            use: "sig",
          },
        ],
      });
    if (u.pathname === "/authorize") {
      nonce = u.searchParams.get("nonce");
      // Back to this Core: its public address is not a real one here.
      const back = new URL(u.searchParams.get("redirect_uri"));
      res.statusCode = 302;
      res.setHeader(
        "Location",
        base +
          back.pathname +
          "?code=x&state=" +
          encodeURIComponent(u.searchParams.get("state")),
      );
      return res.end();
    }
    if (u.pathname === "/token") {
      const now = Math.floor(Date.now() / 1000);
      const body =
        b64({ alg: "RS256", kid: "k", typ: "JWT" }) +
        "." +
        b64({
          iss: issuer,
          aud: "client",
          iat: now,
          exp: now + 60,
          nonce,
          ...who,
        });
      const signed = createSign("RSA-SHA256").update(body).sign(privateKey);
      return json({
        access_token: "x",
        token_type: "Bearer",
        id_token: body + "." + signed.toString("base64url"),
      });
    }
    res.statusCode = 404;
    res.end();
  },
);
await new Promise((done) => idp.listen(0, "127.0.0.1", done));
const issuer = "https://127.0.0.1:" + idp.address().port;

const browser = await chromium.launch({
  timeout: 20_000,
  executablePath: process.env.WMI_BROWSER_EXECUTABLE,
});
const errors = [];
const person = async () => {
  const context = await browser.newContext({
    baseURL: base,
    viewport: { width: 1440, height: 900 },
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  page.setDefaultTimeout(8_000);
  page.on("pageerror", (e) => errors.push(e.message));
  return page;
};
const call = (page, path, method = "GET", body) =>
  page.evaluate(
    async ([path, method, body]) => {
      const r = await fetch("/api" + path, {
        method,
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: body && JSON.stringify(body),
      });
      const text = await r.text();
      if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`);
      return text ? JSON.parse(text) : null;
    },
    [path, method, body],
  );
const nav = (page) => page.getByRole("navigation", { name: "Tenant pages" });
const go = (page, name) =>
  nav(page)
    .getByRole("button", { name: new RegExp(`^${name}( \\d+)?$`) })
    .click();
const button = (page, name) => page.getByRole("button", { name, exact: true });
const password = "a-long-enough-password";

try {
  const staff = await person();
  await staff.goto("/");
  const first = (name) => staff.getByLabel(fieldLabel(name));
  await first("Setup token").fill(WMI_SETUP_TOKEN);
  await first("Username").fill("alex");
  await first("Password").fill(password);
  await createWorkspace(staff);
  await call(staff, "/authentication/settings", "PUT", {
    ...(await call(staff, "/authentication/settings")),
    publicURL: "https://manage.example.test",
  });
  const settings = await call(staff, "/tenancy/settings");
  await call(staff, "/tenancy/settings", "PUT", {
    enabled: true,
    version: settings.version,
  });
  const made = await call(staff, "/tenants", "POST", {
    slug: "northwind",
    name: "Northwind",
    ownerInvitation: true,
  });
  const join = async (token, username) => {
    const page = await person();
    await page.goto("/");
    await call(page, "/tenancy/invitations/accept", "POST", {
      token,
      username,
      password,
    });
    await call(page, "/auth/login", "POST", { username, password });
    await page.goto("/");
    return page;
  };
  const dana = await join(made.invitation.token, "dana");
  const invite = (role) =>
    call(dana, "/tenant/invitations", "POST", { role, days: 1 });
  const sam = await join((await invite("viewer")).token, "sam");

  // Adding the provider. Its address is private: refused until the
  // platform allows that.
  await go(dana, "Sign-In");
  await expect(dana.getByLabel("Sign-in address", { exact: true })).toHaveValue(
    "https://manage.example.test/t/northwind",
  );
  await shot(dana, "empty");
  await button(dana, "Add Identity Provider").click();
  const redirect = await dana
    .getByLabel("Redirect address", { exact: true })
    .inputValue();
  await dana.getByLabel(fieldLabel("Kind")).selectOption("saml");
  await expect(dana.getByLabel("ACS address", { exact: true })).toHaveValue(
    /\/auth\/saml\/.*\/acs$/,
  );
  await dana.getByLabel(fieldLabel("Kind")).selectOption("oidc");
  await dana.getByLabel(fieldLabel("Button text")).fill("Northwind ID");
  await dana.getByLabel(fieldLabel("Issuer address")).fill(issuer);
  await dana.getByLabel(fieldLabel("Client ID")).fill("client");
  await dana.getByLabel(fieldLabel("Client secret")).fill("secret");
  await dana.getByLabel(fieldLabel("Groups claim (optional)")).fill("groups");
  await dana
    .getByLabel(fieldLabel("New people join as"))
    .selectOption("viewer");
  await dana
    .getByRole("checkbox", { name: "Only People With a Verified Email Domain" })
    .uncheck();
  await dana.getByText("Private Certificate Authority").click();
  await dana
    .getByLabel(fieldLabel("Certificate authority (PEM, optional)"))
    .fill(cert);
  await button(dana, "Add Provider").click();
  await expect(dana.getByText(/on a private network/)).toBeVisible();
  // What was typed stays.
  await expect(dana.getByLabel(fieldLabel("Client ID"))).toHaveValue("client");
  await staff.goto("/#Tenants");
  await staff
    .getByRole("button", { name: /Northwind/ })
    .first()
    .click();
  await staff.getByRole("tab", { name: "Limits and Access" }).click();
  const allow = staff.getByRole("checkbox", {
    name: "Identity Provider on a Private Network",
  });
  await allow.click();
  await expect(allow).toBeChecked();
  await shot(staff, "limits");
  await button(dana, "Add Provider").click();
  await expect(dana.getByText(/^Added\. Test it/)).toBeVisible();
  await expect(
    dana.getByLabel("Redirect address", { exact: true }),
  ).toHaveValue(redirect);

  // A group's role, then the test, which changes nothing.
  await button(dana, "Add Mapping").click();
  await dana.getByLabel(fieldLabel("Provider group")).fill("northwind-it");
  await dana.getByLabel(fieldLabel("Gives")).selectOption("admin");
  await button(dana, "Save Mapping").click();
  await expect(
    dana.getByRole("cell", { name: "northwind-it", exact: true }),
  ).toBeVisible();
  who = { sub: "1", email: "dana@northwind.example", groups: ["northwind-it"] };
  await button(dana, "Test Sign-In").click();
  await expect(dana.getByText(/Someone new like this joins as/)).toContainText(
    "northwind-it",
  );
  await expect(dana.getByRole("heading", { level: 1 })).toHaveText("Sign-In");
  if (dana.url().includes("?")) throw new Error("left behind: " + dana.url());
  const own = dana.getByRole("checkbox", {
    name: "Your Own Identity Provider",
  });
  await own.click();
  await expect(own).toBeChecked();
  // Turning it on changes nothing the test looked at.
  await expect(dana.getByText(/^Tested /)).toBeVisible();

  // The email domain, whose record this test marks as found.
  await button(dana, "Add Domain").click();
  await dana.getByLabel(fieldLabel("Domain")).fill("northwind.example");
  await dana
    .getByRole("dialog")
    .getByRole("button", { name: "Add Domain" })
    .click();
  await button(dana, "Show the record of northwind.example").click();
  await expect(dana.getByLabel("Record name", { exact: true })).toHaveValue(
    "_wemanageit-email.northwind.example",
  );
  await shot(dana, "record");
  await dana.getByRole("dialog").getByText("Close", { exact: true }).click();
  execFileSync(process.env.WMI_PSQL || "psql", [
    WMI_DATABASE_URL,
    "-qc",
    "UPDATE tenant_email_domains SET verified_at=now(),checked_at=now(),check_error=''",
  ]);

  // A new person: from the main sign-in page by address, to the role of
  // their group.
  const riley = await person();
  who = {
    sub: "2",
    email: "riley@northwind.example",
    name: "Riley",
    groups: ["northwind-it"],
  };
  await riley.goto("/");
  await riley
    .getByLabel(fieldLabel("Or continue with your work email"))
    .fill("riley@northwind.example");
  await button(riley, "Continue").click();
  await expect(nav(riley)).toBeVisible();
  await expect(riley.getByText(/Tenant Admin/).first()).toBeVisible();
  // An Admin sees the page and changes nothing on it.
  await go(riley, "Sign-In");
  await expect(
    riley.getByText("Only a Tenant Owner can change how people sign in."),
  ).toBeVisible();
  await expect(button(riley, "Add Mapping")).toHaveCount(0);
  await expect(riley.getByText("Verified", { exact: true })).toBeVisible();
  await expect(
    riley.getByRole("checkbox", { name: "Platform Sign-In" }),
  ).toBeDisabled();

  // Someone invited accepts with the provider.
  const morgan = await person();
  who = { sub: "3", email: "morgan@northwind.example" };
  await morgan.goto("/?tenant-invite=" + (await invite("operator")).token);
  await shot(morgan, "invitation");
  await button(morgan, "Accept with Northwind ID").click();
  await expect(nav(morgan)).toBeVisible();

  // Platform sign-in off: a member who has not connected is held to it, and
  // connects under Your Account.
  await dana.reload();
  await go(dana, "Sign-In");
  await shot(dana, "page");
  await dana.getByRole("checkbox", { name: "Platform Sign-In" }).click();
  await button(dana, "Turn Off").click();
  await expect(dana.getByText("Platform sign-in is off.")).toBeVisible();
  await expect(own).toBeDisabled();
  await sam.reload();
  await expect(
    sam.getByText(/signs in with its own identity provider/),
  ).toBeVisible();
  await shot(sam, "required");
  await go(sam, "Your Account");
  who = { sub: "4", email: "sam@northwind.example" };
  await button(sam, "Connect Northwind ID").click();
  await expect(sam.getByText("Connected", { exact: true })).toBeVisible();
  await expect(sam.getByText(/is linked/)).toBeVisible();
  await shot(sam, "connected");

  // They sign in with it at the tenant's own address.
  await sam.context().clearCookies();
  await sam.goto("/t/northwind");
  await shot(sam, "tenant-page");
  await button(sam, "Continue with Northwind ID").click();
  await expect(nav(sam)).toBeVisible();
  await go(sam, "Overview");
  await expect(
    sam.getByText(/signs in with its own identity provider/),
  ).toHaveCount(0);

  // On a phone.
  await dana.setViewportSize({ width: 390, height: 844 });
  const over = await dana.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  await shot(dana, "phone");
  if (over > 0) throw new Error("the page overflows a phone by " + over);
  if (errors.length) throw new Error("page errors: " + errors.join("; "));
  console.log("tenant sign-in: all checks passed");
} catch (e) {
  for (const [i, c] of browser.contexts().entries())
    for (const p of c.pages())
      if (shots)
        await p
          .screenshot({ path: `${shots}/fail-${i}.png`, fullPage: true })
          .catch(() => {});
  throw e;
} finally {
  await browser.close();
  idp.closeAllConnections();
  idp.close();
}
