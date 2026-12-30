package billingexpr

import (
	"math"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/pluginkit"
	"github.com/expr-lang/expr/ast"
)

// TokenPriceRange is the lowest and highest CNY per million tokens a price item
// can reach across every statically reachable branch.
type TokenPriceRange struct {
	Min float64
	Max float64
}

type linearForm struct {
	coeff        map[string]float64
	constant     float64
	requestFixed bool
}

var chatTokenVarItems = map[string]string{
	"p": "p", "c": "c", "cr": "cr", "cc": "cc", "cc1h": "cc1h", "cc12h": "cc12h",
	"img": "img", "img_o": "img_o", "img_cr": "img_cr", "ai": "ai", "ao": "ao",
}

// AnalyzeTokenPriceRanges derives the minimum and maximum CNY per million token
// price of every independently priced item reachable from the expression. ok is
// false when any reachable branch is not provably linear and finite over the
// supported token variables. Request-priced (fixed) branches are not subject to
// token bounds and contribute no items.
func AnalyzeTokenPriceRanges(exprStr string, usageSchema map[string]pluginkit.UsageFieldSchema) (map[string]TokenPriceRange, bool) {
	prog, err := CompileFromCache(exprStr)
	if err != nil {
		return nil, false
	}
	forms, ok := evalLinearForms(prog.Node(), usageSchema)
	if !ok {
		return nil, false
	}
	items := make(map[string]TokenPriceRange)
	for _, form := range forms {
		if form.requestFixed {
			continue
		}
		hasToken := false
		for name, coeff := range form.coeff {
			if coeff == 0 {
				continue
			}
			if name == "image_count" || name == "len" {
				// Count and context length are not independently priced token
				// items; a value proportional to them cannot be bounded as a
				// Token unit price.
				return nil, false
			}
			if _, ok := chatTokenVarItems[name]; ok {
				hasToken = true
				continue
			}
			if field, isUsage := strings.CutPrefix(name, "u:"); isUsage {
				schema, exists := usageSchema[field]
				if !exists {
					return nil, false
				}
				if strings.EqualFold(strings.TrimSpace(schema.Unit), "token") {
					hasToken = true
					continue
				}
				// Non-token usage dimensions are not constrained by the Token
				// unit price policy, but they still contribute to the request
				// total; leave them out of the token item bounds.
				continue
			}
			return nil, false
		}
		if !hasToken && form.constant != 0 {
			// A non-zero constant with no token term cannot be proven to be a
			// finite, bounded per-million-token price.
			return nil, false
		}
		for name, coeff := range form.coeff {
			if coeff == 0 {
				continue
			}
			item := ""
			value := coeff
			if mapped, ok := chatTokenVarItems[name]; ok {
				item = mapped
			} else if field, ok := strings.CutPrefix(name, "u:"); ok {
				schema := usageSchema[field]
				if !strings.EqualFold(strings.TrimSpace(schema.Unit), "token") {
					continue
				}
				item = "task_token:" + strings.TrimSpace(field)
				value = coeff * 1_000_000
			}
			if item == "" {
				continue
			}
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return nil, false
			}
			rangeValue, exists := items[item]
			if !exists {
				items[item] = TokenPriceRange{Min: value, Max: value}
				continue
			}
			rangeValue.Min = math.Min(rangeValue.Min, value)
			rangeValue.Max = math.Max(rangeValue.Max, value)
			items[item] = rangeValue
		}
	}
	// Items that are reachable in some branches but absent from another branch
	// (including free branches) can reach zero.
	for _, form := range forms {
		if form.requestFixed {
			continue
		}
		for item := range items {
			if _, ok := coeffForItem(form, item, usageSchema); !ok {
				r := items[item]
				if r.Min > 0 {
					r.Min = 0
					items[item] = r
				}
			}
		}
	}
	return items, true
}

func coeffForItem(form linearForm, item string, usageSchema map[string]pluginkit.UsageFieldSchema) (float64, bool) {
	for name, coeff := range form.coeff {
		if mapped, ok := chatTokenVarItems[name]; ok && mapped == item {
			return coeff, true
		}
		if field, ok := strings.CutPrefix(name, "u:"); ok {
			if "task_token:"+strings.TrimSpace(field) == item && strings.EqualFold(strings.TrimSpace(usageSchema[field].Unit), "token") {
				return coeff * 1_000_000, true
			}
		}
	}
	return 0, false
}

func evalLinearForms(node ast.Node, usageSchema map[string]pluginkit.UsageFieldSchema) ([]linearForm, bool) {
	if node == nil {
		return nil, false
	}
	switch n := node.(type) {
	case *ast.IntegerNode:
		return []linearForm{{constant: float64(n.Value)}}, true
	case *ast.FloatNode:
		return []linearForm{{constant: n.Value}}, true
	case *ast.IdentifierNode:
		if _, ok := chatTokenVarItems[n.Value]; ok {
			return []linearForm{{coeff: map[string]float64{n.Value: 1}}}, true
		}
		switch n.Value {
		case "image_count", "len":
			return []linearForm{{coeff: map[string]float64{n.Value: 1}}}, true
		default:
			return nil, false
		}
	case *ast.UnaryNode:
		inner, ok := evalLinearForms(n.Node, usageSchema)
		if !ok {
			return nil, false
		}
		switch n.Operator {
		case "+":
			return inner, true
		case "-":
			return scaleForms(inner, -1)
		default:
			return nil, false
		}
	case *ast.BinaryNode:
		return evalBinaryForms(n, usageSchema)
	case *ast.ConditionalNode:
		left, ok := evalLinearForms(n.Exp1, usageSchema)
		if !ok {
			return nil, false
		}
		right, ok := evalLinearForms(n.Exp2, usageSchema)
		if !ok {
			return nil, false
		}
		return append(left, right...), true
	case *ast.CallNode:
		return evalCallForms(n.Callee, n.Arguments, usageSchema)
	case *ast.BuiltinNode:
		return evalCallForms(&ast.IdentifierNode{Value: n.Name}, n.Arguments, usageSchema)
	default:
		return nil, false
	}
}

func evalBinaryForms(n *ast.BinaryNode, usageSchema map[string]pluginkit.UsageFieldSchema) ([]linearForm, bool) {
	switch n.Operator {
	case "+", "-":
		left, ok := evalLinearForms(n.Left, usageSchema)
		if !ok {
			return nil, false
		}
		right, ok := evalLinearForms(n.Right, usageSchema)
		if !ok {
			return nil, false
		}
		out := make([]linearForm, 0, len(left)*len(right))
		for _, l := range left {
			for _, r := range right {
				if l.requestFixed || r.requestFixed {
					return nil, false
				}
				merged := cloneForm(l)
				if n.Operator == "-" {
					r = negateForm(r)
				}
				merged.constant += r.constant
				for k, v := range r.coeff {
					merged.coeff[k] += v
					if merged.coeff[k] == 0 {
						delete(merged.coeff, k)
					}
				}
				out = append(out, merged)
			}
		}
		return out, true
	case "*", "/":
		if constVal, ok := evalConstant(n.Right, usageSchema); ok {
			left, ok := evalLinearForms(n.Left, usageSchema)
			if !ok {
				return nil, false
			}
			if n.Operator == "/" {
				if constVal == 0 {
					return nil, false
				}
				constVal = 1 / constVal
			}
			return scaleForms(left, constVal)
		}
		if n.Operator == "*" {
			if constVal, ok := evalConstant(n.Left, usageSchema); ok {
				right, ok := evalLinearForms(n.Right, usageSchema)
				if !ok {
					return nil, false
				}
				return scaleForms(right, constVal)
			}
		}
		return nil, false
	default:
		return nil, false
	}
}

func evalCallForms(callee ast.Node, args []ast.Node, usageSchema map[string]pluginkit.UsageFieldSchema) ([]linearForm, bool) {
	name := ""
	switch c := callee.(type) {
	case *ast.IdentifierNode:
		name = c.Value
	case *ast.BuiltinNode:
		name = c.Name
	default:
		return nil, false
	}
	switch name {
	case "tier":
		if len(args) < 2 {
			return nil, false
		}
		return evalLinearForms(args[len(args)-1], usageSchema)
	case "fixed":
		if len(args) != 1 {
			return nil, false
		}
		value, ok := evalConstant(args[0], usageSchema)
		if !ok || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return nil, false
		}
		return []linearForm{{requestFixed: true, constant: value}}, true
	case "max", "min":
		var out []linearForm
		for _, arg := range args {
			forms, ok := evalLinearForms(arg, usageSchema)
			if !ok {
				return nil, false
			}
			out = append(out, forms...)
		}
		return out, len(out) > 0
	case "ceil", "floor", "abs":
		if len(args) != 1 {
			return nil, false
		}
		value, ok := evalConstant(args[0], usageSchema)
		if !ok {
			return nil, false
		}
		switch name {
		case "ceil":
			value = math.Ceil(value)
		case "floor":
			value = math.Floor(value)
		case "abs":
			value = math.Abs(value)
		}
		return []linearForm{{constant: value}}, true
	case "_trace", "_trace_int":
		if len(args) < 2 {
			return nil, false
		}
		multiplier, ok := evalConstant(args[len(args)-1], usageSchema)
		if !ok {
			return nil, false
		}
		return []linearForm{{constant: multiplier}, {constant: 1}}, true
	case "u":
		if len(args) != 1 {
			return nil, false
		}
		literal, ok := args[0].(*ast.StringNode)
		if !ok {
			return nil, false
		}
		field := strings.TrimSpace(literal.Value)
		if field == "" {
			return nil, false
		}
		if _, exists := usageSchema[field]; !exists {
			return nil, false
		}
		return []linearForm{{coeff: map[string]float64{"u:" + field: 1}}}, true
	default:
		return nil, false
	}
}

func evalConstant(node ast.Node, usageSchema map[string]pluginkit.UsageFieldSchema) (float64, bool) {
	forms, ok := evalLinearForms(node, usageSchema)
	if !ok || len(forms) != 1 {
		return 0, false
	}
	form := forms[0]
	if form.requestFixed || len(form.coeff) > 0 {
		return 0, false
	}
	if math.IsNaN(form.constant) || math.IsInf(form.constant, 0) {
		return 0, false
	}
	return form.constant, true
}

func cloneForm(form linearForm) linearForm {
	out := linearForm{constant: form.constant, requestFixed: form.requestFixed}
	if len(form.coeff) > 0 {
		out.coeff = make(map[string]float64, len(form.coeff))
		for k, v := range form.coeff {
			out.coeff[k] = v
		}
	}
	return out
}

func negateForm(form linearForm) linearForm {
	out := cloneForm(form)
	out.constant = -out.constant
	for k, v := range out.coeff {
		out.coeff[k] = -v
	}
	return out
}

func scaleForms(forms []linearForm, factor float64) ([]linearForm, bool) {
	if math.IsNaN(factor) || math.IsInf(factor, 0) {
		return nil, false
	}
	out := make([]linearForm, 0, len(forms))
	for _, form := range forms {
		scaled := cloneForm(form)
		scaled.constant *= factor
		for k, v := range scaled.coeff {
			scaled.coeff[k] = v * factor
		}
		out = append(out, scaled)
	}
	return out, true
}

// SortedTokenPriceItems returns the item names of a bound map in stable order.
func SortedTokenPriceItems(items map[string]TokenPriceRange) []string {
	keys := make([]string, 0, len(items))
	for key := range items {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
