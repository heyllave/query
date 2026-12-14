// Reading records and saying, in words, why one matched or did not.
//
// The explanation is built from the same tree the engine evaluated, so the
// per-condition breakdown cannot drift from the verdict above it: both come
// from one parse.

import type { TreeNode } from "./engine-api.js";
import { type JsonValue, type UserRecord } from "./fixtures.js";
import { esc } from "./html.js";

export function conjuncts(n: TreeNode | undefined): TreeNode[] {
  if (!n) return [];
  if (n.type === "binary" && n.op === "AND") return conjuncts(n.left).concat(conjuncts(n.right));
  return [n];
}
/**
 * Reads the record file. One object is as valid as a list of them, so a bare
 * object is wrapped; text that is not JSON at all yields no records rather
 * than throwing, because the person is probably still typing it.
 */
export function readRecords(text: string): UserRecord[] {
  try {
    var loaded: unknown = JSON.parse(text);
    return Array.isArray(loaded) ? (loaded as UserRecord[]) : [loaded as UserRecord];
  } catch (e) {
    return [];
  }
}
export function recName(r: UserRecord): string {
  if (r && typeof r === "object") {
    if (r.name !== undefined) return String(r.name);
    if (r.id !== undefined) return String(r.id);
    for (var k in r) {
      var v = r[k];
      if (typeof v === "string") return v;
    }
  }
  return "record";
}
export function recMeta(r: UserRecord): string {
  var parts = [];
  for (var k in r) {
    var v = r[k];
    if (k === "name" || typeof v === "object") continue;
    parts.push(k + "=" + v);
    if (parts.length === 2) break;
  }
  return parts.join("  ");
}

function lookup(rec: UserRecord, path: string[]): unknown {
  if (!path || !path.length) return undefined;
  var flat = path.join(".");
  if (Object.prototype.hasOwnProperty.call(rec, flat)) return rec[flat];
  var cur: JsonValue = rec;
  for (var i = 0; i < path.length; i++) {
    if (cur && typeof cur === "object" && !Array.isArray(cur) && path[i] in cur) cur = cur[path[i]];
    else return undefined;
  }
  return cur;
}
function showVal(v: unknown): string | null {
  if (v === undefined) return null;
  if (typeof v === "string") return '"' + (v.length > 28 ? v.slice(0, 28) + "…" : v) + '"';
  if (typeof v === "object")
    try {
      var s = JSON.stringify(v);
      return s.length > 36 ? s.slice(0, 36) + "…" : s;
    } catch (e) {
      return "…";
    }
  return String(v);
}
var OP_PHRASE: Record<string, string> = {
  "=": "equals",
  "!=": "is not",
  ">": "is more than",
  ">=": "is at least",
  "<": "is less than",
  "<=": "is at most",
  ":": "equals",
  "!>": "is not more than",
  "!>=": "is not at least",
  "!<": "is not less than",
  "!<=": "is not at most",
};
export function explain(n: TreeNode, rec: UserRecord, hit: boolean): string {
  var b = function (s: string) {
    return "<b>" + esc(s) + "</b>";
  };
  var val = function (s: string) {
    return '<span class="val">' + esc(s) + "</span>";
  };
  var bad = function (s: string) {
    return '<span class="bad">' + esc(s) + "</span>";
  };
  var held = function (path: string[], label: string) {
    var v = showVal(lookup(rec, path));
    return v === null
      ? "the record has no " + b(label)
      : "the record holds " + b(label) + " = " + (hit ? val(v) : bad(v));
  };
  switch (n.type) {
    case "qualifier": {
      var fLabel = n.fieldFunc || (n.field || []).join(".");
      var path = n.field && n.field.length ? n.field : (n.fields && n.fields[0]) || [];
      var want;
      if (n.endValue)
        want = "needs a value between " + val(n.value!.raw) + " and " + val(n.endValue.raw);
      else if (n.value && n.value.wildcard)
        want =
          (n.op === "!=" ? "must not match" : "must match") + " the pattern " + val(n.value.raw);
      else
        want =
          "needs a value that " +
          (OP_PHRASE[n.op!] || n.op) +
          " " +
          val(n.value ? n.value.raw : "");
      var pre = n.fieldFunc ? "compares the result of " + b(n.fieldFunc) + "; " : "";
      return pre + held(path, fLabel) + " — " + want + ".";
    }
    case "presence": {
      var p = n.field || [];
      return (
        "passes when " + b(p.join(".")) + " exists and is non-empty — " + held(p, p.join(".")) + "."
      );
    }
    case "selector": {
      var list = ((n.base && n.base.field) || []).join(".");
      var sel = n.selector || "any";
      var ph =
        sel === "all"
          ? "every element"
          : sel === "none"
            ? "no element"
            : sel === "first" || sel === "last"
              ? "the " + sel + " element exists"
              : "at least one element";
      return (
        "passes when " +
        ph +
        " of " +
        b(list) +
        (n.inner ? " satisfies the condition inside" : "") +
        "."
      );
    }
    case "not":
      return "inverts the condition inside — passes when it does not hold.";
    case "binary":
      return "passes when either side holds (OR).";
    case "group":
      return n.expr ? explain(n.expr, rec, hit) : "a grouped condition.";
    case "call":
      return "a function predicate — passes when " + b(n.call || "the call") + " returns true.";
    default:
      return "";
  }
}
