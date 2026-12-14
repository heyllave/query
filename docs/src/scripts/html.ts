// Turning text into the HTML the panes show: escaping, and the two
// highlighters. Everything here is a pure function of its input, so it is
// testable without a document and shared by the panes that need it.

export function escJ(s: string): string {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}
export function hlJSON(src: string): string {
  var out = "",
    last = 0,
    m: RegExpExecArray | null;
  var re =
    /("(?:[^"\\]|\\.)*")(\s*:)?|(-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)|\b(true|false|null)\b|([{}\[\],])/g;
  while ((m = re.exec(src))) {
    out += escJ(src.slice(last, m.index));
    if (m[1] !== undefined)
      out +=
        '<span class="tok-' +
        (m[2] ? "jk" : "js") +
        '">' +
        escJ(m[1]) +
        "</span>" +
        (m[2] ? escJ(m[2]) : "");
    else if (m[3] !== undefined) out += '<span class="tok-jn">' + escJ(m[3]) + "</span>";
    else if (m[4] !== undefined) out += '<span class="tok-jb">' + escJ(m[4]) + "</span>";
    else out += '<span class="tok-jp">' + escJ(m[5]) + "</span>";
    last = re.lastIndex;
  }
  return out + escJ(src.slice(last));
}

export function esc(s: string): string {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}
var KW = /^(AND|OR|NOT|IN)$/i;
export function highlight(q: string): string {
  try {
    var out = "",
      i = 0,
      n = q.length;
    var push = function (cls: string, t: string) {
      out += '<span class="tok-' + cls + '">' + esc(t) + "</span>";
    };
    while (i < n) {
      var c = q[i];
      if (c === " ") {
        out += " ";
        i++;
        continue;
      }
      if (c === '"') {
        var j = i + 1;
        while (j < n && q[j] !== '"') j++;
        push("str", q.slice(i, Math.min(j + 1, n)));
        i = j + 1;
        continue;
      }
      if (c === "[") {
        var k = i + 1;
        while (k < n && q[k] !== "]") k++;
        push("field", q.slice(i, Math.min(k + 1, n)));
        i = k + 1;
        continue;
      }
      if ("=!<>:.+-*/%".indexOf(c) >= 0) {
        var m = q.slice(i).match(/^(!>=|!<=|!>|!<|!=|==|>=|<=|\.\.|[=<>:+\-*\/%])/);
        var op = m ? m[0] : c;
        push("op", op);
        i += op.length;
        continue;
      }
      if (c === "(" || c === ")" || c === ",") {
        push("punc", c);
        i++;
        continue;
      }
      if (/[0-9]/.test(c)) {
        var d = i;
        while (d < n && /[0-9A-Za-z:.\-]/.test(q[d]) && !/[=!<>():,]/.test(q[d])) d++;
        push("num", q.slice(i, d));
        i = d;
        continue;
      }
      var p = i;
      while (p < n && /[A-Za-z0-9_.\/\-@]/.test(q[p])) p++;
      var word = q.slice(i, p);
      if (KW.test(word)) push("kw", word);
      else if (q[p] === "(") push("fn", word);
      else push("field", word);
      i = p;
    }
    return out;
  } catch (e) {
    return esc(q);
  }
}
