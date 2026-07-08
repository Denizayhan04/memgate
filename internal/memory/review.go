package memory

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ListPending returns all memories awaiting review, oldest first.
func (p *Postgres) ListPending(ctx context.Context) ([]Memory, error) {
	const q = `
		SELECT id, namespace, entity_key, content, written_by, status, created_at
		FROM memories
		WHERE status = 'pending_review'
		ORDER BY created_at`
	rows, err := p.pool.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("list pending: %w", err)
	}
	defer rows.Close()

	var pending []Memory
	for rows.Next() {
		var m Memory
		if err := rows.Scan(&m.ID, &m.Namespace, &m.EntityKey, &m.Content, &m.WrittenBy, &m.Status, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan pending row: %w", err)
		}
		pending = append(pending, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pending rows: %w", err)
	}
	return pending, nil
}

// Approve promotes a pending_review memory to active. Any existing active
// record for the same entity is superseded and linked to the approved one. The
// whole operation runs in one transaction. It returns ErrNotFound if id is not
// a pending_review record.
func (p *Postgres) Approve(ctx context.Context, id string) (*Memory, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin approve tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	var namespace, entityKey string
	err = tx.QueryRow(ctx,
		`SELECT namespace, entity_key FROM memories WHERE id = $1 AND status = 'pending_review' FOR UPDATE`,
		id,
	).Scan(&namespace, &entityKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock pending memory: %w", err)
	}

	// Supersede the current active record (if any) before promoting, so the
	// single-active-per-entity invariant holds throughout.
	existingID, err := activeMemoryID(ctx, tx, namespace, entityKey)
	if err != nil {
		return nil, err
	}
	if existingID != "" {
		if err := supersede(ctx, tx, existingID); err != nil {
			return nil, err
		}
	}

	const promote = `
		UPDATE memories SET status = 'active', valid_from = now()
		WHERE id = $1
		RETURNING id, namespace, entity_key, content, written_by, status, created_at`
	m, err := scanMemory(tx.QueryRow(ctx, promote, id))
	if err != nil {
		return nil, fmt.Errorf("promote memory: %w", err)
	}

	if existingID != "" {
		if err := setSupersededBy(ctx, tx, existingID, id); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit approve tx: %w", err)
	}
	return m, nil
}

// Reject marks a pending_review memory as rejected and returns it. It returns
// ErrNotFound if id is not a pending_review record.
func (p *Postgres) Reject(ctx context.Context, id string) (*Memory, error) {
	const q = `
		UPDATE memories SET status = 'rejected'
		WHERE id = $1 AND status = 'pending_review'
		RETURNING id, namespace, entity_key, content, written_by, status, created_at`
	m, err := scanMemory(p.pool.QueryRow(ctx, q, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reject memory: %w", err)
	}
	return m, nil
}
