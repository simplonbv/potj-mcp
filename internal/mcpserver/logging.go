package mcpserver

import (
	"context"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// loggingMiddleware logs which tool is called. Not its arguments: those can
// contain personal data.
func loggingMiddleware(logger *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil {
				logger.InfoContext(ctx, "calling tool", "tool", call.Params.Name)
			}
			return next(ctx, method, req)
		}
	}
}
