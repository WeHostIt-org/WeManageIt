import { useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";

type Holder = { id: string; username: string; status: string };

/** The name an account would have without the number added when another
 * account held it: kyle for kyle-2. */
export function withoutSuffix(username: string) {
  const base = username.replace(/-\d+$/, "");
  return base.length >= 3 ? base : username;
}

/** Changes an account's username. A deleted account gives its name up. */
export function RenameUser({
  account,
  users,
  onClose,
  onRenamed,
}: {
  account: Holder;
  users: Holder[];
  onClose: () => void;
  onRenamed: (notice: string) => void;
}) {
  const [username, setUsername] = useState(() =>
      withoutSuffix(account.username),
    ),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const name = username.trim();
  const holder = users.find(
    (u) =>
      u.id !== account.id && u.username.toLowerCase() === name.toLowerCase(),
  );
  const deleted = holder?.status === "deleted";
  async function save() {
    setBusy(true);
    setError("");
    try {
      const x = await api<{
        username: string;
        previous: string;
        released?: string;
      }>(`/users/${account.id}/username`, "PUT", {
        username: name,
        takeFromDeleted: deleted,
      });
      onRenamed(
        `${x.previous} is now ${x.username}.` +
          (x.released ? ` The deleted account is now ${x.released}.` : ""),
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Change ${account.username}'s Username`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <Field
          helpDoc="auth"
          label="Username"
          hint="3 to 64 characters. They sign in with it from now on, so tell them."
        >
          <input
            required
            minLength={3}
            maxLength={64}
            autoComplete="off"
            spellCheck={false}
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
        </Field>
        {holder && (
          <p role="status">
            {deleted ? (
              <>
                The deleted account <strong>{holder.username}</strong> still
                holds this username. It gives the name up and becomes{" "}
                <strong>{holder.username}-deleted</strong>.
              </>
            ) : (
              <>
                <strong>{holder.username}</strong> is another account that is
                not deleted. Rename or delete that account first.
              </>
            )}
          </p>
        )}
        <p>
          They stay signed in, and their access, linked sign-ins and automations
          stay. Open terminals end. Activity keeps the old name for what already
          happened.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={
              busy ||
              name.length < 3 ||
              name === account.username ||
              (holder !== undefined && !deleted)
            }
          >
            Change Username
          </button>
        </div>
      </form>
    </Modal>
  );
}
