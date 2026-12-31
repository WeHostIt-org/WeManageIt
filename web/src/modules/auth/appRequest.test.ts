import { assert, test } from "../observe/lib/testing";
import { appReturn, requestFrom, scopeWords } from "./appRequest";

test("the approval page reads the app's request from its address", () => {
  const r = requestFrom(
    "?response_type=code&client_id=app_1&redirect_uri=https%3A%2F%2Fbot.example.org%2Fcb&scope=work%3Aread%20work%3Awrite&state=a%2Bb&code_challenge=x&code_challenge_method=S256&nonce=n&prompt=consent&max_age=60",
  );
  assert.deepEqual(r, {
    responseType: "code",
    clientId: "app_1",
    redirectUri: "https://bot.example.org/cb",
    scope: "work:read work:write",
    state: "a+b",
    codeChallenge: "x",
    codeChallengeMethod: "S256",
    nonce: "n",
    prompt: "consent",
    maxAge: "60",
  });
  assert.equal(requestFrom("").clientId, "");
});

test("scopes are said in words", () => {
  assert.equal(
    scopeWords("work:read"),
    "See Work: projects, tasks and comments",
  );
  assert.equal(scopeWords("alert-rules:write"), "Change alert rules");
  assert.equal(scopeWords("incidents:resolve"), "Resolve: incidents");
});

test("signing in returns only to this instance's approval page", () => {
  const o = "https://wmi.example.org";
  const page = `${o}/oauth/apps/authorize?client_id=app_1`;
  assert.equal(appReturn(page, o), page);
  assert.equal(appReturn(`${o}.evil.org/oauth/apps/authorize?x`, o), "");
  assert.equal(appReturn("https://evil.org/oauth/apps/authorize?x", o), "");
  assert.equal(appReturn("javascript:alert(1)", o), "");
  assert.equal(appReturn(null, o), "");
});
