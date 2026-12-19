import { assert, test } from "../observe/lib/testing";
import { siteSignInQuery, ticketTarget } from "./siteTicket";

test("site sign-in query keeps only the site, next and host", () => {
  assert.deepEqual(siteSignInQuery("?site=members&next=start&host=1&x=1"), {
    site: "members",
    params: "next=start&host=1",
  });
  assert.equal(siteSignInQuery("?site=../x"), null);
  assert.equal(siteSignInQuery(""), null);
});

test("ticket targets are a site's ticket address only", () => {
  const o = "https://core.example.com";
  assert.equal(
    ticketTarget("/pub/docs/members/_ticket?n=1", o),
    o + "/pub/docs/members/_ticket?n=1",
  );
  assert.equal(
    ticketTarget("https://docs.example.org/_ticket?n=1", o),
    "https://docs.example.org/_ticket?n=1",
  );
  assert.equal(ticketTarget("http://docs.example.org/_ticket", o), "");
  assert.equal(ticketTarget("javascript:alert(1)", o), "");
  assert.equal(ticketTarget("/api/me", o), "");
  assert.equal(ticketTarget("https://u:p@docs.example.org/_ticket", o), "");
});
