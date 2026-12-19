package mcp

import (
	"encoding/base64"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var token = regexp.MustCompile("^[a-zA-Z0-9!#$%&'*+.^_`|~-]+$")
var unsafeValue = regexp.MustCompile(`[^\x20-\x7e]`)

func headerValue(s string) string {
	if unsafeValue.MatchString(s) || strings.TrimSpace(s) != s || strings.HasPrefix(s, "=?base64?") && strings.HasSuffix(s, "?=") {
		return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
	}
	return s
}

// Only direct chains of schema properties are valid header sources. Walk
// other branches as well so an invalid annotation excludes the entire tool.
func toolHeaders(t Tool, args map[string]any) (http.Header, error) {
	headers := http.Header{}
	headers.Set("Mcp-Name", headerValue(t.Name))
	seen := map[string]bool{}
	var visit func(any, any, bool, bool) error
	visit = func(schema, value any, reachable, present bool) error {
		switch node := schema.(type) {
		case []any:
			for _, item := range node {
				if err := visit(item, nil, false, false); err != nil {
					return err
				}
			}
		case map[string]any:
			if name, ok := node["x-mcp-header"]; ok {
				suffix, _ := name.(string)
				key := http.CanonicalHeaderKey("Mcp-Param-" + suffix)
				if !reachable || !token.MatchString(suffix) || seen[key] {
					return errors.New("invalid MCP header annotation")
				}
				seen[key] = true
				var text string
				var valid bool
				switch node["type"] {
				case "string":
					text, valid = value.(string)
				case "boolean":
					b, ok := value.(bool)
					valid = ok
					text = strconv.FormatBool(b)
				case "integer":
					n, ok := value.(float64)
					valid = ok && math.Trunc(n) == n && math.Abs(n) < 1<<53
					text = strconv.FormatInt(int64(n), 10)
				default:
					return errors.New("invalid MCP header type")
				}
				if present {
					if !valid {
						return errors.New("invalid MCP header argument")
					}
					headers.Set(key, headerValue(text))
				}
			}
			for key, child := range node {
				if key == "properties" {
					props, _ := child.(map[string]any)
					values, _ := value.(map[string]any)
					for name, sub := range props {
						arg, ok := values[name]
						if err := visit(sub, arg, reachable, ok); err != nil {
							return err
						}
					}
				} else if err := visit(child, nil, false, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if _, root := t.Schema["x-mcp-header"]; root {
		return nil, errors.New("invalid MCP root header")
	}
	return headers, visit(t.Schema, args, true, false)
}
