// Runs every gallery example, and the query the page loads with, against the
// records the playground ships, using the real engine.
//
// The gallery is a promise: click an example and see it do something. An
// example that no longer parses, or that matches none of the records, breaks
// that promise quietly — the page still renders, it just teaches nothing. So
// an example that matches nothing fails this check, and a query in the
// "eval" category has to compute a value for at least one record.
//
// Usage: pnpm verify:examples

import { readFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

import { FIELDS, GALLERY, RECORDS } from "../src/scripts/fixtures.js";
import type { Engine } from "../src/scripts/engine-api.js";

interface GoRuntime {
  importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): Promise<void>;
}

const assets = join(process.cwd(), "public", "assets");
await import(pathToFileURL(join(assets, "wasm_exec.js")).href);
const Go = (globalThis as unknown as { Go: new () => GoRuntime }).Go;
const go = new Go();
const { instance } = await WebAssembly.instantiate(
  readFileSync(join(assets, "query.wasm")),
  go.importObject,
);
void go.run(instance);
const engine = globalThis as unknown as Engine;

const fields = "[" + FIELDS.join(",") + "]";
const total = RECORDS.length;
const records = RECORDS.map((r) => JSON.stringify(r));
let bad = 0;

/** An example must parse, validate, and select at least one record. */
function check(q: string): void {
  const parsed = engine.queryParseAndValidate(q, fields);
  if (parsed.error) {
    const why = parsed.errors ?? parsed.validationErrors;
    console.log("INVALID:", q, "->", why ? JSON.stringify(why) : parsed.error);
    bad++;
    return;
  }
  let hits = 0;
  for (const record of records) {
    const m = engine.queryMatch(q, fields, record);
    if (m.error) {
      console.log("MATCH ERROR:", q, m.error);
      bad++;
      return;
    }
    if (m.result) hits++;
  }
  const note = hits === 0 ? "  <-- MATCHES NOTHING" : hits === total ? "  (matches all)" : "";
  console.log(`${String(hits).padStart(2)}/${total}  ${q}${note}`);
  if (hits === 0) bad++;
}

/** An eval example computes a value rather than selecting records. */
function checkEval(q: string): void {
  let computed = 0;
  let firstError: string | null = null;
  for (const record of records) {
    const v = engine.queryEval(q, fields, record);
    if (v.error) {
      firstError ??= v.error;
      continue;
    }
    if (v.result !== null && v.result !== undefined) computed++;
  }
  if (computed === 0) {
    console.log("EVAL DEAD:", q, firstError ?? "(all null)");
    bad++;
    return;
  }
  console.log(`${String(computed).padStart(2)}/${total}  ${q}  (eval)`);
}

// The query the page loads with lives in the markup, not the fixtures.
const landing = readFileSync(join(process.cwd(), "src", "pages", "index.astro"), "utf8");
const initial = landing.match(/id="pg-query"[^>]*?value="([^"]+)"/s)?.[1];
if (!initial) {
  console.error("verify-examples: could not find the playground's initial query in index.astro");
  process.exit(1);
}
console.log("the query the page loads with:");
check(initial.replace(/&quot;/g, '"').replace(/&amp;/g, "&"));

for (const [category, queries] of GALLERY) {
  console.log("\n" + category + ":");
  for (const q of queries) (category === "eval" ? checkEval : check)(q);
}

console.log(bad === 0 ? "\nall examples hold" : `\n${bad} example(s) need attention`);
process.exit(bad === 0 ? 0 : 1);
