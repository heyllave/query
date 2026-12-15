// Rendering the parsed tree as the indented outline the Tree pane shows.
// Pure: it reads a node and returns HTML, so what the pane displays is a
// function of what the engine returned and nothing else.

import type { TreeNode, TreeVal } from "./engine-api.js";
import { esc } from "./html.js";

/* ---------- pretty tree ---------- */
function fieldName(n: TreeNode): string {
  return n.fieldFunc ? n.fieldFunc : (n.field || []).join(".");
}
function valText(v: TreeVal | undefined): string {
  if (!v) return "";
  return v.raw + (v.wildcard ? " (wildcard)" : "");
}
export function renderTree(root: TreeNode): string {
  if (!root) return "";
  var t = function (s: string) {
    return '<span class="tr-t">' + s + "</span>";
  };
  function walk(n: TreeNode, prefix: string, last: boolean, isRoot: boolean): string {
    var r = prettyLine(n);
    var out = isRoot ? r + "\n" : prefix + (last ? "└─ " : "├─ ") + r + "\n";
    var cp = isRoot ? "" : prefix + (last ? "   " : "│  ");
    var kids = children(n);
    kids.forEach(function (k, i) {
      out += walk(k, cp, i === kids.length - 1, false);
    });
    return out;
  }
  function children(n: TreeNode): TreeNode[] {
    switch (n.type) {
      case "binary":
        return [n.left, n.right].filter(Boolean) as TreeNode[];
      case "not":
      case "group":
        return n.expr ? [n.expr] : [];
      case "selector":
        return n.inner ? [n.inner] : [];
      default:
        return [];
    }
  }
  function prettyLine(n: TreeNode): string {
    var o = function (s: string) {
      return '<span class="tr-op">' + esc(s) + "</span>";
    };
    var v = function (s: string) {
      return '<span class="tr-v">' + esc(s) + "</span>";
    };
    switch (n.type) {
      case "binary":
        return t("Binary") + " " + o(n.op!);
      case "not":
        return t("Not");
      case "group":
        return t("Group");
      case "qualifier":
        return (
          t("Qualifier") +
          " " +
          esc(fieldName(n)) +
          " " +
          o(n.op!) +
          " " +
          v(valText(n.value)) +
          (n.endValue ? " " + o("..") + " " + v(valText(n.endValue)) : "")
        );
      case "presence":
        return t("Presence") + " " + esc(fieldName(n));
      case "call":
        return t("Call") + " " + v(n.call || "");
      case "selector":
        return (
          t("Selector") +
          " " +
          esc(fieldName((n.base || {}) as TreeNode)) +
          o("@" + (n.selector || "(…)"))
        );
      default:
        return t(n.type || "?");
    }
  }
  return walk(root, "", true, true);
}

/* per-condition breakdown: unwrap top-level AND chains, evaluate each part */
