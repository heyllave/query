// The playground: drives the editor with the real engine (query.wasm).
// Loaded as a bundled module from index.astro; wasm_exec.js is a classic
// script in the page head, so the Go runtime global exists before this runs.

import type { Completion, CompletionItem, EngineError, TreeNode } from "./engine-api.js";
import { FIELDS, GALLERY, RECORDS, type UserRecord } from "./fixtures.js";
import { esc, highlight, hlJSON } from "./html.js";
import { conjuncts, explain, readRecords, recMeta, recName } from "./records.js";
import { renderSQL } from "./sql.js";
import { tokenAt } from "./tokens.js";
import { renderTree } from "./tree.js";

var el = function <T extends HTMLElement = HTMLElement>(id: string): T {
  return document.getElementById(id) as T;
};
var input = el<HTMLInputElement>("pg-query"),
  hl = el("pg-hl"),
  fieldsBox = el<HTMLTextAreaElement>("pg-fields"),
  recordBox = el<HTMLTextAreaElement>("pg-record");
var verdict = el("pg-verdict"),
  verdictText = el("pg-verdict-text"),
  vsub = el("pg-vsub");
var mark = el("pg-mark"),
  errorList = el<HTMLUListElement>("pg-errors"),
  treeOut = el<HTMLPreElement>("pg-tree"),
  jsonOut = el<HTMLPreElement>("pg-json"),
  sqlOut = el<HTMLPreElement>("pg-sql");
var acBox = el("pg-ac"),
  acList = el<HTMLUListElement>("pg-ac-list"),
  acHead = el("pg-ac-head");
var condsList = el<HTMLUListElement>("pg-conds"),
  condsLabel = el("pg-conds-label"),
  condsRec = el("pg-conds-rec");
var resultsList = el<HTMLUListElement>("pg-results"),
  selIdx = 0;
var qtip = el("pg-qtip"),
  qtipT = el("pg-qtip-t"),
  qtipD = el("pg-qtip-d");
var stValid = el("st-valid"),
  stMatch = el("st-match"),
  stPos = el("st-pos"),
  stTime = el("st-time");
var ready = false,
  shown: Completion | null = null,
  shownItems: CompletionItem[] = [],
  picked = -1;

fieldsBox.value = "[\n  " + FIELDS.join(",\n  ") + "\n]";
recordBox.value = JSON.stringify(RECORDS, null, 2);

/* ---------- JSON highlighting ---------- */
/* a transparent textarea over a highlight layer, with a line gutter */
function jsonEditor(box: HTMLTextAreaElement, hlId: string, gutId: string): () => void {
  var hlEl = el(hlId),
    gut = el(gutId);
  function update() {
    hlEl.innerHTML = hlJSON(box.value) + "\n";
    var n = box.value.split("\n").length,
      nums = "";
    for (var i = 1; i <= n; i++) nums += i + "\n";
    gut.textContent = nums;
    sync();
  }
  function sync() {
    hlEl.scrollTop = box.scrollTop;
    hlEl.scrollLeft = box.scrollLeft;
    gut.scrollTop = box.scrollTop;
  }
  box.addEventListener("input", update);
  box.addEventListener("scroll", sync);
  box.addEventListener("keydown", function (e) {
    if (e.key === "Tab") {
      e.preventDefault();
      var s = box.selectionStart,
        t = box.selectionEnd;
      box.value = box.value.slice(0, s) + "  " + box.value.slice(t);
      box.setSelectionRange(s + 2, s + 2);
      update();
    }
  });
  update();
  return update;
}
var updFields = jsonEditor(fieldsBox, "pg-fields-hl", "pg-fields-gut");
var updRecord = jsonEditor(recordBox, "pg-record-hl", "pg-record-gut");

function syncHL() {
  hl.innerHTML = highlight(input.value);
  hl.scrollLeft = input.scrollLeft;
}
input.addEventListener("scroll", function () {
  hl.scrollLeft = input.scrollLeft;
});

function setVerdict(state: string, text: string) {
  verdict.dataset.state = state;
  verdictText.textContent = text;
}
var stTok = el<HTMLElement>("st-tok");
function setStatus() {
  var tok = ready ? tokenAt(input.value, input.selectionStart ?? 0) : null;
  if (tok) {
    stTok.innerHTML = "<b>" + esc(tok.t) + "</b> " + esc(tok.d);
  } else {
    stTok.textContent = "";
  }
  stPos.textContent = "Ln 1, Col " + ((input.selectionStart || 0) + 1);
}
function dot(id: string, ok: boolean) {
  var d = el(id);
  if (d) d.className = "dot " + (ok ? "ok" : "bad");
}

function showErrors(query: string, items: EngineError[] | null | undefined) {
  errorList.textContent = "";
  mark.textContent = "";
  if (!items || items.length === 0) {
    errorList.hidden = true;
    mark.hidden = true;
    return;
  }
  var bytes = new TextEncoder().encode(query),
    dec = function (a: number, b: number) {
      return new TextDecoder().decode(bytes.slice(a, b));
    };
  var f = items[0],
    start = Math.min(f.offset, bytes.length),
    end = Math.min(start + Math.max(f.length, 1), bytes.length);
  mark.appendChild(document.createTextNode(dec(0, start)));
  var hit = document.createElement("mark");
  hit.textContent = start === end ? " " : dec(start, end);
  mark.appendChild(hit);
  mark.appendChild(document.createTextNode(dec(end, bytes.length)));
  mark.hidden = false;
  items.forEach(function (it) {
    var li = document.createElement("li");
    var code = document.createElement("code");
    code.textContent = it.code;
    li.appendChild(code);
    li.appendChild(document.createTextNode(" @" + it.offset + ": " + it.message));
    if (it.hint) {
      var h = document.createElement("div");
      h.className = "hint";
      h.textContent = "Hint: " + it.hint;
      li.appendChild(h);
    }
    errorList.appendChild(li);
  });
  errorList.hidden = false;
}
function parseJSON(box: HTMLTextAreaElement): string {
  JSON.parse(box.value);
  return box.value;
}

function renderResults(recs: UserRecord[], hits: boolean[], root: TreeNode, fields: string) {
  resultsList.textContent = "";
  if (selIdx >= recs.length || selIdx < 0) selIdx = -1;
  if (selIdx < 0 || selIdx >= recs.length) {
    selIdx = hits.indexOf(true);
    if (selIdx < 0) selIdx = 0;
  }
  recs.forEach(function (r, i) {
    var li = document.createElement("li");
    li.className = (hits[i] ? "hit" : "miss") + (i === selIdx ? " sel" : "");
    var d = document.createElement("span");
    d.className = "rdot";
    li.appendChild(d);
    var nm = document.createElement("span");
    nm.className = "rname";
    nm.textContent = recName(r);
    var mt = document.createElement("span");
    mt.className = "rmeta";
    mt.textContent = recMeta(r);
    var row = document.createElement("button");
    row.type = "button";
    row.setAttribute("aria-pressed", i === selIdx ? "true" : "false");
    row.append(d, nm, mt);
    row.addEventListener("click", function () {
      selIdx = i;
      renderResults(recs, hits, root, fields);
    });
    li.appendChild(row);
    resultsList.appendChild(li);
  });
  if (recs.length && selIdx >= 0 && selIdx < recs.length) {
    condsRec.textContent = recName(recs[selIdx]);
    renderConds(root, fields, JSON.stringify(recs[selIdx]));
  } else {
    condsList.textContent = "";
    condsLabel.hidden = true;
  }
}
/* resolve a field path in the record the way the engine does: flat key
     first, then a descent through nested maps */
function renderConds(root: TreeNode, fields: string, record: string) {
  condsList.textContent = "";
  condsLabel.hidden = true;
  var parts = conjuncts(root);
  if (!parts.length) return;
  var rec: UserRecord;
  try {
    rec = JSON.parse(record);
  } catch (e) {
    rec = {};
  }
  var rows: { text: string; hit: boolean; node: TreeNode }[] = [];
  for (var i = 0; i < parts.length; i++) {
    var s = queryStringify(JSON.stringify(parts[i]));
    if (s.error) return; // bail silently: banner still shows the overall answer
    var m = queryMatch(s.result!, fields, record);
    if (m.error) return;
    rows.push({ text: s.result!, hit: !!m.result, node: parts[i] });
  }
  rows.forEach(function (r) {
    var li = document.createElement("li");
    li.className = r.hit ? "hit" : "miss";
    var cv = document.createElement("span");
    cv.className = "cv";
    cv.textContent = r.hit ? "✓" : "✗";
    var ct = document.createElement("span");
    ct.className = "ct";
    ct.textContent = r.text;
    var chev = document.createElement("span");
    chev.className = "cchev";
    chev.textContent = "▸";
    var toggle = document.createElement("button");
    toggle.type = "button";
    toggle.setAttribute("aria-expanded", "false");
    toggle.append(cv, ct, chev);
    var why = document.createElement("span");
    why.className = "why";
    why.innerHTML = explain(r.node, rec, r.hit);
    toggle.addEventListener("click", function () {
      var open = li.classList.toggle("open");
      toggle.setAttribute("aria-expanded", open ? "true" : "false");
    });
    li.append(toggle, why);
    condsList.appendChild(li);
  });
  condsLabel.hidden = false;
}

function renderValues(recs: UserRecord[], query: string, fields: string) {
  resultsList.textContent = "";
  condsList.textContent = "";
  condsLabel.hidden = true;
  showErrors(query, null);
  var computed = 0;
  recs.forEach(function (r) {
    var v = queryEval(query, fields, JSON.stringify(r));
    var li = document.createElement("li");
    var row = document.createElement("button");
    row.type = "button";
    var d = document.createElement("span");
    d.className = "rdot";
    var nm = document.createElement("span");
    nm.className = "rname";
    nm.textContent = recName(r);
    var mt = document.createElement("span");
    mt.className = "rmeta";
    if (v.error || v.result === null || v.result === undefined) {
      li.className = "miss";
      mt.textContent = "no value";
    } else {
      li.className = "hit";
      computed++;
      mt.textContent = "= " + String(v.result);
    }
    row.append(d, nm, mt);
    li.appendChild(row);
    resultsList.appendChild(li);
  });
  setVerdict("yes", "A value expression — computed per record");
  stValid.textContent = "value";
  stValid.className = "ok";
  stMatch.textContent = "= " + computed + "/" + recs.length;
  stMatch.className = computed > 0 ? "ok" : "bad";
  var note =
    "Value expressions compute a result instead of matching; in Go this is eval.CompileValue / Eval.";
  sqlOut.textContent = "-- " + note;
  treeOut.textContent = note;
  jsonOut.textContent = note;
  vsub.textContent = note + " A record without the fields it reads shows no value.";
}

function run() {
  syncHL();
  setStatus();
  if (!ready) return;
  var query = input.value;
  treeOut.textContent = "";
  jsonOut.textContent = "";
  sqlOut.textContent = "";
  condsList.textContent = "";
  condsLabel.hidden = true;
  var fields: string | undefined,
    record: string | undefined,
    okF = true,
    okR = true;
  try {
    fields = parseJSON(fieldsBox);
  } catch (e) {
    okF = false;
  }
  try {
    record = parseJSON(recordBox);
  } catch (e) {
    okR = false;
  }
  dot("dot-fields", okF);
  dot("dot-record", okR);
  if (!okF || !okR) {
    resultsList.textContent = "";
    condsList.textContent = "";
    condsLabel.hidden = true;
    showErrors(query, null);
    setVerdict("error", (okF ? "Records" : "Fields") + " is not valid JSON");
    stValid.textContent = "json error";
    stValid.className = "bad";
    stMatch.textContent = "—";
    stMatch.className = "";
    vsub.textContent = "";
    return;
  }
  if (query.trim() === "") {
    resultsList.textContent = "";
    condsList.textContent = "";
    condsLabel.hidden = true;
    showErrors(query, null);
    setVerdict("no", "Type a query.");
    vsub.textContent = "";
    stValid.textContent = "—";
    stValid.className = "";
    stMatch.textContent = "—";
    stMatch.className = "";
    stTime.textContent = "";
    return;
  }
  var t0 = performance.now();
  var parsed = queryParseAndValidate(query, fields!);
  if (parsed.error) {
    var recsV: UserRecord[] = [];
    try {
      recsV = JSON.parse(record!);
    } catch {
      recsV = [];
    }
    if (!Array.isArray(recsV)) recsV = [recsV];
    if (recsV.length) {
      var probe = queryEval(query, fields!, JSON.stringify(recsV[0]));
      if (!probe.error) {
        renderValues(recsV, query, fields!);
        return;
      }
    }
    resultsList.textContent = "";
    condsList.textContent = "";
    condsLabel.hidden = true;
    showErrors(query, parsed.errors || parsed.validationErrors);
    setVerdict(
      "error",
      parsed.errors
        ? "Syntax error"
        : parsed.validationErrors
          ? "Not allowed by the field list"
          : parsed.error,
    );
    stValid.textContent = "invalid";
    stValid.className = "bad";
    stMatch.textContent = "—";
    stMatch.className = "";
    dot("dot-query", false);
    vsub.textContent = "";
    stTime.textContent = "";
    return;
  }
  showErrors(query, null);
  dot("dot-query", true);
  stValid.textContent = "valid";
  stValid.className = "ok";
  jsonOut.innerHTML = hlJSON(JSON.stringify(parsed.result, null, 2));
  treeOut.innerHTML = renderTree(parsed.result!);
  sqlOut.innerHTML = renderSQL(parsed.result!, fields!);
  var recs = readRecords(record!);
  var hits: boolean[] = [],
    err: string | null = null;
  for (var ri = 0; ri < recs.length; ri++) {
    var mr = queryMatch(query, fields!, JSON.stringify(recs[ri]));
    if (mr.error) {
      err = mr.error;
      break;
    }
    hits.push(!!mr.result);
  }
  var ms = performance.now() - t0;
  stTime.textContent = ms < 1 ? "<1 ms" : Math.round(ms) + " ms";
  if (err) {
    setVerdict("error", err);
    stMatch.textContent = "—";
    stMatch.className = "";
    vsub.textContent = "";
    resultsList.textContent = "";
    return;
  }
  var nHit = hits.filter(Boolean).length;
  if (nHit > 0) {
    setVerdict("yes", nHit + " of " + recs.length + " records match");
    stMatch.textContent = "✓ " + nHit + "/" + recs.length;
    stMatch.className = "ok";
  } else {
    setVerdict("no", "No record matches");
    stMatch.textContent = "✗ 0/" + recs.length;
    stMatch.className = "bad";
    var parts = conjuncts(parsed.result!);
    var worst = "";
    var worstMiss = -1;
    if (parts.length > 1) {
      parts.forEach(function (part) {
        var txt = queryStringify(JSON.stringify(part));
        if (txt.error) return;
        var miss = 0;
        recs.forEach(function (r: UserRecord) {
          var m2 = queryMatch(txt.result!, fields!, JSON.stringify(r));
          if (!m2.error && !m2.result) miss++;
        });
        if (miss > worstMiss) {
          worstMiss = miss;
          worst = txt.result!;
        }
      });
    }
    if (worst) {
      vsub.textContent =
        worst +
        " alone excludes " +
        worstMiss +
        " of " +
        recs.length +
        " records — click one to see why.";
      renderResults(recs, hits, parsed.result!, fields!);
      return;
    }
  }
  renderResults(recs, hits, parsed.result!, fields!);
  vsub.textContent =
    "Filtered " +
    recs.length +
    " records in " +
    (ms < 1 ? "under a millisecond" : Math.round(ms) + " ms") +
    ", locally. Click a record to see why it matched or not.";
}

/* ---------- completion ---------- */
function hideAC() {
  shown = null;
  shownItems = [];
  picked = -1;
  acBox.hidden = true;
  acList.textContent = "";
  input.setAttribute("aria-expanded", "false");
  input.removeAttribute("aria-activedescendant");
}
var _mir: HTMLSpanElement | null = null,
  _anchor = 0;
/* viewport coordinates: the popover is position:fixed, so it rides above
     every panel, is never clipped by the editor, and its list scrolls */
function positionAC(anchor: number) {
  _anchor = anchor;
  var cs = getComputedStyle(input);
  if (!_mir) {
    _mir = document.createElement("span");
    _mir.style.cssText = "position:absolute;top:-9999px;left:0;visibility:hidden;white-space:pre;";
    document.body.appendChild(_mir);
  }
  _mir.style.fontFamily = cs.fontFamily;
  _mir.style.fontSize = cs.fontSize;
  _mir.style.fontWeight = cs.fontWeight;
  _mir.style.letterSpacing = cs.letterSpacing;
  _mir.textContent = input.value.slice(0, Math.max(0, anchor));
  var r = input.getBoundingClientRect();
  var x = r.left + (_mir.offsetWidth - input.scrollLeft);
  var maxX = Math.min(r.right, window.innerWidth - 8) - 300;
  if (x > maxX) x = Math.max(r.left, maxX);
  if (x < r.left) x = r.left;
  var y = r.bottom + 7;
  // flip above the line when there is no room below
  var est = Math.min(234, shownItems.length * 34) + 60;
  var viewH = window.visualViewport ? window.visualViewport.height : window.innerHeight;
  if (y + est > viewH - 8) y = Math.max(8, r.top - est - 7);
  acBox.style.left = Math.round(x) + "px";
  acBox.style.top = Math.round(y) + "px";
}
window.addEventListener(
  "scroll",
  function () {
    if (shown) positionAC(_anchor);
  },
  true,
);
window.addEventListener("resize", function () {
  if (shown) positionAC(_anchor);
});
function slotLabel(c: Completion): string {
  var s = c.slot,
    f = c.field ? " · " + c.field : "";
  return s === "field"
    ? "Fields"
    : s === "operator"
      ? "Operators" + f
      : s === "value"
        ? "Values" + f
        : s === "key"
          ? "Keys" + f
          : s === "function"
            ? "Functions"
            : s === "selector"
              ? "Selectors" + f
              : "Suggestions";
}
function glyph(k: string | undefined): string {
  return (
    (
      {
        field: "F",
        keyword: "K",
        value: "V",
        operator: "=",
        function: "ƒ",
        selector: "@",
      } as Record<string, string>
    )[k as string] || "•"
  );
}
function kindName(k: string | undefined): string {
  return (
    (
      {
        field: "field",
        keyword: "keyword",
        value: "value",
        operator: "operator",
        function: "function",
        selector: "selector",
      } as Record<string, string>
    )[k as string] || ""
  );
}
function boldPrefix(label: string, prefix: string): string {
  if (!prefix) return esc(label);
  var pl = prefix.length;
  if (label.toLowerCase().slice(0, pl) === prefix.toLowerCase())
    return "<b>" + esc(label.slice(0, pl)) + "</b>" + esc(label.slice(pl));
  return esc(label);
}
function ownCandidates(c: Completion): string[] {
  var recs = readRecords(recordBox.value);
  if (!recs.length || !c.field || c.lists) return [];
  var d = c.field.indexOf("."),
    root = d < 0 ? c.field : c.field.slice(0, d);
  var found: string[] = [],
    seen: Record<string, number> = {};
  recs.forEach(function (record: UserRecord) {
    if (!record || typeof record !== "object") return;
    var held = record[root];
    if (c.slot === "key" && held && typeof held === "object" && !Array.isArray(held)) {
      Object.keys(held).forEach(function (k) {
        if (!seen[k]) {
          seen[k] = 1;
          found.push(k);
        }
      });
    } else if (c.slot === "value" && c.items.length === 0) {
      if (d >= 0)
        held =
          held && typeof held === "object" && !Array.isArray(held)
            ? held[c.field!.slice(d + 1)]
            : null;
      if ((typeof held === "string" || typeof held === "number") && !seen[held]) {
        seen[held] = 1;
        found.push(String(held));
      }
    }
  });
  var typed = c.prefix.toLowerCase();
  return found
    .filter(function (nm) {
      return nm.toLowerCase().indexOf(typed) === 0;
    })
    .slice(0, 8);
}
function pickAt(ix: number) {
  picked = ix;
  Array.prototype.forEach.call(acList.children, function (li: Element, i: number) {
    li.setAttribute("aria-selected", i === ix ? "true" : "false");
    if (i === ix) {
      input.setAttribute("aria-activedescendant", li.id);
      if (li.scrollIntoView) li.scrollIntoView({ block: "nearest" });
    }
  });
}
function accept(ix: number) {
  var it = shownItems[ix];
  if (!shown || !it) return;
  var from = shown.replace.offset,
    to = from + shown.replace.length;
  input.value = input.value.slice(0, from) + it.text + input.value.slice(to);
  var cur = from + it.text.length;
  input.setSelectionRange(cur, cur);
  run();
  suggest();
}
function suggest() {
  if (!ready || document.activeElement !== input || input.selectionStart !== input.selectionEnd) {
    hideAC();
    return;
  }
  var fields;
  try {
    fields = parseJSON(fieldsBox);
  } catch (e) {
    hideAC();
    return;
  }
  var ans = queryComplete(input.value, fields, { cursor: input.selectionStart! });
  if (ans.error || ans.result!.slot === "none") {
    hideAC();
    return;
  }
  var c = ans.result!,
    items = c.items,
    own = ownCandidates(c);
  if (own.length > 0) {
    var off = queryOffer(JSON.stringify(c), JSON.stringify(own));
    if (!off.error) items = items.concat(off.result!);
  }
  var written = input.value.slice(c.replace.offset, c.replace.offset + c.replace.length);
  if (items.length === 0 || (items.length === 1 && items[0].text === written)) {
    hideAC();
    return;
  }
  shown = c;
  shownItems = items;
  acList.textContent = "";
  acHead.textContent = slotLabel(c);
  items.forEach(function (it, i) {
    var li = document.createElement("li");
    li.id = "pg-ac-" + i;
    li.setAttribute("role", "option");
    var ico = document.createElement("span");
    ico.className = "ico " + (it.kind || "value");
    ico.textContent = glyph(it.kind);
    li.appendChild(ico);
    var lbl = document.createElement("span");
    lbl.className = "lbl";
    lbl.innerHTML = boldPrefix(it.label, c.prefix);
    li.appendChild(lbl);
    var k = document.createElement("span");
    k.className = "k";
    k.textContent = it.detail || kindName(it.kind);
    li.appendChild(k);
    li.addEventListener("mousedown", function (e) {
      e.preventDefault();
      accept(i);
    });
    acList.appendChild(li);
  });
  positionAC(c.replace.offset);
  acBox.hidden = false;
  input.setAttribute("aria-expanded", "true");
  pickAt(0);
}

/* horizontal scroll on the one-line editor: inputs only scroll with the
     caret, so translate trackpad deltaX (and shift+wheel) into scrollLeft */
input.addEventListener(
  "wheel",
  function (e) {
    var dx = e.deltaX || (e.shiftKey ? e.deltaY : 0);
    if (!dx) return;
    var max = input.scrollWidth - input.clientWidth;
    if (max <= 0) return;
    e.preventDefault();
    input.scrollLeft = Math.max(0, Math.min(max, input.scrollLeft + dx));
    syncHL();
  },
  { passive: false },
);

/* ---------- hover insight on query tokens ---------- */
function hideTip() {
  qtip.hidden = true;
}
function charIndexAt(clientX: number): number {
  var cs = getComputedStyle(input);
  if (!_mir) {
    _mir = document.createElement("span");
    _mir.style.cssText = "position:absolute;top:-9999px;left:0;visibility:hidden;white-space:pre;";
    document.body.appendChild(_mir);
  }
  _mir.style.fontFamily = cs.fontFamily;
  _mir.style.fontSize = cs.fontSize;
  _mir.style.fontWeight = cs.fontWeight;
  _mir.style.letterSpacing = cs.letterSpacing;
  var r = input.getBoundingClientRect(),
    x = clientX - r.left + input.scrollLeft,
    q = input.value;
  var lo = 0,
    hi = q.length;
  while (lo < hi) {
    var mid = (lo + hi) >> 1;
    _mir.textContent = q.slice(0, mid + 1);
    if (_mir.offsetWidth < x) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}
function showFile(f: string) {
  document.querySelectorAll<HTMLElement>(".file").forEach(function (x) {
    x.classList.toggle("on", x.dataset.file === f);
  });
  ["query", "fields", "record"].forEach(function (g) {
    el("w-" + g).classList.toggle("on", g === f);
  });
}
document.querySelectorAll<HTMLElement>(".file").forEach(function (ft) {
  ft.addEventListener("click", function () {
    showFile(ft.dataset.file!);
    if (ft.dataset.file === "query") input.focus();
  });
});
document.querySelectorAll<HTMLButtonElement>(".otabs button").forEach(function (tb) {
  tb.addEventListener("click", function () {
    document.querySelectorAll<HTMLButtonElement>(".otabs button").forEach(function (x) {
      x.classList.toggle("on", x === tb);
    });
    document.querySelectorAll<HTMLElement>(".opane").forEach(function (p) {
      p.hidden = p.dataset.pane !== tb.dataset.tab;
    });
  });
});
document.querySelectorAll<HTMLButtonElement>(".show .bar button").forEach(function (tb) {
  tb.addEventListener("click", function () {
    document.querySelectorAll<HTMLButtonElement>(".show .bar button").forEach(function (x) {
      x.classList.toggle("on", x === tb);
    });
    document.querySelectorAll<HTMLPreElement>(".show pre[data-scp]").forEach(function (p) {
      p.hidden = p.dataset.scp !== tb.dataset.sc;
    });
  });
});

var gal = el("pg-gallery"),
  allSnips: { btn: HTMLButtonElement; row: HTMLDivElement; text: string }[] = [];
GALLERY.forEach(function (row) {
  var r = document.createElement("div");
  r.className = "gal-row";
  var c = document.createElement("span");
  c.className = "cat";
  c.textContent = row[0];
  r.appendChild(c);
  var set = document.createElement("span");
  set.className = "set";
  row[1].forEach(function (q) {
    var b = document.createElement("button");
    b.className = "snip";
    b.type = "button";
    b.textContent = q;
    b.addEventListener("click", function () {
      showFile("query");
      input.value = q;
      run();
      input.focus();
      suggest();
    });
    set.appendChild(b);
    allSnips.push({ btn: b, row: r, text: (row[0] + " " + q).toLowerCase() });
  });
  r.appendChild(set);
  gal.appendChild(r);
});
var filterBox = el<HTMLInputElement>("pg-filter"),
  filterCount = el("pg-filter-count");
function applyFilter() {
  var q = filterBox.value.trim().toLowerCase(),
    hits = 0;
  allSnips.forEach(function (s) {
    var on = !q || s.text.indexOf(q) >= 0;
    s.btn.hidden = !on;
    if (on) hits++;
  });
  document.querySelectorAll<HTMLElement>(".gal-row").forEach(function (r) {
    var any = Array.prototype.some.call(r.querySelectorAll(".snip"), function (b: HTMLElement) {
      return !b.hidden;
    });
    r.hidden = !any;
  });
  filterCount.textContent = q ? hits + " of " + allSnips.length : "";
}
filterBox.addEventListener("input", applyFilter);
/* format the JSON files in place */
document.querySelectorAll<HTMLElement>("[data-fmt]").forEach(function (b) {
  b.addEventListener("click", function () {
    var box = el<HTMLTextAreaElement>(b.dataset.fmt!);
    try {
      box.value = JSON.stringify(JSON.parse(box.value), null, 2);
      (box === fieldsBox ? updFields : updRecord)();
      run();
      var o = b.textContent;
      b.textContent = "✓";
      setTimeout(function () {
        b.textContent = o;
      }, 900);
    } catch (e) {
      var o2 = b.textContent;
      b.textContent = "invalid";
      setTimeout(function () {
        b.textContent = o2;
      }, 1200);
    }
  });
});
document.querySelectorAll<HTMLElement>("[data-copy]").forEach(function (b) {
  b.addEventListener("click", function () {
    if (navigator.clipboard) navigator.clipboard.writeText(b.dataset.copy!);
    var o = b.textContent;
    b.textContent = "copied";
    setTimeout(function () {
      b.textContent = o;
    }, 1200);
  });
});

syncHL();
startEngine();

function startEngine() {
  if (typeof Go === "undefined" || typeof WebAssembly === "undefined") {
    setVerdict("error", "This browser cannot run WebAssembly.");
    return;
  }
  var go = new Go();
  // Streaming compile overlaps download with compilation, and a byte counter
  // turns the 4.9 MB download into visible progress instead of a silent wait.
  // The reader sees decompressed bytes while Content-Length is the gzipped
  // size, so progress reports megabytes received, not a percentage.
  function progressResponse(r: Response): Response {
    if (!r.body) return r;
    var seen = 0;
    var counted = r.body.pipeThrough(
      new TransformStream<Uint8Array, Uint8Array>({
        transform(chunk, controller) {
          seen += chunk.byteLength;
          setVerdict("no", "Loading the engine… " + (seen / 1048576).toFixed(1) + " MB");
          controller.enqueue(chunk);
        },
      }),
    );
    return new Response(counted, { headers: { "content-type": "application/wasm" } });
  }
  function boot(res: WebAssembly.WebAssemblyInstantiatedSource) {
    void go.run(res.instance);
    // go.run parks in select{} after main() registers the globals
    // synchronously; assert that rather than assuming it.
    if (typeof queryMatch !== "function") {
      setVerdict("error", "The engine loaded but did not register its API.");
      return;
    }
    ready = true;
    run();
  }
  fetch("assets/query.wasm")
    .then(function (r) {
      if (!r.ok) throw new Error("query.wasm HTTP " + r.status);
      return WebAssembly.instantiateStreaming(progressResponse(r), go.importObject);
    })
    .then(boot)
    .catch(function () {
      // Streaming needs the right MIME type; a dev proxy may mangle it.
      // Fall back to the buffered path before giving up.
      fetch("assets/query.wasm")
        .then(function (r) {
          if (!r.ok) throw new Error("query.wasm HTTP " + r.status);
          return r.arrayBuffer();
        })
        .then(function (bytes) {
          return WebAssembly.instantiate(bytes, go.importObject);
        })
        .then(boot)
        .catch(function (err: unknown) {
          setVerdict("error", "Could not load the engine: " + (err as Error).message);
        });
    });
}

var tipRaf = 0;
input.addEventListener("mousemove", function (e) {
  if (tipRaf) return;
  tipRaf = requestAnimationFrame(function () {
    tipRaf = 0;
    if (!acBox.hidden) {
      hideTip();
      return;
    }
    var tok = tokenAt(input.value, charIndexAt(e.clientX));
    if (!tok) {
      hideTip();
      return;
    }
    qtipT.textContent = tok.t;
    qtipD.textContent = tok.d;
    qtip.hidden = false;
    var x = Math.min(e.clientX + 14, window.innerWidth - 310);
    qtip.style.left = x + "px";
    qtip.style.top = input.getBoundingClientRect().bottom + 8 + "px";
  });
});
input.addEventListener("mouseleave", hideTip);
input.addEventListener("input", hideTip);
input.addEventListener("blur", hideTip);

input.addEventListener("keydown", function (e) {
  if (!shown) return;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    var step = e.key === "ArrowDown" ? 1 : shownItems.length - 1;
    pickAt((picked + step) % shownItems.length);
  } else if (e.key === "Enter" || e.key === "Tab") {
    e.preventDefault();
    accept(picked);
  } else if (e.key === "Escape") {
    hideAC();
  }
});
input.addEventListener("keyup", function (e) {
  setStatus();
  if (["ArrowLeft", "ArrowRight", "Home", "End"].indexOf(e.key) >= 0) suggest();
});
input.addEventListener("click", function () {
  setStatus();
  suggest();
});
input.addEventListener("focus", suggest);
input.addEventListener("blur", hideAC);
input.addEventListener("input", function () {
  run();
  suggest();
});
[fieldsBox, recordBox].forEach(function (b) {
  b.addEventListener("input", run);
});
document.addEventListener("keydown", function (e) {
  var active = document.activeElement as HTMLElement | null;
  if (
    e.key === "/" &&
    active !== input &&
    !(
      active &&
      (active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.isContentEditable)
    )
  ) {
    e.preventDefault();
    showFile("query");
    input.focus();
    input.setSelectionRange(input.value.length, input.value.length);
  }
});
