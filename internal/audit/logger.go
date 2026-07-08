// Package audit records every memory operation — allowed or denied — to the
// append-only audit_log table. Auditing is mandatory: no memory operation may
// complete without a corresponding audit entry.
package audit

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Result is the policy decision recorded for an operation.
type Result string

const (
	ResultAllowed Result = "allowed"
	ResultDenied  Result = "denied"
)

// Entry is a single audit record. MemoryID may be empty (e.g. denied writes or
// reads that found nothing).
type Entry struct {
	AgentID      string
	AgentName    string
	Action       string
	Namespace    string
	EntityKey    string
	MemoryID     string
	PolicyResult Result
	// Detail is optional structured context stored as JSONB.
	Detail map[string]any
}

// Logger writes audit entries to Postgres.
type Logger struct {
	pool *pgxpool.Pool
}

// New returns a Logger backed by the given pool.
func New(pool *pgxpool.Pool) *Logger {
	return &Logger{pool: pool}
}

// Log appends an audit entry. audit_log is append-only; entries are never
// updated or deleted.
func (l *Logger) Log(ctx context.Context, e Entry) error {
	const q = `
		INSERT INTO audit_log
			(agent_id, agent_name, action, namespace, entity_key, memory_id, policy_result, detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	_, err := l.pool.Exec(ctx, q,
		e.AgentID,
		e.AgentName,
		e.Action,
		e.Namespace,
		nullIfEmpty(e.EntityKey),
		nullIfEmpty(e.MemoryID),
		e.PolicyResult,
		e.Detail,
	)
	if err != nil {
		return fmt.Errorf("write audit entry: %w", err)
	}
	return nil
}

// nullIfEmpty maps an empty string to nil so nullable columns store NULL
// instead of an empty string.
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Record is a stored audit entry as returned by Query, including the fields
// assigned by the database (id, timestamp).
type Record struct {
	ID           int64
	At           time.Time
	AgentID      string
	AgentName    string
	Action       string
	Namespace    string
	EntityKey    string
	MemoryID     string
	PolicyResult Result
}

// Filter narrows Query results. Zero-value fields are not filtered on.
type Filter struct {
	Entity    string
	Namespace string
	Agent     string
	// Limit caps the number of returned rows; Query defaults it to 100 when <= 0.
	Limit int
}

// defaultQueryLimit bounds Query when Filter.Limit is unset.
const defaultQueryLimit = 100

// Query returns audit entries matching filter, most recent first.
func (l *Logger) Query(ctx context.Context, filter Filter) ([]Record, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}

	var (
		conds []string
		args  []any
	)
	arg := func(v string) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.Entity != "" {
		conds = append(conds, "entity_key = "+arg(filter.Entity))
	}
	if filter.Namespace != "" {
		conds = append(conds, "namespace = "+arg(filter.Namespace))
	}
	if filter.Agent != "" {
		conds = append(conds, "agent_name = "+arg(filter.Agent))
	}

	q := `SELECT id, at, agent_id, agent_name, action, namespace,
	             coalesce(entity_key, ''), coalesce(memory_id::text, ''), policy_result
	      FROM audit_log`
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += fmt.Sprintf(" ORDER BY id DESC LIMIT $%d", len(args)+1)
	args = append(args, limit)

	rows, err := l.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query audit log: %w", err)
	}
	defer rows.Close()

	var records []Record
	for rows.Next() {
		var r Record
		if err := rows.Scan(&r.ID, &r.At, &r.AgentID, &r.AgentName, &r.Action,
			&r.Namespace, &r.EntityKey, &r.MemoryID, &r.PolicyResult); err != nil {
			return nil, fmt.Errorf("scan audit row: %w", err)
		}
		records = append(records, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit rows: %w", err)
	}
	return records, nil
}
