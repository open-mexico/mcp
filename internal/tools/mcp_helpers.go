package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

func readOnlyOpenWorldAnnotations(title string) *mcp.ToolAnnotations {
	destructive := false
	openWorld := true
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    true,
		IdempotentHint:  true,
		DestructiveHint: &destructive,
		OpenWorldHint:   &openWorld,
	}
}

func readOnlyLocalAnnotations(title string) *mcp.ToolAnnotations {
	destructive := false
	openWorld := false
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    true,
		IdempotentHint:  true,
		DestructiveHint: &destructive,
		OpenWorldHint:   &openWorld,
	}
}

// registerTool uses the low-level Server.AddTool API so the full InputSchema and
// OutputSchema (SEP-2106) are advertised in tools/list while all argument validation
// errors are returned in Spanish as CallToolResult{IsError: true} instead of English
// protocol errors.
func registerTool[In, Out any](s *mcp.Server, tool *mcp.Tool, fn func(context.Context, *mcp.CallToolRequest, In) *mcp.CallToolResult) error {
	if tool.OutputSchema == nil {
		outSchema, err := jsonschema.For[Out](&jsonschema.ForOptions{})
		if err != nil {
			return fmt.Errorf("build output schema for %s: %w", tool.Name, err)
		}
		tool.OutputSchema = outSchema
	}
	s.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args In
		var raw []byte
		if req != nil && req.Params != nil {
			raw = bytes.TrimSpace(req.Params.Arguments)
		}
		if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&args); err != nil {
				return toolError(translateDecodeError(err)), nil
			}
			var extra any
			if err := dec.Decode(&extra); err != io.EOF {
				return toolError("los argumentos deben ser un único objeto JSON válido"), nil
			}
		}
		ctx = telemetry.WithMCPTool(ctx, tool.Name)
		return fn(ctx, req, args), nil
	})
	return nil
}

func translateDecodeError(err error) string {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if typeErr.Field != "" {
			return fmt.Sprintf("tipo inválido para el parámetro %q (recibido %s, se esperaba %s)", typeErr.Field, typeErr.Value, spanishGoType(typeErr.Type.String()))
		}
		return "los argumentos deben ser un objeto JSON con tipos válidos"
	}
	msg := err.Error()
	if strings.Contains(msg, "unknown field") {
		field := strings.TrimSpace(strings.TrimPrefix(msg, "json: unknown field "))
		return fmt.Sprintf("parámetro desconocido: %s", field)
	}
	return "los argumentos enviados no son JSON válido"
}

func spanishGoType(t string) string {
	switch {
	case strings.HasPrefix(t, "map["):
		return "objeto JSON"
	case strings.HasPrefix(t, "[]"):
		return "arreglo"
	case strings.Contains(t, "int"):
		return "entero"
	case strings.Contains(t, "string"):
		return "texto"
	case strings.Contains(t, "bool"):
		return "booleano"
	default:
		return t
	}
}

func buildSchemaWithFormatEnum[T any](defaultFmt format.Format) (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[T](&jsonschema.ForOptions{})
	if err != nil {
		return nil, err
	}
	if prop, ok := schema.Properties["formato"]; ok {
		prop.Enum = format.ValidValues()
		if raw, err := json.Marshal(string(defaultFmt)); err == nil {
			prop.Default = raw
		}
	}
	return schema, nil
}

func setIntConstraints(schema *jsonschema.Schema, field string, minVal, maxVal *float64, defaultVal int) {
	prop, ok := schema.Properties[field]
	if !ok {
		return
	}
	// Normalize pointer-derived schema (["null", "integer"]) to plain "integer".
	prop.Type = "integer"
	prop.Types = nil
	prop.Minimum = minVal
	prop.Maximum = maxVal
	prop.Default = json.RawMessage(strconv.Itoa(defaultVal))
}

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

func formatHTTPError(action string, err error) string {
	var (
		httpErr *client.HTTPError
		dnsErr  *net.DNSError
	)
	switch {
	case errors.As(err, &httpErr):
		return fmt.Sprintf("error HTTP %d al %s", httpErr.StatusCode, action)
	case errors.Is(err, context.Canceled):
		return fmt.Sprintf("la solicitud fue cancelada al %s", action)
	case errors.Is(err, errPortalCooldown):
		return fmt.Sprintf("%s al %s", portalCooldownErrMsg, action)
	case errors.Is(err, client.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("se agotó el tiempo de espera al %s", action)
	case errors.Is(err, client.ErrBodyTooLarge):
		return fmt.Sprintf("la respuesta excede el tamaño máximo permitido al %s", action)
	case errors.Is(err, client.ErrInvalidJSON):
		return fmt.Sprintf("la respuesta del servidor no contiene JSON válido al %s", action)
	case errors.Is(err, client.ErrUnsafeURL):
		return fmt.Sprintf("la URL del recurso no está permitida por seguridad al %s", action)
	case client.IsTLSCertError(err):
		return fmt.Sprintf("el servidor presentó un certificado TLS inválido o incompleto al %s (no se omite la verificación TLS por seguridad)", action)
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return fmt.Sprintf("el dominio del servidor no existe o dejó de resolver en DNS al %s", action)
	default:
		return fmt.Sprintf("no fue posible conectar con el servicio al %s", action)
	}
}

func structuredTextResult(text string, structured any) *mcp.CallToolResult {
	res := &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
	if structured != nil {
		if raw, err := json.Marshal(structured); err == nil {
			res.StructuredContent = json.RawMessage(raw)
		}
	}
	return res
}

func notifyToolProgress(ctx context.Context, req *mcp.CallToolRequest, progress, total float64, message string) {
	if req == nil || req.Params == nil || req.Session == nil {
		return
	}
	token := req.Params.GetProgressToken()
	if token == nil {
		return
	}
	_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
		ProgressToken: token,
		Progress:      progress,
		Total:         total,
		Message:       message,
	})
}

func toolError(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: msg},
		},
	}
}
