package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/getsentry/sentry-go"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

// observabilityAndCancelMiddleware propagates HTTP client disconnects into handler contexts
// across all MCP protocol versions (the SDK's built-in flag only covers >= 2026-07-28),
// recovers panics into Sentry, creates low-cardinality performance spans, and emits structured logs to stderr.
func (s *Server) observabilityAndCancelMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
		callCtx := ctx
		var cancel context.CancelCauseFunc
		var stop func() bool

		if httpReqCtx, ok := ctx.Value(httpReqCtxKey{}).(context.Context); ok && httpReqCtx != nil {
			callCtx, cancel = context.WithCancelCause(ctx)
			stop = context.AfterFunc(httpReqCtx, func() {
				cancel(context.Cause(httpReqCtx))
			})
			defer func() {
				stop()
				cancel(nil)
			}()
		}

		reqID := newRequestID()
		callCtx = client.WithRequestID(callCtx, reqID)

		if method == "tools/call" {
			return s.observeToolCall(callCtx, reqID, method, req, next)
		}
		if opLabel, tracked := trackedSecondaryMethod(method); tracked {
			return s.observeSecondaryMethod(callCtx, reqID, method, opLabel, req, next)
		}
		if s.queryLogHook == nil {
			return next(callCtx, method, req)
		}

		start := s.now()
		res, err = next(callCtx, method, req)
		s.emitQueryLog(QueryLogEvent{
			RequestID:  reqID,
			Method:     method,
			Input:      extractMCPParams(req),
			Output:     res,
			IsError:    err != nil,
			Error:      errorString(err),
			DurationMs: s.now().Sub(start).Milliseconds(),
			Canceled:   callCtx.Err() != nil,
		})
		return res, err
	}
}

func (s *Server) observeToolCall(ctx context.Context, reqID, method string, req mcp.Request, next mcp.MethodHandler) (res mcp.Result, err error) {
	rawName := "unknown"
	var toolInput any
	if ctr, ok := req.(*mcp.CallToolRequest); ok && ctr.Params != nil {
		if ctr.Params.Name != "" {
			rawName = ctr.Params.Name
		}
		if len(ctr.Params.Arguments) > 0 {
			toolInput = ctr.Params.Arguments
		}
	}
	safeName := safeToolLabel(rawName)

	callCtx, tel := client.WithCacheTelemetry(ctx)
	span, isRootTx := startToolSpan(callCtx)
	callCtx = span.Context()

	start := s.now()
	defer func() {
		if rec := recover(); rec != nil {
			telemetry.CapturePanic(callCtx, rec, "mcp.tools_call")
			s.logger.Error("panic recovered in mcp tool handler", "tool", safeName, "panic", fmt.Sprint(rec))
			finalizeToolSpan(span, isRootTx, safeName, true, true, tel, callCtx.Err() != nil)
			res = &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{
					&mcp.TextContent{Text: "error interno del servidor al procesar la herramienta"},
				},
			}
			err = nil
			s.emitQueryLog(QueryLogEvent{
				RequestID:   reqID,
				Method:      method,
				Tool:        safeName,
				Input:       toolInput,
				Output:      res,
				IsError:     true,
				Error:       fmt.Sprintf("panic: %v", rec),
				DurationMs:  s.now().Sub(start).Milliseconds(),
				CacheHits:   tel.Hits(),
				CacheMisses: tel.Misses(),
				Canceled:    callCtx.Err() != nil,
			})
		}
	}()

	res, err = next(callCtx, method, req)
	dur := s.now().Sub(start)

	isErr := err != nil
	if ctrRes, ok := res.(*mcp.CallToolResult); ok && ctrRes != nil && ctrRes.IsError {
		isErr = true
	}

	unknownTool := isUnknownToolError(err)
	if unknownTool {
		safeName = "_unknown"
	}

	finalizeToolSpan(span, isRootTx, safeName, isErr, err != nil && !unknownTool, tel, callCtx.Err() != nil)

	if err != nil && !unknownTool {
		telemetry.CaptureUpstreamError(callCtx, "mcp."+safeName, err)
	}

	s.logger.Info("mcp tool call",
		"tool", safeName,
		"duration_ms", dur.Milliseconds(),
		"is_error", isErr,
		"cache_hit", tel.Hit(),
		"cache_hits", tel.Hits(),
		"cache_misses", tel.Misses(),
		"canceled", callCtx.Err() != nil,
	)

	s.emitQueryLog(QueryLogEvent{
		RequestID:   reqID,
		Method:      method,
		Tool:        safeName,
		Input:       toolInput,
		Output:      res,
		IsError:     isErr,
		Error:       errorString(err),
		DurationMs:  dur.Milliseconds(),
		CacheHits:   tel.Hits(),
		CacheMisses: tel.Misses(),
		Canceled:    callCtx.Err() != nil,
	})

	return res, err
}

func isUnknownToolError(err error) bool {
	if err == nil {
		return false
	}
	var wireErr *jsonrpc.Error
	if errors.As(err, &wireErr) && wireErr.Code == jsonrpc.CodeInvalidParams {
		return strings.Contains(strings.ToLower(wireErr.Message), "unknown tool")
	}
	return strings.Contains(strings.ToLower(err.Error()), "unknown tool")
}

func trackedSecondaryMethod(method string) (string, bool) {
	switch method {
	case "resources/read":
		return "mcp.resources_read", true
	case "prompts/get":
		return "mcp.prompts_get", true
	case "completion/complete":
		return "mcp.completion", true
	default:
		return "", false
	}
}

func (s *Server) observeSecondaryMethod(ctx context.Context, reqID, method, opLabel string, req mcp.Request, next mcp.MethodHandler) (res mcp.Result, err error) {
	callCtx, tel := client.WithCacheTelemetry(ctx)

	span := startOperationSpan(callCtx, opLabel)
	callCtx = span.Context()
	start := s.now()

	defer func() {
		if rec := recover(); rec != nil {
			telemetry.CapturePanic(callCtx, rec, opLabel)
			s.logger.Error("panic recovered in mcp handler", "method", method, "panic", fmt.Sprint(rec))
			span.Status = sentry.SpanStatusInternalError
			span.Finish()
			err = errors.New("error interno del servidor")
			res = nil
			s.emitQueryLog(QueryLogEvent{
				RequestID:   reqID,
				Method:      method,
				Input:       extractMCPParams(req),
				IsError:     true,
				Error:       fmt.Sprintf("panic: %v", rec),
				DurationMs:  s.now().Sub(start).Milliseconds(),
				CacheHits:   tel.Hits(),
				CacheMisses: tel.Misses(),
				Canceled:    callCtx.Err() != nil,
			})
		}
	}()

	res, err = next(callCtx, method, req)
	dur := s.now().Sub(start)

	span.SetData("method", method)
	span.SetData("is_error", err != nil)
	span.SetData("cache_hits", tel.Hits())
	span.SetData("cache_misses", tel.Misses())
	span.SetData("canceled", callCtx.Err() != nil)
	if err != nil {
		span.Status = sentry.SpanStatusInternalError
	} else {
		span.Status = sentry.SpanStatusOK
	}
	span.Finish()

	s.logger.Info("mcp request",
		"method", method,
		"duration_ms", dur.Milliseconds(),
		"is_error", err != nil,
		"cache_hits", tel.Hits(),
		"cache_misses", tel.Misses(),
		"canceled", callCtx.Err() != nil,
	)

	s.emitQueryLog(QueryLogEvent{
		RequestID:   reqID,
		Method:      method,
		Input:       extractMCPParams(req),
		Output:      res,
		IsError:     err != nil,
		Error:       errorString(err),
		DurationMs:  dur.Milliseconds(),
		CacheHits:   tel.Hits(),
		CacheMisses: tel.Misses(),
		Canceled:    callCtx.Err() != nil,
	})
	return res, err
}

func startOperationSpan(ctx context.Context, opName string) *sentry.Span {
	if parent := sentry.SpanFromContext(ctx); parent != nil {
		span := parent.StartChild(opName)
		span.Description = opName
		return span
	}
	tx := sentry.StartTransaction(ctx, opName, sentry.WithOpName(opName))
	tx.Description = opName
	return tx
}

// startToolSpan starts a tool span with a fixed low-cardinality placeholder name so
// attacker-supplied unknown tool names never leak into root Sentry transaction names.
func startToolSpan(ctx context.Context) (*sentry.Span, bool) {
	if parent := sentry.SpanFromContext(ctx); parent != nil {
		span := parent.StartChild("mcp.tool")
		span.Description = "mcp.tool"
		return span, false
	}
	tx := sentry.StartTransaction(ctx, "mcp.tool", sentry.WithOpName("mcp.tool"))
	tx.Description = "mcp.tool"
	return tx, true
}

func finalizeToolSpan(span *sentry.Span, isRootTx bool, safeName string, isErr, internalErr bool, tel *client.CacheTelemetry, canceled bool) {
	span.Description = safeName
	if isRootTx {
		span.Name = "mcp.tool:" + safeName
	}
	span.SetData("tool", safeName)
	span.SetData("is_error", isErr)
	span.SetData("cache_hits", tel.Hits())
	span.SetData("cache_misses", tel.Misses())
	span.SetData("canceled", canceled)
	if internalErr {
		span.Status = sentry.SpanStatusInternalError
	} else {
		span.Status = sentry.SpanStatusOK
	}
	span.Finish()
}

func safeToolLabel(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "unknown"
	}
	if utf8.RuneCountInString(trimmed) > maxToolNameLogRunes {
		runes := []rune(trimmed)
		return string(runes[:maxToolNameLogRunes])
	}
	return trimmed
}

func (s *Server) emitQueryLog(ev QueryLogEvent) {
	if s.queryLogHook == nil {
		return
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = s.now().UTC()
	}
	s.queryLogHook(ev)
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

func extractMCPParams(req mcp.Request) any {
	if req == nil {
		return nil
	}
	return req.GetParams()
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
