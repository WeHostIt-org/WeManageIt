import { api } from "../../lib/api";
const decode = (s: string) =>
  Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) =>
    c.charCodeAt(0),
  ).buffer;
const encode = (b: ArrayBuffer | null) =>
  b
    ? btoa(String.fromCharCode(...new Uint8Array(b)))
        .replace(/\+/g, "-")
        .replace(/\//g, "_")
        .replace(/=+$/, "")
    : null;

export type Ceremony = {
  challenge: string;
  options: { publicKey: Record<string, any> };
};

/** ceremony runs a WebAuthn registration or assertion the server began,
 * and posts the result to finish with the challenge header. */
export async function ceremony<T = any>(
  start: Ceremony,
  finish: string,
  register: boolean,
): Promise<T> {
  if (!window.PublicKeyCredential || !navigator.credentials)
    throw new Error(
      "Passkeys require a supported browser and HTTPS (or localhost).",
    );
  const options: Record<string, any> = {
    ...start.options.publicKey,
    challenge: decode(start.options.publicKey.challenge),
  };
  if (register) {
    options.user = {
      ...start.options.publicKey.user,
      id: decode(start.options.publicKey.user.id),
    };
    options.excludeCredentials = (
      start.options.publicKey.excludeCredentials || []
    ).map((c: any) => ({ ...c, id: decode(c.id) }));
  } else if (start.options.publicKey.allowCredentials) {
    options.allowCredentials = start.options.publicKey.allowCredentials.map(
      (c: any) => ({ ...c, id: decode(c.id) }),
    );
  }
  const credential = (await (register
    ? navigator.credentials.create({
        publicKey: options as unknown as PublicKeyCredentialCreationOptions,
      })
    : navigator.credentials.get({
        publicKey: options as unknown as PublicKeyCredentialRequestOptions,
      }))) as PublicKeyCredential | null;
  if (!credential) throw new Error("Passkey request was canceled.");
  const response = credential.response;
  const payload = {
    id: credential.id,
    rawId: encode(credential.rawId),
    type: credential.type,
    authenticatorAttachment: credential.authenticatorAttachment,
    clientExtensionResults: credential.getClientExtensionResults(),
    response:
      response instanceof AuthenticatorAttestationResponse
        ? {
            clientDataJSON: encode(response.clientDataJSON),
            attestationObject: encode(response.attestationObject),
            transports: response.getTransports(),
          }
        : {
            clientDataJSON: encode(response.clientDataJSON),
            authenticatorData: encode(
              (response as AuthenticatorAssertionResponse).authenticatorData,
            ),
            signature: encode(
              (response as AuthenticatorAssertionResponse).signature,
            ),
            userHandle: encode(
              (response as AuthenticatorAssertionResponse).userHandle,
            ),
          },
  };
  const result = await fetch("/api" + finish, {
    method: "POST",
    credentials: "same-origin",
    headers: {
      "Content-Type": "application/json",
      "X-WMI-Request": "1",
      "X-WMI-Challenge": start.challenge,
    },
    body: JSON.stringify(payload),
  });
  const data = await result.json();
  if (!result.ok) throw new Error(data.error || "Passkey verification failed");
  return data;
}

/** passkey registers a passkey (optionally for passwordless sign-in) or
 * completes a second-factor sign-in with one. */
export async function passkey(
  register: boolean,
  name = "",
  passwordless = false,
) {
  const prefix = register ? "/me/passkeys" : "/auth/factor/passkey";
  const start = await api<Ceremony>(
    prefix + "/begin",
    "POST",
    register ? { name, passwordless } : {},
  );
  return ceremony(start, prefix + "/finish", register);
}

/** passwordlessSignIn signs in with a discoverable passkey alone. */
export async function passwordlessSignIn() {
  const start = await api<Ceremony>("/auth/passkey/begin", "POST", {});
  return ceremony(start, "/auth/passkey/finish", false);
}
