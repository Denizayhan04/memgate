// Package mcp exposes Memgate's memory tools over the Model Context Protocol.
// The transport is Streamable HTTP so agents authenticate with an
// "Authorization: Bearer mg_live_..." header, matching Memgate's auth model.
package mcp

import (
	"context"
	"log"
	"net/http"
	"strings"

	"github.com/mark3labs/mcp-go/server"

	"github.com/denizayhan04/memgate/internal/audit"
	"github.com/denizayhan04/memgate/internal/embedding"
	"github.com/denizayhan04/memgate/internal/memory"
	"github.com/denizayhan04/memgate/internal/policy"
)

// bearerPrefix is the scheme expected in the Authorization header.
const bearerPrefix = "Bearer "

// contextKey is a private type for context keys set by this package.
type contextKey struct{ name string }

// tokenKey holds the raw API key extracted from the Authorization header.
var tokenKey = contextKey{"api-key"}

// Deps are the collaborators the MCP tools need.
type Deps struct {
	Store    *memory.Postgres
	Policy   *policy.Engine
	Audit    *audit.Logger
	Embedder embedding.Embedder
}

// NewHTTPServer builds the MCP server, registers the memory tools, and wraps it
// in a Streamable HTTP transport that captures the Bearer token into the
// request context.
func NewHTTPServer(deps Deps) *server.StreamableHTTPServer {
	mcpServer := server.NewMCPServer(
		"memgate",
		"0.1.0",
		server.WithToolCapabilities(true),
	)

	h := &handlers{deps: deps}
	h.register(mcpServer)

	return server.NewStreamableHTTPServer(
		mcpServer,
		server.WithHTTPContextFunc(withBearerToken),
	)
}

// withBearerToken extracts the API key from the Authorization header and stores
// it in the context for handlers to authenticate against.
func withBearerToken(ctx context.Context, r *http.Request) context.Context {
	authz := r.Header.Get("Authorization")
	if strings.HasPrefix(authz, bearerPrefix) {
		token := strings.TrimSpace(strings.TrimPrefix(authz, bearerPrefix))
		if token != "" {
			ctx = context.WithValue(ctx, tokenKey, token)
		}
	}
	return ctx
}

// tokenFromContext returns the API key captured from the request, if any.
func tokenFromContext(ctx context.Context) string {
	token, _ := ctx.Value(tokenKey).(string)
	return token
}

// logAuditError reports a failed audit write. Audit is mandatory, so failures
// are surfaced loudly even though the originating request has already returned.
func logAuditError(err error) {
	log.Printf("AUDIT WRITE FAILED: %v", err)
}
