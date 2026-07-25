package memory

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is returned when no active memory exists for an entity.
var ErrNotFound = errors.New("memory not found")

// Agent is an authenticated caller.
type Agent struct {
	ID   string
	Name string
	Role string
}

// Postgres is the Week 1 Store implementation. It also carries Memgate's
// control-plane operations (agent identity), which are not part of the
// backend-agnostic Store interface.
type Postgres struct {
	pool *pgxpool.Pool
}

// compile-time check that Postgres implements Store.
var _ Store = (*Postgres)(nil)

// NewPostgres connects to Postgres using the given connection string.
func NewPostgres(ctx context.Context, dsn string) (*Postgres, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &Postgres{pool: pool}, nil
}

// NewPostgresLazy builds a connection pool without an eager ping, so the
// caller can keep running (e.g. to answer MCP tool discovery / introspection)
// even if Postgres isn't reachable yet. pgxpool establishes connections
// on demand, so this call itself cannot fail due to the DB being down —
// only a malformed dsn returns an error. Queries against the returned Store
// will fail until the database becomes reachable.
func NewPostgresLazy(dsn string) (*Postgres, error) {
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		return nil, fmt.Errorf("configure postgres pool: %w", err)
	}
	return &Postgres{pool: pool}, nil
}

// Pool exposes the underlying connection pool for control-plane packages
// (e.g. audit) that share the same database.
func (p *Postgres) Pool() *pgxpool.Pool { return p.pool }

// Close releases the connection pool.
func (p *Postgres) Close() { p.pool.Close() }

// Read returns the active memory for an entity, or ErrNotFound.
func (p *Postgres) Read(ctx context.Context, namespace, entityKey string) (*Memory, error) {
	const q = `
		SELECT id, namespace, entity_key, content, written_by, status, created_at
		FROM memories
		WHERE namespace = $1 AND entity_key = $2 AND status = 'active'`
	row := p.pool.QueryRow(ctx, q, namespace, entityKey)
	m, err := scanMemory(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read memory: %w", err)
	}
	return m, nil
}

// CreateAgent inserts a new agent and returns it. keyHash is the SHA-256 hash
// of the agent's API key; the plaintext key is never stored.
func (p *Postgres) CreateAgent(ctx context.Context, name, role, keyHash string) (*Agent, error) {
	const q = `
		INSERT INTO agents (name, role, api_key_hash)
		VALUES ($1, $2, $3)
		RETURNING id, name, role`
	var a Agent
	err := p.pool.QueryRow(ctx, q, name, role, keyHash).Scan(&a.ID, &a.Name, &a.Role)
	if err != nil {
		return nil, fmt.Errorf("create agent: %w", err)
	}
	return &a, nil
}

// AgentByKeyHash looks up an active (not disabled) agent by API key hash.
// It returns ErrNotFound when no matching, enabled agent exists.
func (p *Postgres) AgentByKeyHash(ctx context.Context, keyHash string) (*Agent, error) {
	const q = `
		SELECT id, name, role
		FROM agents
		WHERE api_key_hash = $1 AND disabled_at IS NULL`
	var a Agent
	err := p.pool.QueryRow(ctx, q, keyHash).Scan(&a.ID, &a.Name, &a.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup agent: %w", err)
	}
	return &a, nil
}

// Search returns the active memories in a namespace ranked by cosine similarity
// to queryEmbedding, nearest first. Records without an embedding are excluded.
func (p *Postgres) Search(ctx context.Context, namespace string, queryEmbedding []float32, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	}
	const q = `
		SELECT id, namespace, entity_key, content, written_by, status, created_at,
		       embedding <=> $2::vector AS distance
		FROM memories
		WHERE namespace = $1 AND status = 'active' AND embedding IS NOT NULL
		ORDER BY distance
		LIMIT $3`
	rows, err := p.pool.Query(ctx, q, namespace, encodeVector(queryEmbedding), limit)
	if err != nil {
		return nil, fmt.Errorf("search memories: %w", err)
	}
	defer rows.Close()

	var results []SearchResult
	for rows.Next() {
		var r SearchResult
		m := &r.Memory
		if err := rows.Scan(&m.ID, &m.Namespace, &m.EntityKey, &m.Content, &m.WrittenBy, &m.Status, &m.CreatedAt, &r.Distance); err != nil {
			return nil, fmt.Errorf("scan search row: %w", err)
		}
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("search rows: %w", err)
	}
	return results, nil
}

// scanMemory reads a Memory from a row selecting the standard column order.
func scanMemory(row pgx.Row) (*Memory, error) {
	var m Memory
	if err := row.Scan(&m.ID, &m.Namespace, &m.EntityKey, &m.Content, &m.WrittenBy, &m.Status, &m.CreatedAt); err != nil {
		return nil, err
	}
	return &m, nil
}

// encodeVector formats a float slice as a pgvector text literal, e.g.
// "[0.1,0.2,0.3]". An empty slice yields "[]".
func encodeVector(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(f), 'f', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}
