package mcpserver

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/mcpserver/tools"
	"promptsonthejob.nl/mcp/internal/metrics"
	"promptsonthejob.nl/mcp/internal/skills"
)

// semconv has no constants for the MCP and generative AI conventions.
const (
	methodKey       = attribute.Key("mcp.method.name")
	toolKey         = attribute.Key("gen_ai.tool.name")
	organizationKey = attribute.Key("potj.organization")
	skillKey        = attribute.Key("potj.skill.name")
	skillFileKey    = attribute.Key("potj.skill.file")
)

// metricsMiddleware counts the requests of each organization, and measures the
// tool calls. It also counts how often skills are read. The SDK refuses unknown methods before it gets here.
func metricsMiddleware(catalog []*skills.Skill) mcp.Middleware {
	requests := metrics.NewCounter("potj.mcp.requests", "MCP requests per organization.")
	skillReads := metrics.NewCounter("potj.mcp.skill.reads", "Reads of skills and their files per organization.")
	labels := newSkillLabels(catalog)
	duration := metrics.NewDurationHistogram(
		"mcp.server.operation.duration", "Duration of MCP tool calls.",
		0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10)

	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if strings.HasPrefix(method, "notifications/") {
				return next(ctx, method, req)
			}
			attributes := []attribute.KeyValue{methodKey.String(method)}
			call, isCall := req.(*mcp.CallToolRequest)
			if isCall {
				attributes = append(attributes, toolKey.String(toolName(call)))
			}
			// Always there over HTTP: auth.Validator.Protect requires it.
			organization, organizationErr := auth.Organization(ctx, req)
			if organizationErr == nil {
				requests.Add(ctx, 1, metric.WithAttributes(attributes...),
					metric.WithAttributes(organizationKey.String(organization)))
			}
			if !isCall {
				result, err := next(ctx, method, req)
				if uri, isRead := skillURI(req); isRead && organizationErr == nil {
					label, ok := labels[uri]
					if !ok {
						label = skillLabels{otherLabel, otherLabel}
					}
					attributes = append(attributes, organizationKey.String(organization),
						skillKey.String(label.skill), skillFileKey.String(label.file))
					if errorType := requestErrorType(result, err); errorType != "" {
						attributes = append(attributes, semconv.ErrorTypeKey.String(errorType))
					}
					skillReads.Add(ctx, 1, metric.WithAttributes(attributes...))
				}
				return result, err
			}

			start := time.Now()
			result, err := next(ctx, method, req)
			if errorType := requestErrorType(result, err); errorType != "" {
				attributes = append(attributes, semconv.ErrorTypeKey.String(errorType))
			}
			duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attributes...))
			return result, err
		}
	}
}

// toolName returns the name of the called tool. Clients can send any name, so
// all names that are not a tool count as one.
func toolName(req *mcp.CallToolRequest) string {
	if req.Params != nil && tools.Exists(req.Params.Name) {
		return req.Params.Name
	}
	return otherLabel
}

// requestErrorType returns the value of the error.type attribute for the outcome
// of a request, or an empty string if it succeeded.
func requestErrorType(result mcp.Result, err error) string {
	var rpcErr *jsonrpc.Error
	if errors.As(err, &rpcErr) {
		return strconv.FormatInt(rpcErr.Code, 10)
	} else if err != nil {
		return metrics.ErrorType(err)
	}
	if r, ok := result.(*mcp.CallToolResult); ok && r != nil && r.IsError {
		return "tool_error"
	}
	return ""
}
