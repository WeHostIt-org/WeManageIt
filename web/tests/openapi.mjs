import SwaggerParser from "@apidevtools/swagger-parser";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

const spec = await SwaggerParser.validate(
  fileURLToPath(new URL("../../docs/openapi.json", import.meta.url)),
);
let operations = 0;
for (const [path, methods] of Object.entries(spec.paths)) {
  for (const [method, operation] of Object.entries(methods)) {
    operations++;
    assert.ok(operation.operationId, `${method} ${path} needs an operationId`);
    for (const parameter of path.matchAll(/\{([^}]+)\}/g))
      assert.ok(
        operation.parameters.some(
          (p) => p.name === parameter[1] && p.in === "path" && p.required,
        ),
      );
  }
}
console.log(
  `OpenAPI 3.1 validated: ${operations} operations, resolved references and path parameters.`,
);
