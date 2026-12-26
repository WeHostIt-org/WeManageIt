import { assert, test } from "../observe/lib/testing";
import {
  appendReference,
  isBrowsable,
  isReference,
  parseReference,
} from "./references";

test("references are recognised and split", () => {
  assert(isReference(" bao://secret/a#b"));
  assert(isReference("azurekv://main/db") && isReference("awssm://main/a#b"));
  assert(!isReference("aws://123456789012/eu-west-1"));
  assert(!isBrowsable("azurekv://main/db") && isBrowsable("bao://secret/a"));
  assert(
    appendReference("", "awssm://main/prod/db#password") ===
      "DB_PASSWORD=awssm://main/prod/db#password\n",
  );
  assert(!isReference("$secret:vault/a") && !isReference(undefined));
  const r = parseReference("bao://secret/web/db/#password");
  assert(r.path === "secret/web/db" && r.key === "password");
  assert(parseReference("bao://secret/web/db").key === "value");
});

test("appendReference names the key after the secret", () => {
  assert(
    appendReference("A=1", "bao://secret/web/db#password") ===
      "A=1\nDB_PASSWORD=bao://secret/web/db#password\n",
  );
  assert(
    appendReference("", "bao://secret/web/api-token") ===
      "API_TOKEN=bao://secret/web/api-token\n",
  );
  assert(
    appendReference("A=1\n", "bao://kv/1st#v.x").startsWith("A=1\n_1ST_V_X="),
  );
});
