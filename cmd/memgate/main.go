// Command memgate is the broker binary: it serves the MCP endpoint, runs
// database migrations, and creates agents.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/jackc/pgx/v5"

	"github.com/denizayhan04/memgate/internal/audit"
	"github.com/denizayhan04/memgate/internal/auth"
	"github.com/denizayhan04/memgate/internal/embedding"
	mcpserver "github.com/denizayhan04/memgate/internal/mcp"
	"github.com/denizayhan04/memgate/internal/memory"
	"github.com/denizayhan04/memgate/internal/policy"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "serve":
		err = runServe(args)
	case "migrate":
		err = runMigrate(args)
	case "agent":
		err = runAgent(args)
	case "review":
		err = runReview(args)
	case "reload":
		err = runReload(args)
	case "audit":
		err = runAudit(args)
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `memgate — access control, conflict, and audit broker for shared agent memory

Usage:
  memgate serve                          Start the MCP (Streamable HTTP) server
  memgate migrate                        Apply SQL migrations
  memgate agent create --name N --role R Create an agent and print its API key
  memgate review list                    List memories awaiting review
  memgate review approve <id>            Approve a pending memory (make it active)
  memgate review reject <id>             Reject a pending memory
  memgate reload                         Tell a running "serve" to reload its policy YAML
  memgate audit [--entity K] [--namespace N] [--agent A] [--limit N]
                                          Show audit log entries, most recent first

Environment:
  MEMGATE_DATABASE_URL   Postgres DSN (required)
  MEMGATE_POLICY_FILE    Policy YAML path (default config/policies.example.yaml)
  MEMGATE_LISTEN_ADDR    Listen address for serve (default :8080)
  MEMGATE_MIGRATIONS_DIR Migrations directory (default migrations)
  MEMGATE_PID_FILE       PID file written by serve, read by reload (default <tmp>/memgate.pid)

Policy reload:
  "serve" reloads config/policies.example.yaml without restarting on SIGHUP, or
  when told to via "memgate reload" (same host/container as the running server,
  e.g. "docker compose exec memgate memgate reload").
`)
}

// databaseURL returns the configured Postgres DSN or an error if unset.
func databaseURL() (string, error) {
	dsn := os.Getenv("MEMGATE_DATABASE_URL")
	if dsn == "" {
		return "", errors.New("MEMGATE_DATABASE_URL is not set")
	}
	return dsn, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// pidFilePath returns the configured PID file location shared between "serve"
// and "reload".
func pidFilePath() string {
	return envOr("MEMGATE_PID_FILE", filepath.Join(os.TempDir(), "memgate.pid"))
}

// runServe starts the MCP HTTP server.
func runServe(_ []string) error {
	ctx := context.Background()

	dsn, err := databaseURL()
	if err != nil {
		return err
	}
	store, err := memory.NewPostgres(ctx, dsn)
	if err != nil {
		// Don't take down the whole server if Postgres isn't reachable yet.
		// The HTTP server still starts and answers MCP tool discovery
		// (tools/list); individual tool calls will surface a connection
		// error once they touch the database.
		fmt.Fprintf(os.Stderr, "warning: postgres not reachable yet, serving in degraded mode: %v\n", err)
		store, err = memory.NewPostgresLazy(dsn)
		if err != nil {
			return err
		}
	}
	defer store.Close()

	policyFile := envOr("MEMGATE_POLICY_FILE", "config/policies.example.yaml")
	cfg, err := policy.Load(policyFile)
	if err != nil {
		return err
	}
	engine := policy.NewEngine(cfg)

	auditLogger := audit.New(store.Pool())
	embedder := embedding.New()

	httpServer := mcpserver.NewHTTPServer(mcpserver.Deps{
		Store:    store,
		Policy:   engine,
		Audit:    auditLogger,
		Embedder: embedder,
	})

	pidFile := pidFilePath()
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not write pid file %q: %v (memgate reload won't find this process)\n", pidFile, err)
	}

	watchPolicyReload(policyFile, engine)

	addr := envOr("MEMGATE_LISTEN_ADDR", ":8080")
	fmt.Printf("memgate serving MCP on %s (policy: %s, embedder: %T, pid: %d)\n", addr, policyFile, embedder, os.Getpid())
	if err := http.ListenAndServe(addr, httpServer); err != nil {
		return fmt.Errorf("http server: %w", err)
	}
	return nil
}

// watchPolicyReload starts a goroutine that reloads policyFile into engine
// whenever the process receives SIGHUP (sent directly, or via "memgate
// reload"). Reload failures are logged and leave the current policy in place.
func watchPolicyReload(policyFile string, engine *policy.Engine) {
	sighup := make(chan os.Signal, 1)
	signal.Notify(sighup, syscall.SIGHUP)
	go func() {
		for range sighup {
			cfg, err := policy.Load(policyFile)
			if err != nil {
				fmt.Fprintf(os.Stderr, "policy reload failed, keeping previous policy: %v\n", err)
				continue
			}
			engine.Replace(cfg)
			fmt.Printf("policy reloaded from %s\n", policyFile)
		}
	}()
}

// runReload signals a running "serve" process (found via the PID file it
// wrote at startup) to reload its policy YAML.
func runReload(_ []string) error {
	pidFile := pidFilePath()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return fmt.Errorf("read pid file %q (is 'memgate serve' running?): %w", pidFile, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return fmt.Errorf("invalid pid in %q: %w", pidFile, err)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("find process %d: %w", pid, err)
	}
	if err := proc.Signal(syscall.SIGHUP); err != nil {
		return fmt.Errorf("signal process %d: %w", pid, err)
	}
	fmt.Printf("sent reload signal to memgate (pid %d)\n", pid)
	return nil
}

// runMigrate applies every .sql file in the migrations directory in name order.
func runMigrate(_ []string) error {
	ctx := context.Background()

	dsn, err := databaseURL()
	if err != nil {
		return err
	}
	dir := envOr("MEMGATE_MIGRATIONS_DIR", "migrations")

	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read migrations dir %q: %w", dir, err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return fmt.Errorf("no .sql files found in %q", dir)
	}

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer conn.Close(ctx)

	// Track applied migrations so `docker compose up` is repeatable.
	if _, err := conn.Exec(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`,
	); err != nil {
		return fmt.Errorf("ensure schema_migrations: %w", err)
	}

	for _, name := range files {
		var exists bool
		if err := conn.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)`, name,
		).Scan(&exists); err != nil {
			return fmt.Errorf("check migration %q: %w", name, err)
		}
		if exists {
			fmt.Printf("skip %s (already applied)\n", name)
			continue
		}

		sqlBytes, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("read migration %q: %w", name, err)
		}

		// Apply each migration and record it atomically.
		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin tx for %q: %w", name, err)
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply migration %q: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %q: %w", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %q: %w", name, err)
		}
		fmt.Printf("applied %s\n", name)
	}
	return nil
}

// runAgent dispatches "agent" subcommands.
func runAgent(args []string) error {
	if len(args) < 1 || args[0] != "create" {
		return errors.New("usage: memgate agent create --name NAME --role ROLE")
	}

	fs := flag.NewFlagSet("agent create", flag.ContinueOnError)
	name := fs.String("name", "", "agent name (unique)")
	role := fs.String("role", "", "agent role (must exist in policy)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *name == "" || *role == "" {
		return errors.New("both --name and --role are required")
	}

	ctx := context.Background()
	dsn, err := databaseURL()
	if err != nil {
		return err
	}
	store, err := memory.NewPostgres(ctx, dsn)
	if err != nil {
		return err
	}
	defer store.Close()

	key, err := auth.GenerateKey()
	if err != nil {
		return err
	}
	agent, err := store.CreateAgent(ctx, *name, *role, auth.HashKey(key))
	if err != nil {
		return err
	}

	fmt.Printf("created agent %q (role %s, id %s)\n", agent.Name, agent.Role, agent.ID)
	fmt.Printf("\n  API key (shown once, store it now):\n\n    %s\n\n", key)
	return nil
}

// operatorID and operatorName identify human review decisions made via the CLI
// (as opposed to agents) in the audit log.
const (
	operatorID   = "00000000-0000-0000-0000-000000000000"
	operatorName = "operator"
)

// runReview dispatches "review" subcommands for the require-review workflow.
func runReview(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: memgate review [list|approve <id>|reject <id>]")
	}

	ctx := context.Background()
	dsn, err := databaseURL()
	if err != nil {
		return err
	}
	store, err := memory.NewPostgres(ctx, dsn)
	if err != nil {
		return err
	}
	defer store.Close()

	switch args[0] {
	case "list":
		return reviewList(ctx, store)
	case "approve", "reject":
		if len(args) < 2 {
			return fmt.Errorf("usage: memgate review %s <id>", args[0])
		}
		return reviewDecide(ctx, store, args[0], args[1])
	default:
		return fmt.Errorf("unknown review subcommand %q", args[0])
	}
}

// reviewList prints all pending memories.
func reviewList(ctx context.Context, store *memory.Postgres) error {
	pending, err := store.ListPending(ctx)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		fmt.Println("no memories awaiting review")
		return nil
	}
	fmt.Printf("%d memory(ies) awaiting review:\n", len(pending))
	for _, m := range pending {
		fmt.Printf("  %s  %s/%s  %q\n", m.ID, m.Namespace, m.EntityKey, m.Content)
	}
	return nil
}

// reviewDecide approves or rejects a pending memory and audits the decision.
func reviewDecide(ctx context.Context, store *memory.Postgres, decision, id string) error {
	var (
		mem *memory.Memory
		err error
	)
	if decision == "approve" {
		mem, err = store.Approve(ctx, id)
	} else {
		mem, err = store.Reject(ctx, id)
	}
	if errors.Is(err, memory.ErrNotFound) {
		return fmt.Errorf("no pending_review memory with id %s", id)
	}
	if err != nil {
		return err
	}

	auditLogger := audit.New(store.Pool())
	entry := audit.Entry{
		AgentID:      operatorID,
		AgentName:    operatorName,
		Action:       "review",
		Namespace:    mem.Namespace,
		EntityKey:    mem.EntityKey,
		MemoryID:     mem.ID,
		PolicyResult: audit.ResultAllowed,
		Detail:       map[string]any{"decision": decision},
	}
	if err := auditLogger.Log(ctx, entry); err != nil {
		return fmt.Errorf("audit review decision: %w", err)
	}

	fmt.Printf("%s ok: memory %s (%s/%s) is now %s\n", decision, mem.ID, mem.Namespace, mem.EntityKey, mem.Status)
	return nil
}

// runAudit prints audit_log entries matching the given filters, most recent
// first.
func runAudit(args []string) error {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	entity := fs.String("entity", "", "filter by entity_key")
	namespace := fs.String("namespace", "", "filter by namespace")
	agentName := fs.String("agent", "", "filter by agent name")
	limit := fs.Int("limit", 50, "maximum rows to show")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx := context.Background()
	dsn, err := databaseURL()
	if err != nil {
		return err
	}
	store, err := memory.NewPostgres(ctx, dsn)
	if err != nil {
		return err
	}
	defer store.Close()

	auditLogger := audit.New(store.Pool())
	records, err := auditLogger.Query(ctx, audit.Filter{
		Entity:    *entity,
		Namespace: *namespace,
		Agent:     *agentName,
		Limit:     *limit,
	})
	if err != nil {
		return err
	}
	if len(records) == 0 {
		fmt.Println("no matching audit entries")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tAT\tAGENT\tACTION\tNAMESPACE\tENTITY_KEY\tRESULT")
	for _, r := range records {
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.ID, r.At.Format("2006-01-02T15:04:05Z07:00"), r.AgentName, r.Action, r.Namespace, r.EntityKey, r.PolicyResult)
	}
	return w.Flush()
}
