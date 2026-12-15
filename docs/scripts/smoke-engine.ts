// Load the built engine the way the page does and assert the API the
// playground's ambient declarations promise. Usage:
//
//   node scripts/smoke-engine.ts [dir]      (Node strips the types)
//
// The point is to catch a build that produced a .wasm the page cannot drive:
// a missing global here means the page would fail at runtime with no clue.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

import type { Engine, EngineGlobalName } from "../src/scripts/engine-api.js";

/** Go's wasm_exec.js shim, which the engine is instantiated against. */
interface GoRuntime {
  importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): Promise<void>;
}

/** Every global the page calls. The page breaks if any one is missing. */
const api: EngineGlobalName[] = [
  "queryParseAndValidate",
  "queryStringify",
  "queryMatch",
  "queryComplete",
  "queryOffer",
  "queryEval",
];

const dir = process.argv[2] ?? "dist/assets";

await import(pathToFileURL(join(process.cwd(), dir, "wasm_exec.js")).href);
const Go = (globalThis as unknown as { Go: new () => GoRuntime }).Go;
const go = new Go();
const { instance } = await WebAssembly.instantiate(
  readFileSync(join(dir, "query.wasm")),
  go.importObject,
);
// main() blocks on select{} to keep the module alive; it never resolves.
void go.run(instance);

const installed = globalThis as unknown as Partial<Engine>;
const missing = api.filter((name) => typeof installed[name] !== "function");
if (missing.length) {
  console.error("engine smoke: missing globals:", missing.join(", "));
  process.exit(1);
}
// Every name in api was just shown to be a function, so the partial is whole.
const engine = installed as Engine;

const parsed = engine.queryParseAndValidate("status=ready", '[{"name":"status","type":"text"}]');
if (parsed.error) {
  console.error("engine smoke: parse failed:", parsed.error);
  process.exit(1);
}
console.log("engine smoke: all", api.length, "globals present; parse OK");
