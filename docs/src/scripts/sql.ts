// Lowering the real tree to SQL, as an illustration of what a consumer
// writes. Every identifier is looked up in the declared field list and every
// literal is bound as a parameter, so a hostile field name or value reaches
// the statement as $1, never as text. A construct with no template is
// refused rather than guessed at — a query must mean the same thing in SQL
// or not be lowered at all.

import type { TreeNode, TreeVal } from "./engine-api.js";
import { esc } from "./html.js";

/* ---------- SQL lowering (illustrative, from the real tree) ---------- */
export function wildcardToLike(p: string): string {
  var out = "";
  for (var i = 0; i < p.length; i++) {
    var c = p[i];
    if (c === "\\") {
      if (i + 1 < p.length && p[i + 1] === "*") {
        out += "*";
        i++;
        continue;
      }
      if (i + 1 < p.length && p[i + 1] === "\\") {
        i++;
      }
      out += "\\\\";
    } else if (c === "*") out += "%";
    else if (c === "%" || c === "_") out += "\\" + c;
    else out += c;
  }
  return out;
}
// The pane is read as a model of a translation, so it follows the rules the
// SQL guide gives. A field becomes a column only by matching one the field
// list declares, the key under a nested field is bound as a parameter, and a
// function or an operator is written only through the tables below. Anything
// else is refused. No text from the query reaches the clause: a field name is
// whatever the query supplied (["a' OR '1'='1"]=x parses) and a nested field
// accepts any key, so neither is safe to write, even after validation.
interface SQLField {
  name: string;
  nested: boolean;
  elements: SQLField[];
}
// SQL name, fewest arguments, most arguments. Every argument is a field.
var SQL_FUNCS = new Map<string, [string, number, number]>([
  ["lower", ["LOWER", 1, 1]],
  ["upper", ["UPPER", 1, 1]],
  ["trim", ["TRIM", 1, 1]],
  ["len", ["LENGTH", 1, 1]],
  ["coalesce", ["COALESCE", 1, 8]],
]);
var SQL_OPS = new Map<string, string>([
  ["=", "="],
  ["!=", "!="],
  [">", ">"],
  [">=", ">="],
  ["<", "<"],
  ["<=", "<="],
]);
function sqlFields(fieldsJSON: string): SQLField[] {
  function read(list: unknown): SQLField[] {
    var out: SQLField[] = [];
    if (!Array.isArray(list)) return out;
    list.forEach(function (raw: unknown) {
      if (!raw || typeof raw !== "object") return;
      // The engine reads a field's keys in any letter case.
      var f = new Map<string, unknown>();
      Object.entries(raw).forEach(function (kv) {
        f.set(kv[0].toLowerCase(), kv[1]);
      });
      var name = f.get("name");
      if (typeof name !== "string") return;
      out.push({ name: name, nested: f.get("nested") === true, elements: read(f.get("elements")) });
    });
    return out;
  }
  try {
    return read(JSON.parse(fieldsJSON));
  } catch {
    return [];
  }
}
// A declared name is the schema's own text, never the query's. It is written
// bare when it is a plain identifier and as a quoted identifier otherwise.
function sqlIdent(name: string): string {
  if (/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) return name;
  return '"' + name.replace(/"/g, '""') + '"';
}
// A function's name is echoed in a refusal only when it is a plain identifier,
// so the note cannot carry query text into the pane either.
function noTemplate(source: string | undefined): Error {
  var m = /^[A-Za-z_][A-Za-z0-9_]*(?=\()/.exec(source || "");
  return new Error(
    (m ? "the function " + m[0] : "a function here") +
      " has no SQL template. A translator maps each function it supports through a table of its own and refuses the rest.",
  );
}
function sqlCompile(root: TreeNode, fieldsJSON: string): { where: string; params: unknown[] } {
  var params: unknown[] = [];
  function bind(v: unknown): string {
    params.push(v);
    return "$" + params.length;
  }
  function declared(scope: SQLField[], name: string): SQLField | undefined {
    return scope.find(function (f) {
      return f.name === name;
    });
  }
  // The engine's lookup: the whole name, then the nested field before the
  // first dot. The key after it is the query's text, so it is bound.
  function column(path: string[], scope: SQLField[]): string {
    var name = path.join(".");
    var f = declared(scope, name);
    if (f) return sqlIdent(f.name);
    var dot = name.indexOf(".");
    var parent = dot > 0 ? declared(scope, name.slice(0, dot)) : undefined;
    if (parent && parent.nested) {
      return "(" + sqlIdent(parent.name) + " ->> " + bind(name.slice(dot + 1)) + ")";
    }
    throw new Error("it names a field the field list does not declare.");
  }
  // fieldFunc is the engine's printing of a call on the left: lower(name).
  // It is rendered only when it is exactly a listed function over fields. The
  // text is rebuilt from the function's name and the engine's own printing of
  // each field, and anything that does not come out the same is refused.
  function operand(n: TreeNode, scope: SQLField[]): string {
    if (!n.fieldFunc) return column(n.field || [], scope);
    var m = /^[A-Za-z_][A-Za-z0-9_]*(?=\()/.exec(n.fieldFunc);
    var fn = m ? SQL_FUNCS.get(m[0]) : undefined;
    var args = n.fields || [];
    if (!m || !fn || args.length < fn[1] || args.length > fn[2]) throw noTemplate(n.fieldFunc);
    var printed = args.map(function (path) {
      var s = queryStringify(JSON.stringify({ type: "presence", field: path }));
      if (s.error || typeof s.result !== "string") throw noTemplate(n.fieldFunc);
      return s.result;
    });
    if (n.fieldFunc !== m[0] + "(" + printed.join(", ") + ")") throw noTemplate(n.fieldFunc);
    return (
      fn[0] +
      "(" +
      args
        .map(function (path) {
          return column(path, scope);
        })
        .join(", ") +
      ")"
    );
  }
  function valueSQL(v: TreeVal | undefined): string {
    if (!v) return "NULL";
    var raw = v.raw;
    var mNow = raw.match(/^now\(\)\s*([+-])\s*(\d+)([smhdw])$/);
    if (/^now\(\)$/.test(raw)) return "NOW()";
    if (mNow) {
      var units: Record<string, string> = {
        s: "seconds",
        m: "minutes",
        h: "hours",
        d: "days",
        w: "weeks",
      };
      return "NOW() " + mNow[1] + " INTERVAL '" + mNow[2] + " " + units[mNow[3]] + "'";
    }
    if (v.type === "integer" || v.type === "decimal")
      return bind(v.value !== undefined && v.value !== null ? v.value : raw);
    if (v.type === "boolean") return bind(raw);
    return bind(typeof v.value === "string" ? v.value : raw);
  }
  function walk(n: TreeNode, scope: SQLField[]): string {
    switch (n.type) {
      case "binary": {
        if (n.op !== "AND" && n.op !== "OR")
          throw new Error("it joins two conditions with neither AND nor OR.");
        var l = walk(n.left!, scope),
          r = walk(n.right!, scope);
        return l + "\n  " + n.op + " " + r;
      }
      case "group":
        return "(" + walk(n.expr!, scope) + ")";
      case "not":
        return "NOT (" + walk(n.expr!, scope) + ")";
      case "presence":
        return operand(n, scope) + " IS NOT NULL";
      case "call":
        throw noTemplate(n.call);
      case "selector": {
        // The list is looked up like any field. Its condition names the
        // fields of one element when the list declares them.
        var base = n.base;
        var list =
          base && base.type === "presence"
            ? declared(scope, (base.field || []).join("."))
            : undefined;
        if (!list) throw new Error("it selects from something the field list does not declare.");
        var from = sqlIdent(list.name);
        var inner = n.inner ? walk(n.inner, list.elements.length ? list.elements : scope) : null;
        var sel = n.selector || "";
        if (sel === "first" || sel === "last" || !inner)
          return "EXISTS (SELECT 1 FROM " + from + ")";
        if (sel === "all")
          return "NOT EXISTS (SELECT 1 FROM " + from + " e WHERE NOT (" + inner + "))";
        if (sel === "none") return "NOT EXISTS (SELECT 1 FROM " + from + " e WHERE " + inner + ")";
        return "EXISTS (SELECT 1 FROM " + from + " e WHERE " + inner + ")";
      }
      case "qualifier": {
        var f = operand(n, scope);
        if (n.endValue) return f + " BETWEEN " + valueSQL(n.value) + " AND " + valueSQL(n.endValue);
        if (n.value && n.value.wildcard) {
          var neg = n.op === "!=";
          return (
            f + (neg ? " NOT LIKE " : " LIKE ") + bind(wildcardToLike(n.value.raw)) + " ESCAPE '\\'"
          );
        }
        var op = SQL_OPS.get(n.op || "");
        if (!op) throw new Error("it uses an operator with no SQL here.");
        return f + " " + op + " " + valueSQL(n.value);
      }
      default:
        throw new Error("it holds a node this pane does not know.");
    }
  }
  var where = walk(root, sqlFields(fieldsJSON));
  return { where: where, params: params };
}
export function renderSQL(root: TreeNode, fieldsJSON: string): string {
  try {
    var r = sqlCompile(root, fieldsJSON);
    var kw = function (s: string) {
      return '<span class="sq-kw">' + s + "</span>";
    };
    var body = esc(r.where)
      .replace(
        /\b(AND|OR|NOT|IN|BETWEEN|EXISTS|SELECT|FROM|WHERE|LIKE|ESCAPE|IS NOT NULL|NOW|INTERVAL)\b/g,
        function (m) {
          return kw(m);
        },
      )
      .replace(/\$(\d+)/g, '<span class="sq-p">$$$1</span>');
    var out = kw("SELECT") + " * " + kw("FROM") + " records\n" + kw("WHERE") + " " + body;
    if (r.params.length) {
      out +=
        '\n<span class="sq-c">-- ' +
        r.params
          .map(function (p, i) {
            return "$" + (i + 1) + " = " + esc(JSON.stringify(p));
          })
          .join(", ") +
        "</span>";
    }
    return out;
  } catch (e) {
    return esc("-- No SQL for this query: " + (e as Error).message);
  }
}
