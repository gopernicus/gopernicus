import { test } from "node:test";
import assert from "node:assert/strict";
import { compareContract } from "./contract.ts";

test("compareContract", () => {
  const cases: [server: string, client: string, want: string][] = [
    ["0.1", "0.1", "match"],
    ["0.2", "0.1", "major"], // pre-1.0 minors may break
    ["1.3", "1.3", "match"],
    ["1.4", "1.3", "minor"],
    ["1.2", "1.3", "minor"],
    ["2.0", "1.3", "major"],
    ["", "1.3", "major"],
    ["1", "1.3", "major"],
    ["v1.3", "1.3", "major"],
  ];
  for (const [server, client, want] of cases) {
    assert.equal(compareContract(server, client), want, `${server} vs ${client}`);
  }
});
