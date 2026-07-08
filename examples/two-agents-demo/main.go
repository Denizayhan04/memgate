// Command two-agents-demo drives Memgate with two fake agents to show the
// policy gate in action: allowed writes/reads succeed and an unauthorized write
// is denied (and audited). It talks to Memgate over MCP (Streamable HTTP).
//
// Environment:
//
//	MEMGATE_URL   MCP endpoint (default http://localhost:8088/mcp)
//	SUPPORT_KEY   API key for the support-bot agent (role: support)
//	FINANCE_KEY   API key for the finance-bot agent (role: finance-bot)
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
)

func main() {
	url := envOr("MEMGATE_URL", "http://localhost:8088/mcp")
	supportKey := mustEnv("SUPPORT_KEY")
	financeKey := mustEnv("FINANCE_KEY")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	support := mustAgent(ctx, url, supportKey)
	defer support.Close()
	finance := mustAgent(ctx, url, financeKey)
	defer finance.Close()

	fmt.Println("=== Memgate two-agents demo ===")

	fmt.Println("\n-- access control --")
	// support-bot writes to customer-data — allowed by policy.
	run("support-bot writes customer-data", "ALLOWED",
		write(ctx, support, "customer-data", "customer:acme", "Acme prefers email for contact"))
	// A second entity, so search has something to rank against.
	run("support-bot writes another entity", "ALLOWED",
		write(ctx, support, "customer-data", "customer:globex", "Globex only wants phone calls, no email"))
	// finance-bot reads customer-data — allowed (it has read there).
	run("finance-bot reads customer-data", "ALLOWED",
		read(ctx, finance, "customer-data", "customer:acme"))
	// support-bot writes to billing — DENIED (no billing grant).
	run("support-bot writes billing (unauthorized)", "DENIED",
		write(ctx, support, "billing", "customer:acme", "should not be allowed"))

	fmt.Println("\n-- conflict: versioned (customer-data) --")
	// Overwriting the same entity supersedes the old record; the read shows the new value.
	run("support-bot updates customer:acme", "ALLOWED",
		write(ctx, support, "customer-data", "customer:acme", "Acme now prefers Slack over email"))
	run("finance-bot re-reads customer:acme", "ALLOWED",
		read(ctx, finance, "customer-data", "customer:acme"))

	fmt.Println("\n-- conflict: require-review (billing) --")
	// First write has no conflict, so it becomes active.
	run("finance-bot writes billing (first)", "ALLOWED",
		write(ctx, finance, "billing", "customer:acme", "Invoice #42 outstanding"))
	// A second write to the same entity is parked as pending_review; the
	// existing active record is left untouched until a human approves.
	run("finance-bot updates billing (needs review)", "ALLOWED",
		write(ctx, finance, "billing", "customer:acme", "Invoice #42 marked PAID"))
	// The read still returns the approved value, not the pending update.
	run("finance-bot reads billing (approved value)", "ALLOWED",
		read(ctx, finance, "billing", "customer:acme"))

	fmt.Println("\n-- semantic search (customer-data) --")
	run("finance-bot searches for email contact", "ALLOWED",
		search(ctx, finance, "customer-data", "how does the customer want to be contacted by email"))

	fmt.Println("\nDone. Check the audit trail:")
	fmt.Println("  docker compose exec memgate memgate audit --entity customer:acme")
}

// callResult captures a tool call's outcome for reporting.
type callResult struct {
	text  string
	isErr bool
	err   error
}

// mustAgent builds and initializes an MCP client authenticated with key.
func mustAgent(ctx context.Context, url, key string) *client.Client {
	c, err := client.NewStreamableHttpClient(url,
		transport.WithHTTPHeaders(map[string]string{"Authorization": "Bearer " + key}),
	)
	if err != nil {
		fatal("create client: %v", err)
	}
	if err := c.Start(ctx); err != nil {
		fatal("start client: %v", err)
	}
	initReq := mcp.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcp.Implementation{Name: "two-agents-demo", Version: "0.1.0"}
	if _, err := c.Initialize(ctx, initReq); err != nil {
		fatal("initialize: %v", err)
	}
	return c
}

func write(ctx context.Context, c *client.Client, namespace, entityKey, content string) callResult {
	return callTool(ctx, c, "memory_write", map[string]any{
		"namespace":  namespace,
		"entity_key": entityKey,
		"content":    content,
	})
}

func read(ctx context.Context, c *client.Client, namespace, entityKey string) callResult {
	return callTool(ctx, c, "memory_read", map[string]any{
		"namespace":  namespace,
		"entity_key": entityKey,
	})
}

func search(ctx context.Context, c *client.Client, namespace, query string) callResult {
	return callTool(ctx, c, "memory_search", map[string]any{
		"namespace": namespace,
		"query":     query,
	})
}

func callTool(ctx context.Context, c *client.Client, name string, args map[string]any) callResult {
	req := mcp.CallToolRequest{}
	req.Params.Name = name
	req.Params.Arguments = args
	res, err := c.CallTool(ctx, req)
	if err != nil {
		return callResult{err: err}
	}
	return callResult{text: resultText(res), isErr: res.IsError}
}

// run prints one scenario line and whether the observed outcome matched.
func run(label, want string, r callResult) {
	if r.err != nil {
		fmt.Printf("  [ERR]     %-32s transport error: %v\n", label, r.err)
		return
	}
	got := "ALLOWED"
	if r.isErr {
		got = "DENIED"
	}
	mark := "ok"
	if got != want {
		mark = "MISMATCH"
	}
	fmt.Printf("  [%-8s] %-32s want=%s got=%s :: %s\n", mark, label, want, got, r.text)
}

func resultText(res *mcp.CallToolResult) string {
	for _, content := range res.Content {
		if tc, ok := mcp.AsTextContent(content); ok {
			return tc.Text
		}
	}
	return ""
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		fatal("%s is required", key)
	}
	return v
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "demo: "+format+"\n", args...)
	os.Exit(1)
}
