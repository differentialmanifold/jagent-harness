package harness

type obj = map[string]any

func str(v obj, k string) string { s, _ := v[k].(string); return s }

func asInt(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func stringsFrom(v any) []string {
	out := []string{}
	if a, ok := v.([]any); ok {
		for _, n := range a {
			if s, ok := n.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
