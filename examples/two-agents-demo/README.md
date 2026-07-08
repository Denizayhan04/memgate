# Two-agents demo

Shows the Memgate policy gate, conflict resolution, and search end to end with
two fake agents.

## What it demonstrates

- **Access control** — `support-bot` may not write `billing` → DENIED.
- **Conflict `versioned`** (customer-data) — overwriting an entity supersedes
  the old record; the next read returns the new value.
- **Conflict `require-review`** (billing) — a second write to an existing entity
  is parked as `pending_review`; reads still return the approved value.
- **Semantic search** — `memory_search` ranks a namespace's active records.

Grants and per-namespace strategies come from
[`config/policies.example.yaml`](../../config/policies.example.yaml). Every
attempt — allowed or denied — lands in `audit_log`.

## Run

From the repository root:

```bash
./examples/two-agents-demo/run.sh
```

This brings up Postgres + Memgate, creates the two agents, and runs the scenario.

Expected output (captured from an actual run):

```
=== Memgate two-agents demo ===

-- access control --
  [ok      ] support-bot writes customer-data want=ALLOWED got=ALLOWED :: stored memory f8bd6711-...
  [ok      ] support-bot writes another entity want=ALLOWED got=ALLOWED :: stored memory 6e8df432-...
  [ok      ] finance-bot reads customer-data  want=ALLOWED got=ALLOWED :: Acme prefers email for contact
  [ok      ] support-bot writes billing (unauthorized) want=DENIED got=DENIED :: access denied: role support may not write in namespace billing

-- conflict: versioned (customer-data) --
  [ok      ] support-bot updates customer:acme want=ALLOWED got=ALLOWED :: stored memory bc4ddc92-...
  [ok      ] finance-bot re-reads customer:acme want=ALLOWED got=ALLOWED :: Acme now prefers Slack over email

-- conflict: require-review (billing) --
  [ok      ] finance-bot writes billing (first) want=ALLOWED got=ALLOWED :: stored memory bce8fcf4-...
  [ok      ] finance-bot updates billing (needs review) want=ALLOWED got=ALLOWED :: queued memory 3dcbe559-... for review (pending_review)
  [ok      ] finance-bot reads billing (approved value) want=ALLOWED got=ALLOWED :: Invoice #42 outstanding

-- semantic search (customer-data) --
  [ok      ] finance-bot searches for email contact want=ALLOWED got=ALLOWED :: 2 match(es) in customer-data:
  [0.129] customer:acme: Acme now prefers Slack over email
  [0.120] customer:globex: Globex only wants phone calls, no email

Done. Check the audit trail:
  docker compose exec memgate memgate audit --entity customer:acme

>> Audit trail (memgate audit):
ID  AT                    AGENT        ACTION  NAMESPACE      ENTITY_KEY       RESULT
10  2026-07-08T15:27:20Z  finance-bot  search  customer-data                   allowed
9   2026-07-08T15:27:20Z  finance-bot  read    billing        customer:acme    allowed
8   2026-07-08T15:27:20Z  finance-bot  write   billing        customer:acme    allowed
...
4   2026-07-08T15:27:20Z  support-bot  write   billing        customer:acme    denied
...
```

> The offline embedder is lexical, so similarity scores are low; set
> `MEMGATE_OPENAI_API_KEY` for semantically meaningful ranking.

## Inspect the audit trail

```bash
docker compose exec memgate memgate audit --entity customer:acme
docker compose exec memgate memgate audit --namespace billing
```

`run.sh` prints the full trail (`memgate audit --limit 20`) at the end.

## Reloading policy without a restart

`config/policies.example.yaml` can be edited and reloaded into the running
broker with no downtime:

```bash
docker compose exec memgate memgate reload
```

This sends `SIGHUP` to the running server, which re-reads the policy file and
swaps it in atomically. Existing connections are unaffected.
