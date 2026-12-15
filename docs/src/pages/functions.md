---
layout: "../layouts/Doc.astro"
title: Functions
nav_order: 5
parent: Language
---

# Functions

Every built-in function: what it takes, what it gives, and the edges worth
knowing. For where a call can stand — wrapping the field, on the value side,
alone as a predicate — see [Syntax](../syntax/#functions).

Each signature names the kinds the engine checks a call against. An argument
of a kind the function never reads, or a result compared with a field it
cannot fit, is a compile error with a position and a hint — not a comparison
that is silently false. `any` takes every kind; `text|list` takes either. A
parameter marked `?` may be omitted; `...` takes any number of arguments.

A function given a missing field (nil) resolves to **no value**, which makes
the surrounding comparison false and a [value expression](../conditions-and-values/)
fail with `ErrNoValue`. The rows below say when a function resolves to no
value for other reasons too.

## Text

| Function | Gives | What it does |
|---|---|---|
| `lower(any)` | text | The argument's text form in lower case. `lower(name)=john*` |
| `upper(any)` | text | The text form in upper case. `upper(state)=DRAFT` |
| `trim(any)` | text | The text form without leading and trailing whitespace. `trim(code)=abc` |
| `len(text\|list)` | number | A list's element count; otherwise the number of characters, counted as a person would (`len` of `"café"` is 4). `len(name)>5` |
| `contains(text\|list, any)` | boolean | For a list, whether any element equals the second argument; otherwise a substring test on the text form. Case-insensitive either way; the needle is a plain value, not a pattern. `contains(tags, "urgent")` |
| `startsWith(any, any)` | boolean | Whether the first argument's text form starts with the second's, case-insensitively. `startsWith(name, "Jo")` |
| `endsWith(any, any)` | boolean | The same test at the end. `endsWith(email, "@example.com")` |

## Dates

A date argument is a date: a date field, a date literal, or a call that gives
one. The clock is the machine evaluating the query. A day count beyond
±4,000,000 — some ten thousand years — resolves to no value.

**`date` and `datetime` are not the same field.** A field declared `date`
holds a calendar day, and a comparison reads it as one however the record
stores it — as `"2026-09-28"`, or as the UTC midnight a `DATE` column usually
decodes to. A field declared `datetime` holds an instant and is compared as
one. The distinction decides what `due = today()` answers for a record west
of UTC, so declare the field as what the column really is. Typing a Go struct
with `eval.FieldsFromStruct` gives a `time.Time` field `datetime`, since a
`time.Time` is an instant; a host whose column is a `DATE` says `date` in its
own field config.

| Function | Gives | What it does |
|---|---|---|
| `now()` | date | The current instant. `created_at>=now()-7d` |
| `today()` | date | Today, as a whole day, in the local time of the process. Comparing with it reads the day, not the midnight that opens it: `created_at=today()` is anything created today, and `created_at>today()` is anything after today ends. A date written out names no zone and is a UTC day, so the two agree only where the process runs in UTC. `created_at>=today()` |
| `daysAgo(number)` | date | The instant this many calendar days before now (negative counts forward). It carries the current clock time, so it is an instant and not a day: `daysAgo(7)` is this moment a week ago. `created_at>=daysAgo(30)` |
| `year(date)` | number | The year. `year(created_at)=2026` |
| `month(date)` | number | The month, 1 to 12. `month(created_at)=3` |
| `day(date)` | number | The day of the month. `day(created_at)=15` |
| `hour(date)` | number | The hour of day, 0 to 23, in the date's own time zone. `hour(created_at)>=9` |
| `minute(date)` | number | The minute, 0 to 59. `minute(created_at)=0` |
| `second(date)` | number | The second, 0 to 59. `second(created_at)=0` |
| `weekday(date)` | number | The day of the week, Sunday=0 through Saturday=6 — Go's and cron's numbering. `weekday(now())<=5` |
| `isBusinessDay(date, list?)` | boolean | Whether the date falls on a weekday (Monday–Friday) that is not in the holiday list. Holidays are calendar- and locale-specific, so the caller supplies them; each is matched by its calendar day, ignoring the time. `isBusinessDay(due)` |
| `addDays(date, number)` | date | The date this many calendar days later (negative for earlier). Calendar arithmetic is month-length and DST aware, which adding a duration is not — so `addDays(today(), -1)` is the day before, while `today()-1d` is an instant 24 hours back and lands on the wrong day across a clock change. A whole day shifted stays a whole day. `addDays(created_at, 7)<now()` |
| `addBusinessDays(date, number, list?)` | date | The same walk skipping weekends and the supplied holidays; with a count of 0 the date is returned unchanged even when it is not a business day. `due<=addBusinessDays(now(), 3)` |

A date component (`year` … `weekday`) reads the components in the date's own
time zone: a record holding `2026-01-01T02:00:00+03:00` has `hour` 2, not the
UTC 23. A date given as text must parse as a [date literal](../syntax/#values);
anything else resolves to no value.

## Numbers

A number parameter takes a number; text that happens to look like one is not
read (use `int()` or `float()` to coerce).

| Function | Gives | What it does |
|---|---|---|
| `abs(number)` | number | The absolute value, keeping the kind: an integer stays an integer. `abs(balance)>=100` |
| `ceil(number)` | number | The smallest whole value not below the argument, as a decimal. `ceil(rate)=3` |
| `floor(number)` | number | The largest whole value not above it. `floor(rate)=2` |
| `round(number, number?)` | number | The nearest value, half away from zero; the second argument is the number of decimal places, negative for tens and hundreds. `round(price, 2)=9.99` |
| `sqrt(number)` | number | The square root. A negative argument has no real root and resolves to no value. `sqrt(area)>10` |
| `pow(number, number)` | number | The first argument raised to the second. A result that is not a finite number resolves to no value. `pow(side, 2)=area` |
| `min(number\|list...)` | number | The smallest argument, or the smallest element when the one argument is a list. Integers stay exact beyond 2^53. `min(a, b, c)>0` |
| `max(number\|list...)` | number | The largest, with the same rules. `max(scores)>=90` |

## Lists

Aggregations produce a value from a list field. A scalar argument counts as a
one-element collection where that has a meaning.

| Function | Gives | What it does |
|---|---|---|
| `count(any)` | number | A list's element count; nil is 0 and any scalar is 1. For text length use `len`. `count(tags)>=2` |
| `sum(number\|list)` | number | The numeric total. An empty list sums to 0. The total stays an integer while every element is one and it fits; otherwise it is a decimal. `sum(amounts)>1000` |
| `avg(number\|list)` | number | The arithmetic mean, as a decimal. The mean of an empty list is undefined and resolves to no value. `avg(scores)>=4.5` |
| `first(list)` | — | The first element, whatever its kind; no value when the list is empty. Distinct from the `@first` selector, which only tests that an element exists. `first(tags)="urgent"` |
| `last(list)` | — | The last element, with the same rules. `last(events)="closed"` |

## Coercions

Evaluation-time coercions, not static casts: they convert whatever the record
holds, at match time.

| Function | Gives | What it does |
|---|---|---|
| `int(any)` | number | The argument as a whole number. Decimals truncate toward zero, text parses (`"42"`, falling back to a decimal parse), `true` is 1. Unparseable text resolves to no value. `int(code)=42` |
| `float(any)` | number | The argument as a decimal, with the same parsing. `float(rate)>0.5` |
| `string(any)` | text | The argument's text form: dates as RFC 3339, durations as Go writes them (`90m0s`), nil as the empty string. `string(total)=50*` |

## Logic

| Function | Gives | What it does |
|---|---|---|
| `coalesce(any...)` | — | The first argument that is neither nil nor empty text, like SQL's COALESCE. No value when every argument is. `coalesce(nickname, name)="Jo"` |
| `if(boolean\|text, any, any?)` | — | The second argument when the first is true (`true` as a boolean or as text), the third otherwise. Without a third argument a false condition resolves to no value. `if(paid, total, 0)>0` |

What `first`, `last`, `coalesce` and `if` give depends on the record, so
their result kind is unsaid and the comparison is resolved at match time.

## Mistakes the engine catches

A call that can only misbehave is a compile error, with a hint where the
intent is guessable:

```
created_at=month(12)      month() takes a date: did you mean month(created_at)=12?
month(name)=12            a text field where a date belongs
addDays(created_at, 7d)   a duration where a number of days belongs
created_at=len(name)      a number compared with a date field
len(created_at)>3         len() reads text or a list, not a date
lower(a, b)=x             wrong number of arguments
lenght(name)>3            unknown function (did you mean "len"?)
```

A host registering its own functions gets the same checking by declaring a
signature, and keeps today's unchecked behavior by not declaring one. See
[Go](../go/) for registering functions and restricting the allowed set.
