// Ensure the playground engine exists at public/assets before astro runs.
// CI copies the engine in beforehand, so this is a no-op there; locally it
// builds query.wasm with the Go toolchain so `npm run dev` just works.
import { execFileSync } from "node:child_process";
import { chmodSync, copyFileSync, existsSync, mkdirSync, readdirSync, statSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const here = dirname(fileURLToPath(import.meta.url));
const assets = join(here, "..", "public", "assets");
const wasm = join(assets, "query.wasm");
const exec = join(assets, "wasm_exec.js");
const force = process.argv.includes("--force");

function newestGoMtime(dir: string): number {
  let newest = 0;
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    if (e.name === "node_modules" || e.name === ".git" || e.name === "dist") continue;
    const full = join(dir, e.name);
    if (e.isDirectory()) newest = Math.max(newest, newestGoMtime(full));
    else if (e.name.endsWith(".go")) newest = Math.max(newest, statSync(full).mtimeMs);
  }
  return newest;
}

const repo = join(here, "..", "..");
if (!force && existsSync(wasm) && existsSync(exec)) {
  // A present engine can still be stale: rebuild when any .go file in the
  // repo is newer than it, so pnpm dev never demos yesterday's behavior.
  if (statSync(wasm).mtimeMs >= newestGoMtime(repo)) {
    console.log("engine: query.wasm up to date, skipping build (use --force to rebuild)");
    process.exit(0);
  }
  console.log("engine: query.wasm is older than the Go sources, rebuilding");
}

let goroot;
try {
  goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim();
} catch {
  console.error(
    "engine: query.wasm is missing and the Go toolchain is not on PATH.\n" +
      "Install Go (https://go.dev/dl/) or place query.wasm and wasm_exec.js in docs/public/assets/.",
  );
  process.exit(1);
}

mkdirSync(assets, { recursive: true });
execFileSync("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", wasm, "."], {
  cwd: join(repo, "wasm"),
  env: { ...process.env, GOOS: "js", GOARCH: "wasm" },
  stdio: "inherit",
});
// Go ships wasm_exec.js read-only when GOROOT is a read-only store (nix,
// Homebrew), and copyFileSync keeps the mode, so the next build cannot
// overwrite what the last one wrote. Make it writable first.
copyFileSync(join(goroot, "lib", "wasm", "wasm_exec.js"), exec);
chmodSync(exec, 0o644);
console.log("engine: built query.wasm and copied wasm_exec.js");
