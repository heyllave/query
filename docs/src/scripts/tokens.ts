// What each function, operator and keyword means, and which one the cursor
// is on. The hover card is the only place the language explains itself
// in passing, so these read as sentences rather than signatures.

var FN_DOC: Record<string, string> = {
  lower: "lowercases text: lower(name)=john* matches case-insensitively.",
  upper: "uppercases text: upper(name)=JOHN.",
  trim: "strips surrounding whitespace from text.",
  len: "the length of text or a list: len(name)>5.",
  contains: 'true when the first value contains the second: contains(name, "check").',
  startsWith: "true when the first value starts with the second.",
  endsWith: "true when the first value ends with the second.",
  year: "the year of a date: year(created_at)=2026.",
  month: "the month of a date, 1..12.",
  day: "the day of the month, 1..31.",
  hour: "the hour of the day, 0..23.",
  minute: "the minute of the hour, 0..59.",
  second: "the second of the minute, 0..59.",
  weekday: "the day of the week, Sunday=0..Saturday=6.",
  isBusinessDay: "true Monday through Friday.",
  addDays: "a date moved by whole calendar days: addDays(created_at, 7).",
  addBusinessDays: "adds days while skipping weekends.",
  now: "the current instant; now()-7d is a week ago.",
  today: "midnight at the start of today.",
  daysAgo: "an instant N days before now: daysAgo(30).",
  abs: "absolute value, keeping int or float kind.",
  ceil: "rounds up to the nearest integer; floor() rounds down.",
  floor: "rounds down to the nearest integer.",
  round: "rounds to N decimal places, half away from zero.",
  sqrt: "square root; no value for a negative input.",
  pow: "pow(base, exponent).",
  min: "the smallest of its arguments, or of a list.",
  max: "the largest of its arguments, or of a list.",
  count: "how many elements a list has: count(tags)>=2.",
  sum: "the numeric total of a list; promotes to float on overflow.",
  avg: "the numeric mean of a list.",
  first: "the first element of a list; last() takes the last.",
  last: "the last element of a list.",
  int: 'parses a value to a whole number: int("42").',
  float: "parses a value to a decimal number.",
  string: "renders a value as text.",
  coalesce: "the first argument that has a value: coalesce(nickname, name).",
  if: "if(condition, then, else) picks a value.",
};
var OP_DOC: Record<string, string> = {
  "=": "equals; case-insensitive on text, and a pattern match when the value has a * wildcard.",
  "!=": "is not equal.",
  ">": "is more than (numbers, dates, durations).",
  ">=": "is at least.",
  "<": "is less than.",
  "<=": "is at most.",
  "!>": "is not more than; unlike <=, it is true when the field is missing.",
  "!>=": "is not at least; true when the field is missing.",
  "!<": "is not less than; true when the field is missing.",
  "!<=": "is not at most; true when the field is missing.",
  "..": "a range, both ends inclusive: price:10..50.",
  ":": "qualifies a field with a range: created_at:daysAgo(90)..now().",
  "+": "plus; also date + duration.",
  "-": "minus; also date - duration.",
  "*": "times in arithmetic; inside a value it is the wildcard: name=check*.",
  "/": "divided by; division by zero has no value.",
  "%": "modulo.",
};
var KW_DOC: Record<string, string> = {
  AND: "both sides must hold; writing two conditions side by side means AND too.",
  OR: "either side may hold.",
  NOT: "inverts the condition after it.",
  IN: "is one of the listed values: status IN (ready, pending).",
};

export function tokenAt(q: string, i: number): { t: string; d: string } | null {
  if (i >= q.length) return null;
  if (/[A-Za-z_]/.test(q[i])) {
    var a = i;
    while (a > 0 && /[A-Za-z0-9_]/.test(q[a - 1])) a--;
    var b = i;
    while (b < q.length && /[A-Za-z0-9_]/.test(q[b])) b++;
    var w = q.slice(a, b),
      up = w.toUpperCase();
    if (q[b] === "(" && FN_DOC[w]) return { t: w + "(…)", d: FN_DOC[w] };
    if (KW_DOC[up]) return { t: up, d: KW_DOC[up] };
    return null;
  }
  if ("=!<>:.+-*/%".indexOf(q[i]) >= 0) {
    var a2 = i;
    while (a2 > 0 && "=!<>:.+-*/%".indexOf(q[a2 - 1]) >= 0) a2--;
    var b2 = i;
    while (b2 < q.length && "=!<>:.+-*/%".indexOf(q[b2]) >= 0) b2++;
    var run = q.slice(a2, b2);
    // longest documented operator inside the run that covers the cursor
    var best: string | null = null;
    for (var k in OP_DOC) {
      var at = run.indexOf(k);
      while (at >= 0) {
        if (a2 + at <= i && i < a2 + at + k.length && (!best || k.length > best.length)) best = k;
        at = run.indexOf(k, at + 1);
      }
    }
    if (best) return { t: best, d: OP_DOC[best] };
  }
  return null;
}
