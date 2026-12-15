// What the playground starts with: the field set, the records they are
// matched against, and the gallery of example queries.
//
// Record timestamps are written relative to the moment the page loads, so the
// time examples always select a real subset instead of aging into "matches
// nothing". Every gallery query is checked against these records by
// scripts/verify-examples, so an example that matches nothing fails the build.

/**
 * Any value that can appear in the record file. It is whatever the person
 * typed, so it is genuinely dynamic — but dynamic means `unknown`, not
 * `any`: every read has to narrow before it can use what it found.
 */
export type JsonValue =
  string | number | boolean | null | JsonValue[] | { [key: string]: JsonValue };

/** One record as typed into the record file. */
export type UserRecord = { [field: string]: JsonValue };

export interface OrderLine {
  status: string;
  amount: number;
}
export interface PlaygroundRecord {
  name: string;
  status: string;
  replicas: number;
  created_at: string;
  labels: Record<string, string>;
  nickname?: string;
  orders?: OrderLine[];
  ttl?: string;
  "owner team"?: string;
}

export const GALLERY: [string, string[]][] = [
  [
    "basics",
    [
      "status=ready",
      "replicas>=2 AND status!=failed",
      "status IN (ready, pending)",
      "NOT (replicas<2 OR status=failed)",
      "status NOT IN (failed, pending)",
      "nickname",
    ],
  ],
  [
    "text",
    [
      "name=check*",
      "lower(name)=checkout*",
      "labels.team=payments",
      "labels.example.com/owner=jane",
      '["owner team"]=payments',
      "name!=check*",
    ],
  ],
  [
    "time",
    [
      "created_at>=now()-30d",
      "created_at:daysAgo(90)..daysAgo(30)",
      "created_at>=now()-7d",
      "ttl>12h",
    ],
  ],
  [
    "functions",
    [
      "len(name)>12",
      "coalesce(nickname, name)=pdfs",
      'contains(name, "check")',
      "upper(status)=READY",
    ],
  ],
  [
    "numbers",
    [
      "replicas:2..5",
      "replicas!>5",
      "replicas>=(1+1)*2",
      "created_at>=now()-60d AND replicas>=[replicas]-1",
    ],
  ],
  [
    "lists",
    [
      "orders@(status=shipped)",
      "orders@(amount>100)",
      "orders@all(amount>0)",
      "orders@none(status=cancelled)",
      "orders@first",
    ],
  ],
  ["eval", ["(1+2)*3", "now()-7d", "[replicas]*2", "coalesce(nickname, name)"]],
];
export const FIELDS: string[] = [
  '{"name": "name", "type": "text"}',
  '{"name": "nickname", "type": "text"}',
  '{"name": "status", "type": "text", "values": ["ready", "pending", "failed"]}',
  '{"name": "replicas", "type": "integer"}',
  '{"name": "created_at", "type": "datetime"}',
  '{"name": "labels", "type": "text", "nested": true}',
  '{"name": "orders", "type": "list", "elements": [{"name": "status", "type": "text", "values": ["pending", "shipped", "cancelled"]}, {"name": "amount", "type": "decimal"}]}',
  '{"name": "ttl", "type": "duration"}',
  '{"name": "owner team", "type": "text"}',
];
// Record timestamps are written relative to the moment the page loads, so
// the time examples (now()-30d, daysAgo(90)..daysAgo(30)) always select a
// real subset instead of aging into "matches nothing". Offsets avoid the
// examples' own bounds (7, 30, 60, 90 days) so a record never sits on one.
function ago(days: number): string {
  return new Date(Date.now() - days * 86400000).toISOString().replace(/\.\d+Z$/, "Z");
}
export const RECORDS: PlaygroundRecord[] = [
  {
    name: "checkout-preview",
    orders: [
      { status: "shipped", amount: 120.5 },
      { status: "pending", amount: 49 },
    ],
    ttl: "36h",
    "owner team": "payments",
    status: "ready",
    replicas: 3,
    created_at: ago(3),
    labels: { team: "payments", "example.com/owner": "jane" },
  },
  {
    name: "checkout-api",
    orders: [
      { status: "shipped", amount: 900 },
      { status: "shipped", amount: 15 },
    ],
    ttl: "720h",
    "owner team": "payments",
    status: "ready",
    replicas: 4,
    created_at: ago(40),
    labels: { team: "payments" },
  },
  {
    name: "billing-worker",
    orders: [],
    ttl: "1h",
    "owner team": "payments",
    status: "pending",
    replicas: 1,
    created_at: ago(12),
    labels: { team: "payments" },
  },
  {
    name: "search-indexer",
    orders: [{ status: "pending", amount: 75 }],
    ttl: "48h",
    "owner team": "search",
    status: "ready",
    replicas: 2,
    created_at: ago(70),
    labels: { team: "search" },
  },
  {
    name: "search-api",
    orders: [
      { status: "cancelled", amount: 10 },
      { status: "shipped", amount: 210 },
    ],
    "owner team": "search",
    status: "failed",
    replicas: 2,
    created_at: ago(130),
    labels: { team: "search" },
  },
  {
    name: "cart-service",
    orders: [
      { status: "shipped", amount: 55 },
      { status: "shipped", amount: 340 },
      { status: "pending", amount: 5 },
    ],
    ttl: "2h",
    "owner team": "checkout",
    status: "ready",
    replicas: 5,
    created_at: ago(200),
    labels: { team: "checkout" },
  },
  {
    name: "cart-preview",
    ttl: "30m",
    "owner team": "checkout",
    status: "pending",
    replicas: 0,
    created_at: ago(2),
    labels: { team: "checkout" },
  },
  {
    name: "auth-gateway",
    ttl: "168h",
    "owner team": "infra",
    status: "ready",
    replicas: 6,
    created_at: ago(55),
    labels: { team: "infra" },
  },
  {
    name: "auth-tokens",
    orders: [{ status: "pending", amount: 130 }],
    "owner team": "infra",
    status: "ready",
    replicas: 2,
    created_at: ago(25),
    labels: { team: "infra" },
  },
  {
    name: "email-sender",
    "owner team": "infra",
    status: "failed",
    replicas: 1,
    created_at: ago(150),
    labels: { team: "infra" },
  },
  {
    name: "invoice-pdf",
    orders: [{ status: "shipped", amount: 77 }],
    ttl: "12h30m",
    "owner team": "payments",
    status: "ready",
    replicas: 2,
    nickname: "pdfs",
    created_at: ago(8),
    labels: { team: "payments" },
  },
  {
    name: "ledger-sync",
    "owner team": "payments",
    status: "pending",
    replicas: 3,
    created_at: ago(5),
    labels: { team: "payments" },
  },
  {
    name: "catalog-api",
    ttl: "24h",
    "owner team": "search",
    status: "ready",
    replicas: 3,
    created_at: ago(95),
    labels: { team: "search" },
  },
  {
    name: "image-resizer",
    "owner team": "infra",
    status: "ready",
    replicas: 1,
    created_at: ago(240),
    labels: { team: "infra" },
  },
  {
    name: "webhook-relay",
    orders: [{ status: "cancelled", amount: 25 }],
    "owner team": "checkout",
    status: "failed",
    replicas: 0,
    created_at: ago(33),
    labels: { team: "checkout" },
  },
  {
    name: "rate-limiter",
    ttl: "15m",
    "owner team": "infra",
    status: "ready",
    replicas: 4,
    created_at: ago(18),
    labels: { team: "infra" },
  },
];
