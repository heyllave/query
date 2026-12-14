# query CLI

A command line for the query language: `explain` shows how a query is read,
and `filter`, `eval` and `map` run one over JSON records from a pipe.

## Install

```bash
go install github.com/heyllave/query/cmd/sift@latest
```

Or run directly:

```bash
go run ./cmd/sift explain "<expression>"
```

## Commands

### `explain`

Parse a query expression and display its AST.

```bash
sift explain "<expression>" [flags]
```

#### Flags

| Flag | Description |
|------|-------------|
| `--json` | Emit AST as JSON (for piping / programmatic use) |
| `--tokens` | Print lexer tokens instead of AST (for lexer debugging) |
| `--schema <path>` | Validate against a JSON schema file |
| `--positions` | Include source position spans `[offset:length]` on each node |

## Examples

### Tree view (default)

```bash
$ sift explain "status=active AND priority>3"
AndExpr
├── QualifierExpr (=)
│   ├── Field: status
│   └── Value: active (string)
└── QualifierExpr (>)
    ├── Field: priority
    └── Value: 3 (integer)
```

### Nested groups and NOT

```bash
$ sift explain "(state=draft OR state=issued) AND NOT cancelled"
AndExpr
├── GroupExpr
│   └── OrExpr
│       ├── QualifierExpr (=)
│       │   ├── Field: state
│       │   └── Value: draft (string)
│       └── QualifierExpr (=)
│           ├── Field: state
│           └── Value: issued (string)
└── NotExpr
    └── PresenceExpr
        └── Field: cancelled
```

### Selectors

```bash
$ sift explain "items@first"
SelectorExpr (@first)
└── PresenceExpr
    └── Field: items
```

### Range expressions

```bash
$ sift explain "price:10..50"
QualifierExpr (..)
├── Field: price
├── Value: 10 (integer)
└── EndValue: 50 (integer)
```

### JSON output

```bash
$ sift explain --json "status=active AND priority>3"
{
  "type": "BinaryExpr",
  "op": "AND",
  "children": [
    {
      "type": "QualifierExpr",
      "op": "=",
      "field": "status",
      "value": "active",
      "value_type": "string"
    },
    {
      "type": "QualifierExpr",
      "op": ">",
      "field": "priority",
      "value": "3",
      "value_type": "integer"
    }
  ]
}
```

### Token stream

```bash
$ sift explain --tokens "status=active"
IDENT      status
=          =
STRING     active
EOF
```

### With positions

```bash
$ sift explain --positions "status=active"
QualifierExpr (=) [0:6]
├── Field: status [0:6]
└── Value: active (string) [0:6]
```

### Schema validation

Create a schema file (`schema.json`):

```json
{
  "fields": [
    {
      "name": "status",
      "type": "text",
      "allowed_ops": ["=", "!=", "*"],
      "searchable": true
    },
    {
      "name": "priority",
      "type": "integer",
      "allowed_ops": ["=", "!=", ">", ">=", "<", "<="]
    }
  ]
}
```

```bash
# Valid query — prints tree
$ sift explain --schema schema.json "status=active"

# Invalid field — prints validation error
$ sift explain --schema schema.json "unknown=value"
```

### Error output

Parse errors include source-position pointers:

```bash
$ sift explain "status="
error: expected value, got end of query
  status=
         ^

$ sift explain "AND foo"
error: expected field name, got AND("AND")
  AND foo
  ^
```

### `filter`, `eval`, `map`

Read JSON records from stdin, one object per line or one array of objects,
and write one result per record in the same shape.

```bash
$ sift filter 'state=draft AND total>50000' < events.jsonl
{"id":1,"state":"draft","total":60000}

$ sift eval '[total]*1.1' < events.jsonl
66000

$ sift eval -r '[name]' < events.jsonl
Joan

$ sift map 'id, total=[total]*1.1, team=[labels.team]' < events.jsonl
{"id":1,"total":66000,"team":"payments"}
```

| Flag | Commands | Description |
|------|----------|-------------|
| `--schema <path>` | all | Validate against a field list instead of typing fields from the records |
| `--pretty` | all | Indent the output |
| `--raw`, `-r` | `eval` | Write strings without quotes, like `jq -r` |

Without `--schema`, fields are typed from the records: numbers are decimal,
booleans boolean, strings that read as dates datetime, objects nested, the rest
text. A `map` entry is `name=<value expression>`, or a bare field path that
stands for itself; keys keep the projection's order and a missing value is
`null`. See the [command line page](https://heyllave.github.io/query/cli/) for
the comparison with `jq` and `yq`.
