// The raw WASM bridge, typed for the tests.
//
// These tests drive the engine's globals directly rather than going through
// loadSift, because the globals are the versioned wire contract the Go side
// promises and the clients pin. That contract is spelled queryX, not siftX,
// on purpose: renaming it would break every consumer on a published build.
//
// The shapes below are the ones wasm/bridge.go actually returns. A success
// carries "result" (or "valid" for queryValidate); a failure carries
// "error", the joined English message, and for parse and validation
// failures the per-issue lists beside it.
//
// Test-only: it is deliberately outside src/, so the published package keeps
// its surface.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

import type {
  BinaryExpr,
  Completion,
  CompletionItem,
  Expression,
  QualifierExpr,
} from "../src/types.js";

/**
 * What every coded entry of a failure carries, in either list:
 * internal/bridgejson/api.go parseFailure and bridgejson.go ValidationErrors
 * write the same four keys, and add "hint" only when there is one.
 */
export interface BridgeIssue {
  code: string;
  message: string;
  offset: number;
  length: number;
  /** api.go:192 — set only when `e.Hint != ""`. */
  hint?: string;
}

/** One entry of a failure's "errors" list, from api.go parseFailure. */
export interface ParseIssue extends BridgeIssue {
  kind: string;
}

/**
 * One entry of a failure's "validationErrors" list, from
 * bridgejson.go ValidationErrors. It names the field and operator the
 * failure is about rather than a lexical kind.
 */
export interface ValidationIssue extends BridgeIssue {
  field: string;
  op: string;
}

export interface BridgeFailure {
  result?: undefined;
  error: string;
  errors?: ParseIssue[];
  validationErrors?: ValidationIssue[];
}

/** Exactly one of result or error; the Go side never sets both. */
export type Envelope<T> =
  | { result: T; error?: undefined; errors?: undefined; validationErrors?: undefined }
  | BridgeFailure;

/**
 * queryValidate answers with "valid" rather than "result". A tree it could
 * not even read is a different answer again: api.go astFailure, which carries
 * "error" and no verdict at all.
 */
export type ValidateEnvelope =
  | { valid: true; error?: undefined; errors?: undefined; validationErrors?: undefined }
  | { valid: false; error?: undefined; errors: string[]; validationErrors?: ValidationIssue[] }
  | (BridgeFailure & { valid?: undefined });

/** Any answer the bridge gives; they share their failure half. */
export type AnyEnvelope = Envelope<unknown> | ValidateEnvelope;

/**
 * The grammar switches a call may carry. Every one of these calls also
 * accepts a bare number in the same position, meaning maxLength alone.
 */
export interface ParseOptions {
  maxLength?: number;
  explicitAnd?: boolean;
  strictValues?: boolean;
}

export interface CompleteOptions extends ParseOptions {
  cursor?: number;
}

/** Just the length bound, for the calls that have no grammar to switch. */
export interface LengthOptions {
  maxLength?: number;
}

/**
 * The bridge surface. Field sets and records cross as JSON text rather than
 * objects: the boundary is strings in both directions, and the tests assert
 * on that as much as on the answers.
 */
export interface Engine {
  queryParse(query: string, options?: number | ParseOptions): Envelope<Expression>;
  queryValidate(astJSON: string, fields: string, options?: number | LengthOptions): ValidateEnvelope;
  queryParseAndValidate(
    query: string,
    fields: string,
    options?: number | ParseOptions,
  ): Envelope<Expression>;
  queryStringify(astJSON: string, options?: number | LengthOptions): Envelope<string>;
  queryMatch(
    query: string,
    fields: string,
    record: string,
    options?: number | ParseOptions,
  ): Envelope<boolean>;
  queryEval(
    query: string,
    fields: string,
    record: string,
    options?: number | LengthOptions,
  ): Envelope<unknown>;
  queryComplete(
    query: string,
    fields: string,
    options?: number | CompleteOptions,
  ): Envelope<Completion>;
  queryOffer(completion: string, candidates: string): Envelope<CompletionItem[]>;
}

/**
 * The same bridge seen without its types, for the calls a test makes wrong
 * on purpose.
 *
 * Parts of the suite hand the engine an option of the wrong type, an option
 * it does not know, a non-string where a JSON string belongs, or one
 * argument too many — to prove it answers with an error instead of guessing
 * a default. Those are exactly the calls {@link Engine} exists to stop a
 * consumer writing by accident, so the two necessarily disagree, and the
 * disagreement is the point of the test.
 */
export type LooseEngine = {
  [K in keyof Engine]: (...args: unknown[]) => Envelope<unknown>;
};

/**
 * The bridge with its signatures removed. The cast goes through `unknown`, so
 * nothing becomes `any`, and it is the only place a typed call is loosened:
 * every misuse test described on {@link LooseEngine} goes through here, and
 * the narrow {@link Engine} stays exactly as strict as a consumer sees it.
 */
export function looseEngine(engine: Engine): LooseEngine {
  return engine as unknown as LooseEngine;
}

// ---------------------------------------------------------------------------
// Reading an envelope
//
// An envelope is a union, so a test that wants the success half has to say so.
// These helpers fail the test with the engine's own message when the answer is
// the other half, which keeps the call sites reading as assertions rather than
// as type gymnastics.
// ---------------------------------------------------------------------------

/** The result of a call that had to succeed. */
export function expectResult<T>(env: Envelope<T>): T {
  if (env.error !== undefined) assert.fail(`expected a result, got error: ${env.error}`);
  return env.result;
}

/** The failure of a call that had to fail. */
export function expectFailure(env: AnyEnvelope): BridgeFailure {
  if (env.error === undefined) assert.fail(`expected a failure, got: ${JSON.stringify(env)}`);
  return env;
}

/** The message of a call that had to fail. */
export function expectError(env: AnyEnvelope): string {
  return expectFailure(env).error;
}

/** The coded parse failures of a call that had to report some. */
export function expectIssues(env: AnyEnvelope): ParseIssue[] {
  const { errors } = expectFailure(env);
  if (errors === undefined || errors.length === 0) {
    assert.fail(`expected a structured errors array, got: ${JSON.stringify(env)}`);
  }
  return errors;
}

/** The coded validation failures of a call that had to report some. */
export function expectValidationIssues(env: AnyEnvelope): ValidationIssue[] {
  const list = env.validationErrors;
  if (list === undefined || list.length === 0) {
    assert.fail(`expected a validationErrors array, got: ${JSON.stringify(env)}`);
  }
  return list;
}

/** The verdict of a queryValidate call that read the tree and refused it. */
export function expectInvalid(env: ValidateEnvelope): {
  errors: string[];
  validationErrors?: ValidationIssue[];
} {
  if (env.valid !== false) assert.fail(`expected an invalid verdict, got: ${JSON.stringify(env)}`);
  return env;
}

/** The hint an issue had to carry. */
export function expectHint(issue: BridgeIssue): string {
  if (issue.hint === undefined) assert.fail(`expected a hint on ${issue.code}`);
  return issue.hint;
}

// ---------------------------------------------------------------------------
// Reading a tree
// ---------------------------------------------------------------------------

/** An expression that had to be a binary node. */
export function expectBinary(expr: Expression): BinaryExpr {
  assert.ok(expr.type === "binary", `expected a binary node, got ${expr.type}`);
  return expr;
}

/** An expression that had to be a qualifier node. */
export function expectQualifier(expr: Expression): QualifierExpr {
  assert.ok(expr.type === "qualifier", `expected a qualifier node, got ${expr.type}`);
  return expr;
}

/** Go's wasm_exec.js shim, which the engine is instantiated against. */
interface GoRuntime {
  importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): Promise<void>;
}

const here = dirname(fileURLToPath(import.meta.url));
const wasmPath = join(here, "..", "query.wasm");
const wasmExecPath = join(here, "..", "src", "wasm_exec.js");

/**
 * Loads Go's shim and instantiates the module once for a whole suite. What
 * comes back is globalThis, narrowed to the bridge the engine installed.
 */
export async function loadEngine(): Promise<Engine> {
  await import(wasmExecPath);
  const Go = (globalThis as unknown as { Go: new () => GoRuntime }).Go;
  const go = new Go();
  const { instance } = await WebAssembly.instantiate(readFileSync(wasmPath), go.importObject);
  // main() blocks on select{} to keep the module alive; it never resolves.
  void go.run(instance);
  return globalThis as unknown as Engine;
}
