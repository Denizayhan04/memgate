// Package memory persists agent memories. The Store interface is
// backend-agnostic so alternate backends (Mem0, Zep) can be added later; Week 1
// ships a single Postgres implementation. Agent identity and audit are
// Memgate's own control-plane concerns and deliberately live outside this
// interface.
package memory

import (
	"context"
	"time"
)

// Memory statuses.
const (
	StatusActive        = "active"
	StatusSuperseded    = "superseded"
	StatusPendingReview = "pending_review"
	StatusRejected      = "rejected"
)

// Conflict strategies applied when an active record already exists for an
// entity. These mirror the per-namespace strategies declared in policy YAML.
const (
	// StrategyLastWriteWins supersedes the old record with the new one.
	StrategyLastWriteWins = "last-write-wins"
	// StrategyVersioned behaves like last-write-wins but preserves the old
	// record as history (queryable via temporal indexes).
	StrategyVersioned = "versioned"
	// StrategyRequireReview parks the new record as pending_review and leaves
	// the existing active record in place.
	StrategyRequireReview = "require-review"
)

// Memory is a stored memory record.
type Memory struct {
	ID        string
	Namespace string
	EntityKey string
	Content   string
	WrittenBy string
	Status    string
	CreatedAt time.Time
}

// WriteParams describes a memory to write.
type WriteParams struct {
	Namespace string
	EntityKey string
	Content   string
	// Embedding is the content's vector. May be nil (stored as NULL).
	Embedding []float32
	// WrittenBy is the writing agent's UUID.
	WrittenBy string
	// Strategy is the namespace's conflict strategy; it only matters when an
	// active record already exists for the entity.
	Strategy string
}

// SearchResult is a memory returned by Search along with its cosine distance
// to the query (0 = identical, 2 = opposite).
type SearchResult struct {
	Memory   Memory
	Distance float64
}

// Store persists and retrieves memories. The interface is backend-agnostic so
// alternate backends can be added later; Week 2 ships a single Postgres
// implementation.
type Store interface {
	// Write inserts a new memory, applying the conflict strategy when an
	// active record already exists for the entity, and returns the new record.
	Write(ctx context.Context, params WriteParams) (*Memory, error)
	// Read returns the active memory for (namespace, entityKey), or
	// ErrNotFound if none exists.
	Read(ctx context.Context, namespace, entityKey string) (*Memory, error)
	// Search returns the active memories in a namespace ranked by cosine
	// similarity to queryEmbedding, nearest first, capped at limit.
	Search(ctx context.Context, namespace string, queryEmbedding []float32, limit int) ([]SearchResult, error)
}
