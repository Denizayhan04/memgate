-- Memgate initial schema.
-- Week 1 scope: agents, memories (embedding nullable), append-only audit_log.
-- Vector indexes (hnsw) and search live in 002_indexes.sql (Week 2), not here.

CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE agents (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name         TEXT NOT NULL UNIQUE,
    role         TEXT NOT NULL,
    api_key_hash TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    disabled_at  TIMESTAMPTZ
);

-- Lookup by key hash happens on every authenticated request.
CREATE UNIQUE INDEX idx_agents_api_key_hash ON agents (api_key_hash);

CREATE TABLE memories (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    namespace     TEXT NOT NULL,
    entity_key    TEXT NOT NULL,
    content       TEXT NOT NULL,
    embedding     vector(1536),
    written_by    UUID NOT NULL REFERENCES agents(id),
    status        TEXT NOT NULL DEFAULT 'active'
                  CHECK (status IN ('active','superseded','pending_review','rejected')),
    superseded_by UUID REFERENCES memories(id),
    valid_from    TIMESTAMPTZ NOT NULL DEFAULT now(),
    valid_until   TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Guarantee a single active record per entity.
CREATE UNIQUE INDEX idx_memories_active_entity
    ON memories (namespace, entity_key)
    WHERE status = 'active';

CREATE TABLE audit_log (
    id            BIGSERIAL PRIMARY KEY,
    at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    agent_id      UUID NOT NULL,
    agent_name    TEXT NOT NULL,
    action        TEXT NOT NULL
                  CHECK (action IN ('write','read','search','supersede','review')),
    namespace     TEXT NOT NULL,
    entity_key    TEXT,
    memory_id     UUID,
    policy_result TEXT NOT NULL CHECK (policy_result IN ('allowed','denied')),
    detail        JSONB
);

-- Audit is physically append-only.
CREATE RULE audit_no_update AS ON UPDATE TO audit_log DO INSTEAD NOTHING;
CREATE RULE audit_no_delete AS ON DELETE TO audit_log DO INSTEAD NOTHING;

CREATE INDEX idx_audit_agent ON audit_log (agent_id, at DESC);
CREATE INDEX idx_audit_ns    ON audit_log (namespace, at DESC);
