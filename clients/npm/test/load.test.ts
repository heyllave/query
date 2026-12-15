// The published entry point: `loadQuery` from the built package, fed each kind
// of source a consumer has — a path, the bytes, a fetch Response — with no
// wasm_exec.js loaded beforehand. Run `pnpm build` first.
//
// It loads dist/ rather than src/ on purpose: what a consumer installs is the
// built package, and only loading it proves the build emitted a working entry
// point. The specifier is therefore computed, which leaves TypeScript with no
// types for it — so the namespace is named as the source module's, and the
// test is checked against the same surface the package publishes.

import test from "node:test";

import type { FieldConfig } from "../src/types.ts";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath, pathToFileURL } from "node:url";
import { dirname, join } from "node:path";

const here = dirname(fileURLToPath(import.meta.url));
const wasmPath = join(here, "..", "query.wasm");
/** dist/ is the build of src/index.ts, so its shape is that module's. */
type Published = typeof import("../src/index.ts");

const distURL = pathToFileURL(join(here, "..", "dist", "index.js")).href;
const { loadQuery } = (await import(distURL)) as Published;

const sources = {
  path: () => wasmPath,
  "file URL": () => pathToFileURL(wasmPath),
  bytes: () => readFileSync(wasmPath),
  Response: () =>
    new Response(readFileSync(wasmPath), { headers: { "content-type": "application/wasm" } }),
  "Response without a wasm content type": () => Promise.resolve(new Response(readFileSync(wasmPath))),
};

for (const [name, source] of Object.entries(sources)) {
  test(`loadQuery reads the engine from a ${name}`, async () => {
    const q = await loadQuery(source());
    const qualifier = q.parse("state=draft").result;
    assert.ok(qualifier, "state=draft should parse");
    assert.equal(qualifier.type, "qualifier");
    const range = q.parse("total:1..5").result;
    assert.ok(range, "total:1..5 should parse");
    assert.equal(q.stringify(range).result, "total:1..5");
  });
}

test("loadQuery refuses a failed download", async () => {
  await assert.rejects(loadQuery(new Response("missing", { status: 404 })), /HTTP 404/);
});

/**
 * The value of a call that had to answer. Every bridge call returns the
 * result beside an optional error, and a test that goes on to read the
 * result has already decided the call succeeded — this says so once, with
 * the failure named, instead of at each use.
 */
function must<T>(value: T | undefined, what: string): T {
  assert.ok(value, `${what} should answer`);
  return value;
}

/** The message of a call that had to be refused. */
function refused(error: string | undefined, what: string): string {
  assert.ok(error, `${what} should be refused`);
  return error;
}

// The typed API over the bridge: complete, offer and applyCompletion, used
// the way a search box uses them, with the candidates for a value coming
// from somewhere the schema does not know about.
test("complete, offer and applyCompletion write a query from suggestions", async () => {
  const { applyCompletion } = (await import(distURL)) as Published;
  const q = await loadQuery(wasmPath);
  const fields = [
    { Name: "cluster", Type: "text" },
    { Name: "labels", Type: "text", Nested: true },
    { Name: "ready", Type: "boolean" },
  ] satisfies FieldConfig[];
  const strict = { explicitAnd: true, strictValues: true };
  const clusters = ["prod", "staging us", "🚀 lab"];

  let text = "clu";
  let cursor = text.length;
  let c = must(q.complete(text, cursor, fields, strict).result, "completing a field prefix");
  assert.equal(c.slot, "field");
  ({ query: text, cursor } = applyCompletion(text, c, c.items[0]));
  assert.equal(text, "cluster");

  text += "=st";
  cursor = text.length;
  c = must(q.complete(text, cursor, fields, strict).result, "completing a value prefix");
  assert.equal(c.slot, "value");
  assert.equal(c.field, "cluster");
  assert.equal(c.prefix, "st");
  assert.deepEqual(c.items, []);
  const needle = c.prefix;
  const offered = must(
    q.offer(c, clusters.filter((name) => name.startsWith(needle))).result,
    "offering cluster names",
  );
  assert.deepEqual(offered, [{ label: "staging us", text: '"staging us"', kind: "value" }]);
  ({ query: text, cursor } = applyCompletion(text, c, offered[0]));
  assert.equal(text, 'cluster="staging us"');
  assert.equal(cursor, text.length);

  text += " AND labels.";
  cursor = text.length;
  c = must(q.complete(text, cursor, fields, strict).result, "completing a nested key");
  assert.equal(c.slot, "key");
  const keys = must(q.offer(c, ["team", "my key"]).result, "offering nested keys");
  ({ query: text, cursor } = applyCompletion(text, c, keys[1]));
  assert.equal(text, 'cluster="staging us" AND ["labels.my key"]');

  text += "=x OR cluster=";
  c = must(q.complete(text, text.length, fields, strict).result, "completing after OR");
  const all = must(q.offer(c, clusters).result, "offering every cluster");
  ({ query: text, cursor } = applyCompletion(text, c, all[2]));
  assert.equal(text, 'cluster="staging us" AND ["labels.my key"]=x OR cluster="🚀 lab"');
  assert.equal(cursor, text.length);

  assert.equal(q.parseAndValidate(text, fields, strict).error, undefined);

  // Replacing a word in the middle keeps what follows it.
  const mid = must(
    q.complete("read=true AND cluster=prod", 2, fields, strict).result,
    "completing mid-query",
  );
  const first = must(mid.items[0], "a suggestion mid-query");
  assert.deepEqual(applyCompletion("read=true AND cluster=prod", mid, first), {
    query: "ready=true AND cluster=prod",
    cursor: 5,
  });

  assert.match(
    refused(q.complete("cluster=", 99, fields).error, "a cursor past the end"),
    /is not a position in the query/,
  );
  // A slot the language does not have, to prove offer refuses rather than
  // guessing. The whole point is that the typed signature forbids it, so the
  // call goes through unknown — the one place in this file that does.
  const offerAnySlot = q.offer as unknown as (
    slot: unknown,
    candidates: string[],
  ) => { error?: string };
  assert.match(
    refused(offerAnySlot({ slot: "bogus" }, []).error, "an unknown slot"),
    /unknown slot/,
  );
});
