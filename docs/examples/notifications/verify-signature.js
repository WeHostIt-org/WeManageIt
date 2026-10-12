// Checks a WeManageIt webhook's X-WMI-Signature header: "sha256=" and the
// hex HMAC-SHA256 of the raw request body with the Alerter's signing
// secret. Use it in an n8n Code node, Zapier's "Code by Zapier" (Node) or
// any Node receiver. rawBody must be the exact bytes received.
const crypto = require("crypto");

function verify(rawBody, signatureHeader, secret) {
  if (typeof signatureHeader !== "string" || !signatureHeader.startsWith("sha256=")) return false;
  const expected = crypto.createHmac("sha256", secret).update(rawBody).digest();
  const given = Buffer.from(signatureHeader.slice("sha256=".length), "hex");
  return given.length === expected.length && crypto.timingSafeEqual(given, expected);
}

module.exports = { verify };
