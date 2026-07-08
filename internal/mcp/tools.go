package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/denizayhan04/memgate/internal/audit"
	"github.com/denizayhan04/memgate/internal/auth"
	"github.com/denizayhan04/memgate/internal/memory"
	"github.com/denizayhan04/memgate/internal/policy"
)

// handlers wires the MCP tools to their dependencies.
type handlers struct {
	deps Deps
}

// register defines the memory tools and attaches their handlers. Week 1 ships
// memory_write and memory_read only; memory_search arrives in Week 2.
func (h *handlers) register(s *server.MCPServer) {
	writeTool := mcp.NewTool("memory_write",
		mcp.WithDescription("Write a memory record for an entity in a namespace. Subject to access policy."),
		mcp.WithString("namespace", mcp.Required(), mcp.Description("Memory namespace, e.g. customer-data")),
		mcp.WithString("entity_key", mcp.Required(), mcp.Description("Entity this memory is about, e.g. customer:acme")),
		mcp.WithString("content", mcp.Required(), mcp.Description("The memory content to store")),
	)
	s.AddTool(writeTool, h.handleWrite)

	readTool := mcp.NewTool("memory_read",
		mcp.WithDescription("Read the active memory for an entity in a namespace. Subject to access policy."),
		mcp.WithString("namespace", mcp.Required(), mcp.Description("Memory namespace, e.g. customer-data")),
		mcp.WithString("entity_key", mcp.Required(), mcp.Description("Entity to read, e.g. customer:acme")),
	)
	s.AddTool(readTool, h.handleRead)

	searchTool := mcp.NewTool("memory_search",
		mcp.WithDescription("Semantic search over the active memories in a namespace. Subject to access policy."),
		mcp.WithString("namespace", mcp.Required(), mcp.Description("Memory namespace to search, e.g. customer-data")),
		mcp.WithString("query", mcp.Required(), mcp.Description("Natural-language search query")),
	)
	s.AddTool(searchTool, h.handleSearch)
}

// authenticate resolves the calling agent from the request's Bearer token.
func (h *handlers) authenticate(ctx context.Context) (*memory.Agent, error) {
	token := tokenFromContext(ctx)
	if token == "" {
		return nil, errors.New("missing API key: send Authorization: Bearer mg_live_...")
	}
	agent, err := h.deps.Store.AgentByKeyHash(ctx, auth.HashKey(token))
	if errors.Is(err, memory.ErrNotFound) {
		return nil, errors.New("invalid API key")
	}
	if err != nil {
		return nil, err
	}
	return agent, nil
}

// handleWrite implements memory_write: authenticate, policy check, store, audit.
func (h *handlers) handleWrite(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	agent, err := h.authenticate(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	namespace, err := req.RequireString("namespace")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	entityKey, err := req.RequireString("entity_key")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	content, err := req.RequireString("content")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	if !h.deps.Policy.Allowed(agent.Role, namespace, policy.ActionWrite) {
		h.audit(ctx, agent, "write", namespace, entityKey, "", audit.ResultDenied)
		return mcp.NewToolResultError(denyMessage(agent.Role, namespace, "write")), nil
	}

	vector, err := h.deps.Embedder.Embed(ctx, content)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("embedding failed", err), nil
	}

	mem, err := h.deps.Store.Write(ctx, memory.WriteParams{
		Namespace: namespace,
		EntityKey: entityKey,
		Content:   content,
		Embedding: vector,
		WrittenBy: agent.ID,
		Strategy:  h.deps.Policy.ConflictStrategy(namespace),
	})
	if err != nil {
		return mcp.NewToolResultErrorFromErr("write failed", err), nil
	}

	h.audit(ctx, agent, "write", namespace, entityKey, mem.ID, audit.ResultAllowed)
	if mem.Status == memory.StatusPendingReview {
		return mcp.NewToolResultText("queued memory " + mem.ID + " for review (pending_review)"), nil
	}
	return mcp.NewToolResultText("stored memory " + mem.ID), nil
}

// handleRead implements memory_read: authenticate, policy check, fetch, audit.
func (h *handlers) handleRead(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	agent, err := h.authenticate(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	namespace, err := req.RequireString("namespace")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	entityKey, err := req.RequireString("entity_key")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	if !h.deps.Policy.Allowed(agent.Role, namespace, policy.ActionRead) {
		h.audit(ctx, agent, "read", namespace, entityKey, "", audit.ResultDenied)
		return mcp.NewToolResultError(denyMessage(agent.Role, namespace, "read")), nil
	}

	mem, err := h.deps.Store.Read(ctx, namespace, entityKey)
	if errors.Is(err, memory.ErrNotFound) {
		h.audit(ctx, agent, "read", namespace, entityKey, "", audit.ResultAllowed)
		return mcp.NewToolResultText("no active memory for " + namespace + "/" + entityKey), nil
	}
	if err != nil {
		return mcp.NewToolResultErrorFromErr("read failed", err), nil
	}

	h.audit(ctx, agent, "read", namespace, entityKey, mem.ID, audit.ResultAllowed)
	return mcp.NewToolResultText(mem.Content), nil
}

// searchLimit is the maximum number of results returned by memory_search.
const searchLimit = 5

// handleSearch implements memory_search: authenticate, policy check, embed the
// query, rank active records by similarity, audit.
func (h *handlers) handleSearch(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	agent, err := h.authenticate(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	namespace, err := req.RequireString("namespace")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	query, err := req.RequireString("query")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	if !h.deps.Policy.Allowed(agent.Role, namespace, policy.ActionRead) {
		h.audit(ctx, agent, "search", namespace, "", "", audit.ResultDenied)
		return mcp.NewToolResultError(denyMessage(agent.Role, namespace, "read")), nil
	}

	vector, err := h.deps.Embedder.Embed(ctx, query)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("embedding failed", err), nil
	}

	results, err := h.deps.Store.Search(ctx, namespace, vector, searchLimit)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("search failed", err), nil
	}

	h.audit(ctx, agent, "search", namespace, "", "", audit.ResultAllowed)
	return mcp.NewToolResultText(formatSearchResults(namespace, results)), nil
}

// formatSearchResults renders search hits as readable lines.
func formatSearchResults(namespace string, results []memory.SearchResult) string {
	if len(results) == 0 {
		return "no matches in " + namespace
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d match(es) in %s:\n", len(results), namespace)
	for _, r := range results {
		similarity := 1 - r.Distance
		fmt.Fprintf(&b, "  [%.3f] %s: %s\n", similarity, r.Memory.EntityKey, r.Memory.Content)
	}
	return b.String()
}

// audit writes an audit entry, logging (not failing) on error since the
// operation has already completed. Auditing every operation is mandatory.
func (h *handlers) audit(ctx context.Context, agent *memory.Agent, action, namespace, entityKey, memoryID string, result audit.Result) {
	entry := audit.Entry{
		AgentID:      agent.ID,
		AgentName:    agent.Name,
		Action:       action,
		Namespace:    namespace,
		EntityKey:    entityKey,
		MemoryID:     memoryID,
		PolicyResult: result,
	}
	if err := h.deps.Audit.Log(ctx, entry); err != nil {
		// Best effort: the audit table is the source of truth, but we must not
		// panic mid-request. Surface via server logs.
		logAuditError(err)
	}
}

// denyMessage formats a consistent access-denied message.
func denyMessage(role, namespace, action string) string {
	return "access denied: role " + role + " may not " + action + " in namespace " + namespace
}
