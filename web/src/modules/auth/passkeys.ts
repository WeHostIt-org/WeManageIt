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
export async function passkey(register: boolean, name = "") {
  if (!window.PublicKeyCredential || !navigator.credentials)
    throw new Error(
      "Passkeys require a supported browser and HTTPS (or localhost).",
    );
  const prefix = register ? "/me/passkeys" : "/auth/factor/passkey";
  const start = await api<{
    challenge: string;
    options: { publicKey: Record<string, any> };
  }>(prefix + "/begin", "POST", register ? { name } : {});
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
  } else {
    options.allowCredentials = (
      start.options.publicKey.allowCredentials || []
    ).map((c: any) => ({ ...c, id: decode(c.id) }));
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
  const result = await fetch("/api" + prefix + "/finish", {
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
