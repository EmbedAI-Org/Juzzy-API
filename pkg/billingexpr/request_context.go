package billingexpr

import (
	"sort"
	"strings"
	"time"

	ojson "github.com/MoeForge/moego/ojson"
	"github.com/expr-lang/expr/ast"
)

// isSensitiveHeaderName reports whether a header carries credentials or
// session data that must never be persisted into a frozen request snapshot,
// even when an expression explicitly references it.
func isSensitiveHeaderName(name string) bool {
	normalized := strings.ToLower(strings.TrimSpace(name))
	if normalized == "" {
		return false
	}
	switch normalized {
	case "authorization", "proxy-authorization", "cookie", "set-cookie",
		"x-api-key", "api-key", "x-auth-token", "x-access-token",
		"x-session-token", "x-goog-api-key", "x-openai-api-key", "anthropic-api-key":
		return true
	}
	return strings.Contains(normalized, "authorization") ||
		strings.Contains(normalized, "cookie") ||
		strings.Contains(normalized, "api-key") ||
		strings.Contains(normalized, "api_key") ||
		strings.Contains(normalized, "secret") ||
		strings.Contains(normalized, "token") ||
		strings.Contains(normalized, "password") ||
		strings.Contains(normalized, "credential")
}

// RequestReferences returns literal header names and param paths referenced by
// an expression. Non-literal calls are ignored because they cannot be
// statically whitelisted.
func RequestReferences(exprStr string) (headers []string, params []string) {
	prog, err := CompileFromCache(exprStr)
	if err != nil {
		return nil, nil
	}
	headerSet := make(map[string]struct{})
	paramSet := make(map[string]struct{})
	ast.Find(prog.Node(), func(node ast.Node) bool {
		call, ok := node.(*ast.CallNode)
		if !ok || len(call.Arguments) != 1 {
			return false
		}
		callee, ok := call.Callee.(*ast.IdentifierNode)
		if !ok {
			return false
		}
		literal, ok := call.Arguments[0].(*ast.StringNode)
		if !ok {
			return false
		}
		value := strings.TrimSpace(literal.Value)
		if value == "" {
			return false
		}
		switch callee.Value {
		case "header":
			header := strings.ToLower(value)
			if !isSensitiveHeaderName(header) {
				headerSet[header] = struct{}{}
			}
		case "param":
			paramSet[value] = struct{}{}
		}
		return false
	})
	for key := range headerSet {
		headers = append(headers, key)
	}
	for path := range paramSet {
		params = append(params, path)
	}
	sort.Strings(headers)
	sort.Strings(params)
	return headers, params
}

// FrozenRequestContext is the whitelisted, secret-free request context saved
// with an operation price snapshot.
type FrozenRequestContext struct {
	Headers     map[string]string `json:"headers,omitempty"`
	Params      map[string]any    `json:"params,omitempty"`
	ImageCount  *int              `json:"image_count,omitempty"`
	EvaluatedAt *time.Time        `json:"evaluated_at,omitempty"`
}

// SnapshotRequestInput copies only the whitelisted scalar request context from
// input. Body, auth headers, prompts and media never enter the frozen context.
func SnapshotRequestInput(input RequestInput, headers, params []string) FrozenRequestContext {
	snapshot := FrozenRequestContext{
		ImageCount:  input.ImageCount,
		EvaluatedAt: input.EvaluatedAt,
	}
	if len(headers) > 0 {
		snapshot.Headers = make(map[string]string, len(headers))
		normalized := normalizeHeaders(input.Headers)
		for _, key := range headers {
			key = strings.ToLower(strings.TrimSpace(key))
			if isSensitiveHeaderName(key) {
				continue
			}
			if value, ok := normalized[key]; ok {
				snapshot.Headers[key] = value
			}
		}
	}
	if len(params) > 0 {
		snapshot.Params = make(map[string]any, len(params))
		for _, path := range params {
			path = strings.TrimSpace(path)
			if path == "" {
				continue
			}
			if input.Params != nil {
				if value, ok := input.Params[path]; ok {
					snapshot.Params[path] = value
				}
				continue
			}
			if len(input.Body) == 0 {
				continue
			}
			result := ojson.GetBytes(input.Body, path)
			if result.Exists() {
				snapshot.Params[path] = result.Value()
			}
		}
	}
	return snapshot
}

// RestoreRequestInput rebuilds a RequestInput from a frozen snapshot and the
// latest usage. It is used by completion, recovery and late adjustments.
func RestoreRequestInput(snapshot FrozenRequestContext, usage map[string]any) RequestInput {
	return RequestInput{
		Headers:     snapshot.Headers,
		Params:      snapshot.Params,
		Usage:       usage,
		ImageCount:  snapshot.ImageCount,
		EvaluatedAt: snapshot.EvaluatedAt,
	}
}
