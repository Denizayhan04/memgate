package memory

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Write inserts a new memory, resolving conflicts with any existing active
// record for the same (namespace, entity_key) according to params.Strategy:
//
//   - no existing active record: the new record is inserted as active.
//   - last-write-wins / versioned: the old record is superseded and the new one
//     becomes active. (Both keep the old row; "versioned" documents the intent
//     to query history — the mechanics are identical in this scope.)
//   - require-review: the new record is parked as pending_review and the
//     existing active record is left untouched.
//
// The whole operation runs in one transaction so the single-active-per-entity
// invariant is never violated.
func (p *Postgres) Write(ctx context.Context, params WriteParams) (*Memory, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin write tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	existingID, err := activeMemoryID(ctx, tx, params.Namespace, params.EntityKey)
	if err != nil {
		return nil, err
	}

	var result *Memory
	switch {
	case existingID == "":
		result, err = insertMemory(ctx, tx, params, StatusActive)
	case params.Strategy == StrategyRequireReview:
		// Old active record stays; the new one waits for review.
		result, err = insertMemory(ctx, tx, params, StatusPendingReview)
	default:
		// last-write-wins and versioned: supersede old, then insert new active.
		if err = supersede(ctx, tx, existingID); err != nil {
			return nil, err
		}
		result, err = insertMemory(ctx, tx, params, StatusActive)
		if err == nil {
			err = setSupersededBy(ctx, tx, existingID, result.ID)
		}
	}
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit write tx: %w", err)
	}
	return result, nil
}

// activeMemoryID returns the id of the active record for an entity, or "" if
// none exists.
func activeMemoryID(ctx context.Context, tx pgx.Tx, namespace, entityKey string) (string, error) {
	const q = `
		SELECT id FROM memories
		WHERE namespace = $1 AND entity_key = $2 AND status = 'active'
		FOR UPDATE`
	var id string
	err := tx.QueryRow(ctx, q, namespace, entityKey).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("lookup active memory: %w", err)
	}
	return id, nil
}

// insertMemory inserts a memory with the given status. A nil embedding is
// stored as NULL.
func insertMemory(ctx context.Context, tx pgx.Tx, params WriteParams, status string) (*Memory, error) {
	const q = `
		INSERT INTO memories (namespace, entity_key, content, embedding, written_by, status)
		VALUES ($1, $2, $3, $4::vector, $5, $6)
		RETURNING id, namespace, entity_key, content, written_by, status, created_at`
	var embedding any
	if params.Embedding != nil {
		embedding = encodeVector(params.Embedding)
	}
	row := tx.QueryRow(ctx, q, params.Namespace, params.EntityKey, params.Content, embedding, params.WrittenBy, status)
	m, err := scanMemory(row)
	if err != nil {
		return nil, fmt.Errorf("insert memory: %w", err)
	}
	return m, nil
}

// supersede marks a record superseded and closes its validity window.
func supersede(ctx context.Context, tx pgx.Tx, id string) error {
	const q = `UPDATE memories SET status = 'superseded', valid_until = now() WHERE id = $1`
	if _, err := tx.Exec(ctx, q, id); err != nil {
		return fmt.Errorf("supersede memory %s: %w", id, err)
	}
	return nil
}

// setSupersededBy links an old record to the new record that replaced it.
func setSupersededBy(ctx context.Context, tx pgx.Tx, oldID, newID string) error {
	const q = `UPDATE memories SET superseded_by = $2 WHERE id = $1`
	if _, err := tx.Exec(ctx, q, oldID, newID); err != nil {
		return fmt.Errorf("link superseded_by: %w", err)
	}
	return nil
}
