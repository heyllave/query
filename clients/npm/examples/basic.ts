/**
 * Basic TypeScript example: parse, validate, and stringify queries.
 *
 * Run:
 *   cd clients/npm
 *   npm run build:wasm
 *   npx tsx examples/basic.ts
 */

import { loadQuery, visit, walk, fields, fieldToString } from "../src/index.js";
import type { Visitor, Value, QualifierExpr, PresenceExpr, CallExpr, BinaryExpr, UnaryExpr, GroupExpr, SelectorExpr } from "../src/index.js";

async function main() {
  const q = await loadQuery(new URL("../query.wasm", import.meta.url));

  // -----------------------------------------------------------------------
  // 1. Parse a query
  // -----------------------------------------------------------------------
  console.log("=== Parse ===");
  const { result: ast, error } = q.parse("state=draft AND total>50000");
  if (error) {
    console.error("Parse error:", error);
    return;
  }
  console.log("AST:", JSON.stringify(ast, null, 2));

  // -----------------------------------------------------------------------
  // 2. Validate against field config
  // -----------------------------------------------------------------------
  console.log("\n=== Validate ===");
  const fieldConfigs = [
    { Name: "state", Type: 0, AllowedOps: ["=", "!=", "*", "?"] },
    { Name: "total", Type: 2, AllowedOps: ["=", "!=", ">", ">=", "<", "<=", ".."] },
  ];
  const validation = q.validate(ast!, fieldConfigs);
  console.log("Valid:", validation.valid);

  // -----------------------------------------------------------------------
  // 3. Stringify back to query
  // -----------------------------------------------------------------------
  console.log("\n=== Stringify ===");
  const { result: queryStr } = q.stringify(ast!);
  console.log("Query:", queryStr);

  // -----------------------------------------------------------------------
  // 4. Extract fields
  // -----------------------------------------------------------------------
  console.log("\n=== Fields ===");
  const fieldPaths = fields(ast!);
  for (const fp of fieldPaths) {
    console.log(" ", fieldToString(fp));
  }

  // -----------------------------------------------------------------------
  // 5. Walk the AST
  // -----------------------------------------------------------------------
  console.log("\n=== Walk ===");
  walk(ast!, (node) => {
    console.log("  node:", node.type);
    return true;
  });

  // -----------------------------------------------------------------------
  // 6. SQL generation via Visitor
  // -----------------------------------------------------------------------
  // Everything that reaches the SQL text comes from the two tables below. A
  // field name is text the query supplies (["1=1 OR state"]=x parses, and a
  // nested field accepts any key), so it is looked up and never interpolated,
  // even after validation. The tables are Maps, not objects, so that a field
  // named "constructor" misses.
  console.log("\n=== SQL Visitor ===");
  const columns = new Map<string, string>([
    ["state", "invoices.state"],
    ["total", "invoices.total"],
  ]);
  const operators = new Map<string, string>([
    ["=", "="],
    ["!=", "!="],
    [">", ">"],
    [">=", ">="],
    ["<", "<"],
    ["<=", "<="],
  ]);
  const params: unknown[] = [];

  const column = (path: string[]): string => {
    const col = columns.get(path.join("."));
    if (col === undefined) {
      throw new Error(`field ${JSON.stringify(path.join("."))} cannot be queried`);
    }
    return col;
  };
  // A literal is bound as a parameter. now(), 1+1 and [other] are computed
  // values; a real consumer lowers the ones it supports and refuses the rest.
  const bind = (v: Value): string => {
    if (v.type === "function" || v.type === "arithmetic" || v.type === "field") {
      throw new Error(`no SQL lowering for the ${v.type} value ${v.raw}`);
    }
    params.push(v.value);
    return `$${params.length}`;
  };

  const sqlVisitor: Visitor<string> = {
    visitBinary(e: BinaryExpr): string {
      const left = visit(sqlVisitor, e.left);
      const right = visit(sqlVisitor, e.right);
      return `${left} ${e.op === "AND" ? "AND" : "OR"} ${right}`;
    },
    visitUnary(e: UnaryExpr): string {
      return `NOT (${visit(sqlVisitor, e.expr)})`;
    },
    visitQualifier(e: QualifierExpr): string {
      // A function on the left (lower(name)=john) arrives as its source text.
      // A real consumer maps each function it supports to a SQL template.
      if (e.fieldFunc) {
        throw new Error(`no SQL template for ${e.fieldFunc}`);
      }
      const field = column(e.field);
      if (e.endValue) {
        return `${field} BETWEEN ${bind(e.value)} AND ${bind(e.endValue)}`;
      }
      if (e.value.wildcard) {
        // `*` matches anything; `\*` and `\\` are literals. LIKE's own
        // metacharacters in the data are escaped, so the clause names the
        // escape character.
        const pattern = String(e.value.raw).replace(
          /\\([*\\])|[*%_\\]/g,
          (m: string, literal?: string) =>
            literal === "*" ? "*" : literal === "\\" ? "\\\\" : m === "*" ? "%" : "\\" + m,
        );
        params.push(pattern);
        const like = e.op === "!=" ? "NOT LIKE" : "LIKE";
        return `${field} ${like} $${params.length} ESCAPE '\\'`;
      }
      const op = operators.get(e.op);
      if (op === undefined) {
        throw new Error(`no SQL operator for ${e.op}`);
      }
      return `${field} ${op} ${bind(e.value)}`;
    },
    visitPresence(e: PresenceExpr): string {
      return `${column(e.field)} IS NOT NULL`;
    },
    visitCall(e: CallExpr): string {
      // A predicate function has no SQL of its own: a real consumer maps each
      // name it supports to a template, with its argument count. The call's
      // source is text the query supplies, so it is never written into the
      // clause, not even inside a comment.
      throw new Error(`no SQL template for ${e.call}`);
    },
    visitGroup(e: GroupExpr): string {
      return `(${visit(sqlVisitor, e.expr)})`;
    },
    visitSelector(_e: SelectorExpr): string {
      // A selector becomes EXISTS over the list's own table, which this
      // example does not have; examples/sql in the Go module shows the shape.
      throw new Error("no SQL lowering for selectors in this example");
    },
  };

  const where = visit(sqlVisitor, ast!);
  console.log("  WHERE", where);
  console.log("  params:", params);

  // The visitor refuses what its tables do not hold. Both queries parse.
  for (const hostile of ['"1=1 OR state"=x', 'f("*/ OR 1=1 --")']) {
    try {
      console.log("  WHERE", visit(sqlVisitor, q.parse(hostile).result!));
    } catch (err) {
      console.log(`  ${hostile} → refused: ${(err as Error).message}`);
    }
  }

  // -----------------------------------------------------------------------
  // 6b. Evaluate a predicate / value against a record
  // -----------------------------------------------------------------------
  console.log("\n=== Match / Eval ===");
  const record = { state: "draft", total: 60000, base: 50000 };
  const matched = q.match("state=draft AND total>50000", fieldConfigs, record);
  console.log("  match state=draft AND total>50000 →", matched.result);

  const crossField = q.match("total>[base]", fieldConfigs, record);
  console.log("  match total>[base] (cross-field)  →", crossField.result);

  const computed = q.eval("[base]*1.1", fieldConfigs, record);
  console.log("  eval  [base]*1.1                  →", computed.result);

  // -----------------------------------------------------------------------
  // 7. Parse error handling
  // -----------------------------------------------------------------------
  console.log("\n=== Error handling ===");
  const bad = q.parse("=invalid");
  console.log("  Error:", bad.error);

  // -----------------------------------------------------------------------
  // 8. Complex queries
  // -----------------------------------------------------------------------
  console.log("\n=== Complex queries ===");
  const queries = [
    "state=draft",
    "name=John*",
    "(state=draft OR state=issued) AND total>50000",
    "NOT state=cancelled",
    "created_at:2026-01-01..2026-03-31",
    "labels.dev=jane",
    "tire_size",
  ];
  for (const query of queries) {
    const { result: r, error: e } = q.parse(query);
    const status = e ? `ERROR: ${e}` : "OK";
    const roundTrip = r ? q.stringify(r).result : "";
    console.log(`  ${query.padEnd(50)} ${status.padEnd(6)} → ${roundTrip}`);
  }
}

main().catch(console.error);
