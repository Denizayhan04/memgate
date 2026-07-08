-- Week 2 indexes: vector search and temporal history.
-- NULL embeddings (Week 1 rows) are simply excluded from the hnsw index.

CREATE INDEX idx_memories_embedding ON memories
    USING hnsw (embedding vector_cosine_ops)
    WHERE status = 'active';

CREATE INDEX idx_memories_temporal ON memories (namespace, entity_key, valid_from);
