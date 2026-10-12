import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";

type Account = {
  username: string;
  displayName: string;
  nameManaged: boolean;
  email: string;
  role: string;
  local: boolean;
};

// AccountEmail sets the address password reset links go to.
export function AccountEmail() {
  const [account, setAccount] = useState<Account | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<Account>("/me/account")
      .then(setAccount)
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    setBusy(true);
    try {
      const r = await api<{ email: string }>("/me/email", "PUT", {
        email: form.get("email"),
        current: form.get("current"),
      });
      setAccount((a) => (a ? { ...a, email: r.email } : a));
      setNotice(r.email ? "Email saved." : "Email removed.");
      setError("");
      e.currentTarget.reset();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function saveName(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const displayName = String(
      new FormData(e.currentTarget).get("displayName") ?? "",
    );
    setBusy(true);
    try {
      const r = await api<{ displayName: string }>("/me/profile", "PUT", {
        displayName,
      });
      setAccount((a) => (a ? { ...a, displayName: r.displayName } : a));
      setNotice("Name saved; it shows after you reload.");
      setError("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  if (!account) return <ErrorBox error={error} />;
  return (
    <section className="panel" aria-label="Profile">
      <h3>Name</h3>
      <p>
        You sign in as <strong>{account.username}</strong>, which does not
        change.
        {account.nameManaged
          ? " Your directory sets the name shown for you."
          : " Choose the name shown for you."}
      </p>
      <form onSubmit={saveName}>
        <Field label="Display name" hint="Leave empty to show your username.">
          <input
            name="displayName"
            maxLength={80}
            defaultValue={account.displayName}
            disabled={account.nameManaged}
          />
        </Field>
        <button disabled={busy || account.nameManaged}>Save name</button>
      </form>
      <h3>Email</h3>
      <p>
        {account.email
          ? "Password reset links go to " + account.email + "."
          : "No email address: you cannot reset a forgotten password yourself."}
        {!account.local &&
          " This account signs in through an identity provider, so its password is reset there."}
      </p>
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      <form onSubmit={save}>
        <Field label="Email address" hint="Leave empty to remove it.">
          <input
            name="email"
            type="email"
            maxLength={254}
            defaultValue={account.email}
            autoComplete="email"
          />
        </Field>
        <Field label="Current password">
          <input
            name="current"
            type="password"
            maxLength={72}
            autoComplete="current-password"
          />
        </Field>
        <button disabled={busy}>Save email</button>
      </form>
    </section>
  );
}
