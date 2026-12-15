// The shapes the engine answers with, and the globals it installs.
//
// wasm_exec.js defines the Go runtime class, and running query.wasm installs
// the query* functions on globalThis. The shapes mirror internal/bridgejson
// (api.go, complete.go): every call answers with {result} on success or
// {error, errors?, validationErrors?} on failure.
//
// The globals are spelled queryX, not siftX, on purpose: they are the
// versioned wire contract the clients and the conformance corpus pin, so
// renaming them would break every consumer on a published build.

export type Envelope<T> =
  | { result: T; error?: undefined }
  | {
      result?: undefined;
      error: string;
      errors?: EngineError[];
      validationErrors?: EngineError[];
    };

export interface EngineError {
  code: string;
  message: string;
  offset: number;
  length: number;
  hint?: string;
  kind?: string;
  field?: string;
  op?: string;
}

export interface CompletionItem {
  label: string;
  text: string;
  kind?: string;
  detail?: string;
}

export interface Completion {
  slot: string;
  replace: { offset: number; length: number };
  prefix: string;
  items: CompletionItem[];
  field?: string;
  type?: string;
  operator?: string;
  function?: string;
  lists?: string[];
  quoted?: boolean;
}

export interface TreeVal {
  type: string;
  raw: string;
  value?: unknown;
  wildcard?: boolean;
  quoted?: boolean;
}

export interface TreeNode {
  type: string;
  op?: string;
  field?: string[];
  fields?: string[][];
  fieldFunc?: string;
  call?: string;
  selector?: string;
  value?: TreeVal;
  endValue?: TreeVal;
  left?: TreeNode;
  right?: TreeNode;
  expr?: TreeNode;
  inner?: TreeNode;
  base?: TreeNode;
}

/**
 * Every engine call the page makes. Kept as one interface so a build that
 * installed fewer globals than the page drives is caught by the smoke check
 * rather than at runtime in someone's browser.
 */
export interface Engine {
  queryParseAndValidate(q: string, fields: string): Envelope<TreeNode>;
  queryStringify(astJSON: string): Envelope<string>;
  queryMatch(q: string, fields: string, record: string): Envelope<boolean>;
  queryComplete(q: string, fields: string, opts: { cursor: number }): Envelope<Completion>;
  queryOffer(completion: string, candidates: string): Envelope<CompletionItem[]>;
  queryEval(q: string, fields: string, record: string): Envelope<unknown>;
}

/** The name of one engine global, so a list of them cannot drift. */
export type EngineGlobalName = keyof Engine;

declare global {
  // eslint-disable-next-line no-var
  var Go: {
    new (): {
      importObject: WebAssembly.Imports;
      run(instance: WebAssembly.Instance): Promise<void>;
    };
  };
  function queryParseAndValidate(q: string, fields: string): Envelope<TreeNode>;
  function queryStringify(astJSON: string): Envelope<string>;
  function queryMatch(q: string, fields: string, record: string): Envelope<boolean>;
  function queryComplete(q: string, fields: string, opts: { cursor: number }): Envelope<Completion>;
  function queryOffer(completion: string, candidates: string): Envelope<CompletionItem[]>;
  function queryEval(q: string, fields: string, record: string): Envelope<unknown>;
}
