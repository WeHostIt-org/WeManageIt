import { Button } from "../../components/Button";
import { useState, useEffect, type FormEvent } from "react";
import {
  ArrowRight,
  Building2,
  Cloud,
  Globe,
  KeyRound,
  Layers3,
  Mail,
  Server,
  Shield,
  ShieldCheck,
  Users,
} from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { Brand, Field, ErrorBox } from "../../components/ui";
import { passkey, passwordlessSignIn } from "./passkeys";
import { NetworkBackground } from "./NetworkBackground";
import { isStandalone, useEdition } from "../../lib/edition";
import { useFormErrors } from "../../lib/formErrors";
import {
  invitationFromURL,
  keepInvitation,
  tenantFromPath,
  type TenantOffer,
} from "../tenancy/enter";
import { roleLabel, type DomainBrand } from "../tenancy/types";
import { brandStyle, TenantLogo, useTenantIcon } from "../tenancy/brand";
import { formatDateTime } from "../../lib/datetime";

// The words that name each sign-in field in an error from Core.
const signInTerms = {
  token: ["setup token", "token"],
  username: "username",
  password: "password",
};
const inviteTerms = { username: "username", password: "password" };

type SignInProvider = {
  id: string;
  name: string;
  kind: string;
  icon?: string;
  default?: boolean;
  // guests providers sign people in to apps only; app pages offer them.
  guests?: boolean;
  // signup is set when people without an account can sign up through it.
  signup?: boolean;
};
type Offer = {
  role: string;
  providerId: string;
  provider: string;
  expiresAt: string;
  note: string;
  workspaces: number;
  accountDays: number;
};
const providerIcons = {
  key: KeyRound,
  building: Building2,
  cloud: Cloud,
  shield: Shield,
  users: Users,
  globe: Globe,
  github: KeyRound,
  google: Globe,
};
function ProviderIcon({ p }: { p: SignInProvider }) {
  const Icon =
    providerIcons[(p.icon || p.kind) as keyof typeof providerIcons] ?? KeyRound;
  return <Icon size={18} aria-hidden="true" />;
}
// Outcomes of a provider sign-in, as the server reports them; {product}
// is the app's name (lib/edition).
const outcomes: Record<string, string> = {
  failed:
    "Single sign-on failed. Check provider configuration or link this login method from your existing account.",
  tenant:
    "Your organization is not allowed to sign in with this provider. Ask an administrator which provider to use.",
  "no-access":
    "Your groups at the provider do not grant access to {product}. Ask an administrator for access.",
  "sso-required":
    "Your access requires a different sign-in provider. Use the provider your administrator set for your role.",
  "not-provisioned":
    "There is no {product} account for this sign-in. Ask an administrator for an invitation.",
  "email-domain":
    "Your email address is not in one of this tenant's verified domains. Ask a Tenant Owner for an invitation.",
  "connect-first":
    "You already have an account in this tenant. Sign in with it, then connect it to this provider under Your Account.",
  "members-full":
    "This tenant has no room for another member. Ask a Tenant Owner.",
  released:
    "This sign-in was released from a removed account and is not linked to any account yet. Sign in to your {product} account another way and link it under Settings, Your Account, or ask an administrator for an invitation.",
};
export default function Auth({
  setup,
  onLogin,
}: {
  setup: boolean;
  onLogin: (u: User) => void;
}) {
  // A tenant's own sign-in address, /t/<slug>: the sign-in names the tenant
  // and the session then acts in it (docs/TENANTS.md). The page shows the
  // slug from the address only, so it says nothing about whether it exists.
  const [pathSlug] = useState(() => (setup ? "" : tenantFromPath()));
  // A tenant's own verified domain (TN6): Core says which tenant from the
  // address alone; sign-in there is that tenant's, with its branding.
  const [domain, setDomain] = useState<DomainBrand | null>(null);
  const tenantSlug = domain?.slug ?? pathSlug;
  useTenantIcon(
    domain?.brand?.icon
      ? `/api/tenancy/brand/icon?v=${domain.brand.version}`
      : undefined,
  );
  // A standalone app signs in and sets up under its own name.
  const edition = useEdition(),
    standalone = isStandalone(edition),
    product = edition.product;
  // Errors show under the field they name, else above the form.
  const errs = useFormErrors(),
    error = errs.error,
    setError = errs.setForm;
  const [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [registration, setRegistration] = useState(false),
    [register, setRegister] = useState(false),
    [providers, setProviders] = useState<SignInProvider[]>([]),
    [byEmail, setByEmail] = useState(false),
    // The tenant's own identity provider, at its sign-in address.
    [own, setOwn] = useState<{
      provider: { id: string; name: string } | null;
      address?: string;
    } | null>(null),
    [invite, setInvite] = useState(
      () => new URLSearchParams(location.search).get("invite") ?? "",
    ),
    [offer, setOffer] = useState<Offer | null>(null),
    [passwordless, setPasswordless] = useState(false),
    [directory, setDirectory] = useState(""),
    [mfa, setMfa] = useState<{ totp: boolean; passkey: boolean } | null>(null),
    // A reset link's token, read before the address is cleaned up.
    [reset, setReset] = useState(
      () => new URLSearchParams(location.search).get("reset") ?? "",
    ),
    [forgot, setForgot] = useState(false),
    // A tenant invitation link (?tenant-invite=).
    [tenantInvite, setTenantInvite] = useState(() =>
      setup ? "" : invitationFromURL(),
    ),
    [tenantOffer, setTenantOffer] = useState<TenantOffer | null>(null);
  // signedIn finishes every way of signing in: at a tenant's address the
  // session enters that tenant first. A refusal leaves the person signed in
  // where Core puts them, and the app asks them to choose.
  async function signedIn(u: User) {
    if (tenantSlug)
      await api("/tenancy/switch", "POST", { tenant: tenantSlug }).catch(
        () => {},
      );
    onLogin(u);
  }
  async function acceptTenantInvite(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      const r = await api<{ message: string }>(
        "/tenancy/invitations/accept",
        "POST",
        {
          token: tenantInvite,
          username: f.get("username"),
          password: f.get("password"),
        },
      );
      keepInvitation("");
      setTenantInvite("");
      setTenantOffer(null);
      setNotice(r.message);
    } catch (err) {
      errs.fail(err, inviteTerms);
    } finally {
      setBusy(false);
    }
  }
  async function requestReset(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const account = new FormData(e.currentTarget).get("account");
    setBusy(true);
    try {
      const r = await api<{ message: string }>("/auth/password-reset", "POST", {
        account,
      });
      setNotice(r.message);
      setError("");
      setForgot(false);
    } catch (err) {
      errs.fail(err, { account: ["account", "username", "email"] });
    } finally {
      setBusy(false);
    }
  }
  async function confirmReset(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    if (form.get("password") !== form.get("again")) {
      errs.setField("again", "The passwords do not match");
      return;
    }
    setBusy(true);
    try {
      const r = await api<{ message: string }>(
        "/auth/password-reset/confirm",
        "POST",
        { token: reset, password: form.get("password") },
      );
      setNotice(r.message);
      setError("");
      setReset("");
    } catch (err) {
      errs.fail(err, { password: "password" });
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    if (setup) return;
    void Promise.all([
      api<DomainBrand>("/tenancy/brand").catch(() => ({}) as DomainBrand),
      api<{
        registration: boolean;
        providers: typeof providers;
        passwordless?: boolean;
        emailSignIn?: boolean;
      }>("/auth/status"),
    ])
      .then(([d, s]) => {
        // On a tenant's domain only its members sign in, with a password:
        // registration, single sign-on and passkey-only sign-in are the
        // shared address's.
        const onDomain = !!d.slug;
        setDomain(onDomain ? d : null);
        setRegistration(!onDomain && s.registration);
        setProviders(onDomain ? [] : s.providers.filter((p) => !p.guests));
        setPasswordless(!onDomain && !!s.passwordless);
        setByEmail(!onDomain && !!s.emailSignIn);
        const slug = d.slug ?? pathSlug;
        if (slug)
          void api<NonNullable<typeof own>>(
            "/tenancy/sign-in?tenant=" + encodeURIComponent(slug),
          )
            .then(setOwn)
            .catch(() => {});
      })
      .catch((e) => setError(message(e)));
    const auth = new URLSearchParams(location.search).get("auth");
    if (auth === "mfa")
      void api<{ totp: boolean; passkey: boolean }>("/auth/challenge")
        .then(setMfa)
        .catch((e) => setError(message(e)));
    if (auth && outcomes[auth])
      setError(outcomes[auth].replaceAll("{product}", product));
    // A link that ended after the session did: sign in, then link again.
    else if (auth?.startsWith("link-"))
      setError(
        "Your session ended before the link finished, so nothing was linked. Sign in, then link it again from Settings, Your Account.",
      );
    if (invite)
      void api<Offer>("/auth/invitations/" + encodeURIComponent(invite))
        .then(setOffer)
        .catch((e) => {
          setInvite("");
          setError(message(e));
        });
    if (tenantInvite)
      void api<TenantOffer>("/tenancy/invitations/offer", "POST", {
        token: tenantInvite,
      })
        .then(setTenantOffer)
        .catch((e) => {
          setTenantInvite("");
          setError(message(e));
        });
    if (auth === "pending")
      setNotice(
        "Your account is awaiting approval or has been disabled. Contact an administrator.",
      );
    history.replaceState(null, "", location.pathname);
  }, [setup]);
  async function provider(id: string) {
    setBusy(true);
    setError("");
    try {
      const result = await api<{ url: string }>(
        "/auth/providers/" + id + "/start",
        "POST",
        {},
      );
      location.assign(result.url);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  async function signInWithPasskey() {
    setBusy(true);
    setError("");
    try {
      await signedIn(await passwordlessSignIn());
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function route(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const email = new FormData(e.currentTarget).get("email");
    setBusy(true);
    setError("");
    try {
      const r = await api<{ id?: string; kind?: string; name?: string }>(
        "/auth/route",
        "POST",
        { email },
      );
      setBusy(false);
      if (!r.id) {
        setNotice(
          "No sign-in provider is set up for that address. Sign in with your username.",
        );
      } else if (r.kind === "ldap" || r.kind === "ad") {
        setDirectory(r.id);
        setNotice(`Sign in with your ${r.name} username and password.`);
      } else {
        await provider(r.id);
      }
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  async function acceptInvite(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await api(
        "/auth/invitations/" + encodeURIComponent(invite) + "/accept",
        "POST",
        {
          username: f.get("username"),
          password: f.get("password"),
        },
      );
      setInvite("");
      setOffer(null);
      setNotice(
        "Account created. Sign in with your new username and password.",
      );
    } catch (err) {
      errs.fail(err, inviteTerms);
    } finally {
      setBusy(false);
    }
  }
  async function acceptWithTenant() {
    setBusy(true);
    setError("");
    try {
      const r = await api<{ url: string }>(
        "/tenancy/invitations/sign-in",
        "POST",
        { token: tenantInvite },
      );
      location.assign(r.url);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  async function inviteProvider(id: string) {
    setBusy(true);
    setError("");
    try {
      const r = await api<{ url: string }>(
        "/auth/invitations/" + encodeURIComponent(invite) + "/start",
        "POST",
        { providerId: id },
      );
      location.assign(r.url);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  async function verifyPasskey() {
    setBusy(true);
    setError("");
    try {
      await signedIn(await passkey(false));
    } catch (e) {
      setError(message(e));
      setMfa(null);
    } finally {
      setBusy(false);
    }
  }
  async function verifyCode(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await signedIn(
        await api<User>("/auth/factor/totp", "POST", {
          code: new FormData(e.currentTarget).get("code"),
        }),
      );
    } catch (e) {
      setError(message(e));
      setMfa(null);
    } finally {
      setBusy(false);
    }
  }
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const f = new FormData(e.currentTarget);
    try {
      const result = await api<
        User & {
          mfaRequired?: boolean;
          totp: boolean;
          passkey: boolean;
          pending?: boolean;
        }
      >(
        setup
          ? "/auth/setup"
          : register
            ? "/auth/register"
            : directory
              ? "/auth/directory/" + directory + "/login"
              : "/auth/login",
        "POST",
        {
          username: f.get("username"),
          password: f.get("password"),
          setupToken: setup ? f.get("token") : "",
          ...(tenantSlug && !register && !directory
            ? { tenant: tenantSlug }
            : {}),
        },
      );
      if (register) {
        setRegister(false);
        setNotice(
          result.pending
            ? "Account created. An administrator must approve it before you sign in."
            : "Account created. You can now sign in.",
        );
      } else if (result.mfaRequired) {
        setMfa(result);
      } else {
        await signedIn(result);
      }
    } catch (e) {
      errs.fail(e, setup ? signInTerms : inviteTerms);
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="auth-layout" {...brandStyle(domain?.brand)}>
      <section className="auth-story">
        <NetworkBackground />
        <Brand dark />
        <div>
          <div className="eyebrow">A Little Order. A Lot of Possibility.</div>
          <h1>
            Everything running.
            <br />
            <em>Everyone in control.</em>
          </h1>
          <p>
            One thoughtful home for your containers, servers, and the work that
            connects them.
          </p>
          <div className="auth-diagram">
            <div>
              <Server />
              <span>Your environments</span>
            </div>
            <span className="connector" />
            <div className="central">
              <Layers3 />
              <span>{product}</span>
            </div>
            <span className="connector" />
            <div>
              <ShieldCheck />
              <span>Your team</span>
            </div>
          </div>
        </div>
        <footer>
          Self-Hosted <span>•</span> AGPL-3.0 License <span>•</span> Built to Be
          Yours
        </footer>
      </section>
      <section className="auth-form">
        <div className="auth-mobile-brand">
          <Brand />
        </div>
        <span className="step">
          {setup
            ? "01 / Make It Yours"
            : tenantSlug
              ? "Tenant Sign-In"
              : "Welcome Back"}
        </span>
        <h2>
          {setup
            ? standalone
              ? `Set Up ${product}`
              : "Let’s get you set up."
            : "Your infrastructure awaits."}
        </h2>
        <p>
          {setup
            ? standalone
              ? "Enter the setup token from the server's log to create the first administrator."
              : "Create your administrator account to begin."
            : standalone
              ? `Sign in to ${product}, part of ${edition.family}.`
              : "Sign in to your WeManageIt workspace."}
        </p>
        {domain ? (
          <div className="auth-tenant auth-tenant-brand">
            <TenantLogo
              className="auth-tenant-logo"
              src={
                domain.brand?.logo
                  ? `/api/tenancy/brand/logo?v=${domain.brand.version}`
                  : undefined
              }
              name={domain.name ?? ""}
            />
            <p>
              Signing in to <strong>{domain.name}</strong>.
            </p>
            {domain.brand?.signInText && (
              <p className="auth-tenant-text">{domain.brand.signInText}</p>
            )}
          </div>
        ) : (
          tenantSlug && (
            <p className="auth-tenant">
              Signing in to <strong className="mono">{tenantSlug}</strong>.{" "}
              <a href="/">Use the main sign-in instead</a>
            </p>
          )
        )}
        {notice && (
          <div className="success" role="status">
            {notice}
          </div>
        )}
        {tenantOffer && !setup ? (
          <div className="auth-invite">
            <h3>You Are Invited to {tenantOffer.tenant}</h3>
            <p className="muted">
              You will join as{" "}
              {roleLabel(tenantOffer.role, tenantOffer.roleName)}. The link
              works once, until {formatDateTime(tenantOffer.expiresAt)}.
              {tenantOffer.note && ` “${tenantOffer.note}”`}
            </p>
            <ErrorBox error={error} stay />
            {tenantOffer.provider && (
              <div className="auth-providers">
                <button
                  type="button"
                  className="primary full"
                  disabled={busy}
                  onClick={() => void acceptWithTenant()}
                >
                  <Building2 size={18} aria-hidden="true" />
                  Accept with {tenantOffer.provider}
                </button>
                <p className="muted">Or create an account with a password.</p>
              </div>
            )}
            <form
              ref={errs.formRef}
              onSubmit={acceptTenantInvite}
              aria-label="Create your account"
            >
              <Field label="Choose a username" {...errs.field("username")}>
                <input
                  name="username"
                  required
                  minLength={3}
                  maxLength={64}
                  autoComplete="username"
                  autoFocus
                />
              </Field>
              <Field
                label="Choose a password"
                hint="12 to 72 characters."
                {...errs.field("password")}
              >
                <input
                  name="password"
                  type="password"
                  required
                  minLength={12}
                  maxLength={72}
                  autoComplete="new-password"
                />
              </Field>
              <button
                className={tenantOffer.provider ? "full" : "primary full"}
                disabled={busy}
              >
                Create Account
              </button>
            </form>
            <button
              type="button"
              className="full"
              onClick={() => {
                // They join once signed in (App), in this tab only.
                keepInvitation(tenantInvite);
                setTenantOffer(null);
              }}
            >
              I Already Have an Account
            </button>
          </div>
        ) : offer && !setup ? (
          <div className="auth-invite">
            <h3>You are invited</h3>
            <p className="muted">
              You will join as{" "}
              {offer.role === "operator" ? "an operator" : "a viewer"}
              {offer.workspaces > 0 &&
                ` with access to ${offer.workspaces} automation workspace${offer.workspaces === 1 ? "" : "s"}`}
              {offer.accountDays > 0 &&
                `. The account expires ${offer.accountDays} days after you accept`}
              .{offer.note && ` “${offer.note}”`}
            </p>
            <ErrorBox error={error} stay />
            {offer.providerId ? (
              <button
                className="primary full"
                disabled={busy}
                onClick={() => void inviteProvider(offer.providerId)}
              >
                Accept with {offer.provider}
              </button>
            ) : (
              <>
                <form
                  ref={errs.formRef}
                  onSubmit={acceptInvite}
                  aria-label="Create your account"
                >
                  <Field label="Choose a username" {...errs.field("username")}>
                    <input
                      name="username"
                      required
                      minLength={3}
                      maxLength={64}
                      autoComplete="username"
                      autoFocus
                    />
                  </Field>
                  <Field
                    label="Choose a password"
                    hint="12 to 72 characters."
                    {...errs.field("password")}
                  >
                    <input
                      name="password"
                      type="password"
                      required
                      minLength={12}
                      maxLength={72}
                      autoComplete="new-password"
                    />
                  </Field>
                  <button className="primary full" disabled={busy}>
                    Create Account
                  </button>
                </form>
                {providers.some(
                  (p) => p.kind !== "ldap" && p.kind !== "ad",
                ) && (
                  <div className="auth-providers">
                    {providers
                      .filter((p) => p.kind !== "ldap" && p.kind !== "ad")
                      .map((p) => (
                        <button
                          className="full"
                          key={p.id}
                          disabled={busy}
                          onClick={() => void inviteProvider(p.id)}
                        >
                          <ProviderIcon p={p} />
                          Accept with {p.name}
                        </button>
                      ))}
                  </div>
                )}
              </>
            )}
            <button
              type="button"
              disabled={busy}
              onClick={() => {
                setInvite("");
                setOffer(null);
              }}
            >
              I Already Have an Account
            </button>
          </div>
        ) : reset && !setup ? (
          <form
            ref={errs.formRef}
            onSubmit={confirmReset}
            aria-label="Choose a new password"
          >
            <h3>Choose a New Password</h3>
            <ErrorBox error={error} stay />
            <Field
              label="New password"
              hint="12 to 72 characters."
              {...errs.field("password")}
            >
              <input
                name="password"
                type="password"
                required
                minLength={12}
                maxLength={72}
                autoComplete="new-password"
                autoFocus
              />
            </Field>
            <Field label="New password again" {...errs.field("again")}>
              <input
                name="again"
                type="password"
                required
                minLength={12}
                maxLength={72}
                autoComplete="new-password"
              />
            </Field>
            <button className="primary full" disabled={busy}>
              Set Password
            </button>
            <button type="button" onClick={() => setReset("")} disabled={busy}>
              Back to Sign In
            </button>
          </form>
        ) : forgot && !setup ? (
          <form
            ref={errs.formRef}
            onSubmit={requestReset}
            aria-label="Reset your password"
          >
            <h3>Reset Your Password</h3>
            <p className="muted">
              Enter your username or email address. If your account has a local
              password and an email address, a reset link is sent there.
            </p>
            <ErrorBox error={error} stay />
            <Field label="Username or email" {...errs.field("account")}>
              <input name="account" required maxLength={254} autoFocus />
            </Field>
            <button className="primary full" disabled={busy}>
              Send Reset Link
            </button>
            <button
              type="button"
              onClick={() => setForgot(false)}
              disabled={busy}
            >
              Back to Sign In
            </button>
          </form>
        ) : mfa ? (
          <>
            <h3>Verify Your Sign-In</h3>
            <ErrorBox error={error} stay />
            {mfa.passkey && (
              <button
                className="primary full"
                disabled={busy}
                onClick={verifyPasskey}
              >
                Use Passkey
              </button>
            )}
            <form onSubmit={verifyCode}>
              <Field
                label={
                  mfa.totp ? "Authenticator or recovery code" : "Recovery code"
                }
              >
                <input
                  name="code"
                  required
                  autoComplete="one-time-code"
                  maxLength={20}
                />
              </Field>
              <button className="primary full" disabled={busy}>
                Verify Code
              </button>
            </form>
            <button onClick={() => setMfa(null)} disabled={busy}>
              Back to Sign In
            </button>
          </>
        ) : (
          <>
            <form ref={errs.formRef} onSubmit={submit}>
              <ErrorBox error={error} stay />
              {setup && (
                <Field
                  label="Setup token"
                  keepHint
                  {...errs.field("token")}
                  hint={`Find the one-time token in the ${product} server startup log.`}
                >
                  <input
                    name="token"
                    type="password"
                    required
                    autoComplete="off"
                  />
                </Field>
              )}
              {!setup &&
                !register &&
                providers.some((p) => p.kind === "ldap" || p.kind === "ad") && (
                  <Field label="Sign-in method">
                    <select
                      value={directory}
                      onChange={(e) => setDirectory(e.target.value)}
                    >
                      <option value="">Local account</option>
                      {providers
                        .filter((p) => p.kind === "ldap" || p.kind === "ad")
                        .map((p) => (
                          <option key={p.id} value={p.id}>
                            {p.name}
                          </option>
                        ))}
                    </select>
                  </Field>
                )}
              <Field label="Username" {...errs.field("username")}>
                <input
                  name="username"
                  required
                  minLength={3}
                  maxLength={64}
                  autoComplete="username"
                  autoFocus={!setup}
                />
              </Field>
              <Field
                helpDoc="auth"
                label="Password"
                {...errs.field("password")}
                hint={
                  setup
                    ? "At least 12 characters. Use a unique password."
                    : undefined
                }
              >
                <input
                  name="password"
                  type="password"
                  required
                  minLength={setup || register ? 12 : 1}
                  maxLength={directory ? 1024 : 72}
                  autoComplete={
                    setup || register ? "new-password" : "current-password"
                  }
                />
              </Field>
              <button className="primary full" disabled={busy}>
                {busy
                  ? "Please wait…"
                  : setup
                    ? "Create Workspace"
                    : register
                      ? "Create Account"
                      : "Sign In"}
                <ArrowRight size={18} />
              </button>
            </form>
            {!setup && !register && own?.provider && (
              <div className="auth-providers">
                {own.address ? (
                  // Sign-in through a provider comes back to the main
                  // address, so it begins there too.
                  <a className="button full" href={own.address}>
                    <Building2 size={18} aria-hidden="true" />
                    Continue with {own.provider.name}
                  </a>
                ) : (
                  <button
                    type="button"
                    className="full"
                    disabled={busy}
                    onClick={() => void provider(own.provider!.id)}
                  >
                    <Building2 size={18} aria-hidden="true" />
                    Continue with {own.provider.name}
                  </button>
                )}
              </div>
            )}
            {!setup && !register && (byEmail || passwordless) && (
              <div className="auth-providers">
                {passwordless && (
                  <Button
                    busyLabel="Signing In…"
                    className="full"
                    disabled={busy}
                    onClick={() => signInWithPasskey()}
                  >
                    <KeyRound size={18} aria-hidden="true" />
                    Sign In with a Passkey
                  </Button>
                )}
                {providers
                  .filter((p) => p.kind !== "ldap" && p.kind !== "ad")
                  .map((p) => (
                    <button
                      className="full"
                      key={p.id}
                      disabled={busy}
                      onClick={() => provider(p.id)}
                    >
                      <ProviderIcon p={p} />
                      Continue with {p.name}
                    </button>
                  ))}
                {byEmail && (
                  <form className="auth-route" onSubmit={route}>
                    <Field label="Or continue with your work email">
                      <input
                        name="email"
                        type="email"
                        required
                        autoComplete="email"
                      />
                    </Field>
                    <button disabled={busy}>
                      <Mail size={16} aria-hidden="true" />
                      Continue
                    </button>
                  </form>
                )}
              </div>
            )}
            {!setup && !register && (
              <button
                className="text-button"
                disabled={busy}
                onClick={() => {
                  setForgot(true);
                  setError("");
                  setNotice("");
                }}
              >
                Forgot Your Password?
              </button>
            )}
            {!setup &&
              !invite &&
              (() => {
                // Only sign-up paths the instance actually allows.
                const through = providers.filter(
                  (p) => p.signup && p.kind !== "ldap" && p.kind !== "ad",
                );
                if (through.length === 0) return null;
                const names = through.map((p) => p.name).join(" or ");
                return register ? (
                  <div className="auth-providers">
                    {through.map((p) => (
                      <button
                        className="full"
                        key={p.id}
                        disabled={busy}
                        onClick={() => provider(p.id)}
                      >
                        <ProviderIcon p={p} />
                        Sign Up with {p.name}
                      </button>
                    ))}
                  </div>
                ) : (
                  <p className="auth-signup-note">
                    New here? Continue with {names} to create your account.
                  </p>
                );
              })()}
            {!setup && registration && (
              <button
                className="text-button"
                disabled={busy}
                onClick={() => {
                  setRegister(!register);
                  setError("");
                  setNotice("");
                }}
              >
                {register ? "Back to Sign In" : "Create an Account"}
              </button>
            )}
          </>
        )}
        <p className="privacy">
          <ShieldCheck size={16} />
          Your servers. Your data. Your control.
        </p>
      </section>
    </div>
  );
}
