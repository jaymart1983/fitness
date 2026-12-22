// Package domain implements the custom business logic, HTTP routes, and MCP tools for Fitness.
package domain

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/mcp"
)

// Register wires custom domain routes and MCP tools into the platform server.
func Register(mux *http.ServeMux, authSvc *auth.Service, mcpSrv *mcp.Server) {
	mux.Handle("GET /api/fitness/summary", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"app":  "Fitness",
			"slug": "fitness",
			"user": u.Email,
		})
	})))

	mcpSrv.RegisterTool(mcp.ToolDefinition{
		Name:          "fitness_summary",
		Description:   "Return high-level status summary for Fitness",
		RequiredScope: mcp.ScopeRead,
		Handler: func(_ context.Context, p *mcp.Principal, _ json.RawMessage) (any, error) {
			return map[string]any{
				"app":     "Fitness",
				"user_id": p.UserID,
				"status":  "ready",
			}, nil
		},
	})
}
