// Runs the shared cross-language corpus (/conformance/corpus.json) against the
// query WASM build. The Go API and the C library run the same file, so grammar drift
// between implementations becomes a failing build.

import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

import { loadEngine, expectResult, type AnyEnvelope } from "./engine.ts";

/**
 * A field config as the corpus writes it. Go reads both spellings of each
 * key, and the file uses both, so neither is the canonical one here. The
 * client only hands these back as JSON text, so the shape is a description
 * of the file rather than of the engine's config type.
 */
interface CorpusField {
  Name?: string;
  name?: string;
  /** A type name, or its number in the order Go's validate package declares. */
  Type?: string | number;
  type?: string | number;
  AllowedOps?: string[];
  allowedOps?: string[];
  Nested?: boolean;
  nested?: boolean;
  values?: string[];
  elements?: CorpusField[];
}

/** The calls a case can exercise. */
type CorpusOp = "parse" | "parseAndValidate" | "stringify" | "match" | "eval" | "complete";

/**
 * One case. Every field beyond id, desc, op and query belongs to a subset of
 * the ops, which is why they are all optional: a parse case has no record, a
 * complete case has no expected AST.
 */
interface CorpusCase {
  id: string;
  desc: string;
  op: CorpusOp;
  query: string;
  /** The field set to validate against, by name, or the configs inline. */
  fieldSet?: string;
  fields?: CorpusField[];
  expectError?: boolean;
  expectCode?: string;
  expectAst?: string;
  expectString?: string;
  record?: Record<string, unknown>;
  expectMatch?: boolean;
  expectValue?: number;
  tolerance?: number;
  /** The cursor in runes, for the clients that index a query that way. */
  cursor?: number;
  /** The same cursor in UTF-16 code units, which is what JavaScript indexes. */
  cursorUtf16?: number;
  strict?: boolean;
  expectSlot?: string;
  expectPrefix?: string;
  expectField?: string;
  expectTexts?: string[];
  expectReplace?: [number, number];
  expectReplaceUtf16?: [number, number];
  candidates?: string[];
  expectOffered?: string[];
}

interface Corpus {
  version: string;
  description: string;
  fieldSets: Record<string, CorpusField[]>;
  cases: CorpusCase[];
}

const here = dirname(fileURLToPath(import.meta.url));
const corpusPath = join(here, "..", "..", "..", "conformance", "corpus.json");

const EXPECTED_CASES = 173;

const corpus: Corpus = JSON.parse(readFileSync(corpusPath, "utf8"));
const w = await loadEngine();

function fieldsFor(tc: CorpusCase): string {
  return JSON.stringify(tc.fieldSet ? corpus.fieldSets[tc.fieldSet] : tc.fields);
}

test(`corpus has at least ${EXPECTED_CASES} cases`, () => {
  assert.ok(
    corpus.cases.length >= EXPECTED_CASES,
    `corpus has ${corpus.cases.length} cases, expected >= ${EXPECTED_CASES} (stale?)`
  );
});

for (const tc of corpus.cases) {
  test(`${tc.op}: ${tc.id}`, () => {
    const wantErr = tc.expectError === true;
    switch (tc.op) {
      case "parse": {
        const r = w.queryParse(tc.query);
        checkErr(r, wantErr);
        if (tc.expectCode) assert.equal(r.errors?.[0]?.code, tc.expectCode);
        if (!wantErr && tc.expectAst) assert.equal(expectResult(r).type, tc.expectAst);
        break;
      }
      case "parseAndValidate": {
        const r = w.queryParseAndValidate(tc.query, fieldsFor(tc));
        checkErr(r, wantErr);
        if (!wantErr && tc.expectAst) assert.equal(expectResult(r).type, tc.expectAst);
        break;
      }
      case "stringify": {
        const ast = w.queryParse(tc.query).result;
        const r = w.queryStringify(JSON.stringify(ast));
        if (tc.expectString) assert.equal(r.result, tc.expectString);
        break;
      }
      case "match": {
        const r = w.queryMatch(tc.query, fieldsFor(tc), JSON.stringify(tc.record ?? {}));
        if (wantErr) { assert.ok(r.error, "expected error"); break; }
        assert.equal(r.error, undefined, r.error);
        if (tc.expectMatch !== undefined) assert.equal(r.result, tc.expectMatch);
        break;
      }
      case "eval": {
        const r = w.queryEval(tc.query, fieldsFor(tc), JSON.stringify(tc.record ?? {}));
        if (wantErr) { assert.ok(r.error, "expected error"); break; }
        assert.equal(r.error, undefined, r.error);
        if (tc.expectValue !== undefined) {
          const tol = tc.tolerance ?? 1e-9;
          const got = expectResult(r);
          assert.ok(
            Math.abs(Number(got) - tc.expectValue) <= tol,
            `value ${String(got)}, want ${tc.expectValue} (±${tol})`
          );
        }
        break;
      }
      case "complete": {
        // A JavaScript string is indexed in UTF-16 code units, so this
        // client reads the cursor and the span the corpus gives in that unit.
        const r = w.queryComplete(tc.query, fieldsFor(tc), {
          cursor: tc.cursorUtf16,
          explicitAnd: tc.strict,
          strictValues: tc.strict,
        });
        assert.equal(r.error, undefined, r.error);
        const c = expectResult(r);
        assert.equal(c.slot, tc.expectSlot);
        assert.equal(c.prefix, tc.expectPrefix);
        if (tc.expectField !== undefined) assert.equal(c.field ?? "", tc.expectField);
        assert.deepEqual([c.replace.offset, c.replace.length], tc.expectReplaceUtf16);
        assert.deepEqual(c.items.map((it) => it.text), tc.expectTexts);
        assert.equal(
          tc.query.slice(c.replace.offset, c.replace.offset + c.replace.length).startsWith(
            c.quoted ? '"' : ""
          ),
          true
        );
        if (tc.candidates) {
          const offered = w.queryOffer(JSON.stringify(c), JSON.stringify(tc.candidates));
          assert.equal(offered.error, undefined, offered.error);
          assert.deepEqual(expectResult(offered).map((it) => it.text), tc.expectOffered);
        }
        break;
      }
      default:
        throw new Error(`unknown op ${String(tc.op)}`);
    }
  });
}

function checkErr(r: AnyEnvelope, wantErr: boolean) {
  if (wantErr) assert.ok(r.error, "expected error");
  else assert.equal(r.error, undefined, r.error);
}
