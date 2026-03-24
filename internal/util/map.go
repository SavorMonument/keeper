package util

import (
	"encoding/json"
	"fmt"
)

func MapDiff[T comparable, U any](a, b map[T]U) map[T]U {
	diff := make(map[T]U)
	for key, value := range a {
		if _, exists := b[key]; !exists {
			diff[key] = value
		}
	}
	return diff
}

func MapIntersection[T comparable, U any](a, b map[T]U) map[T]U {
	intersection := make(map[T]U)
	for key, value := range a {
		if _, exists := b[key]; exists {
			intersection[key] = value
		}
	}
	return intersection
}

func MapInt(m map[string]any, key string) (int, error) {
	v, ok := m[key]
	if !ok {
		return 0, fmt.Errorf("missing key %q", key)
	}
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, fmt.Errorf("key %q: %v", key, err)
		}
		return int(i), nil
	case float64:
		return int(n), nil
	case int:
		return n, nil
	default:
		return 0, fmt.Errorf("key %q: unexpected type %T", key, v)
	}
}

func MapInt64(m map[string]any, key string) (int64, error) {
	v, ok := m[key]
	if !ok {
		return 0, fmt.Errorf("missing key %q", key)
	}
	switch n := v.(type) {
	case json.Number:
		return n.Int64()
	case float64:
		return int64(n), nil
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	default:
		return 0, fmt.Errorf("key %q: unexpected type %T", key, v)
	}
}

func MapBool(m map[string]any, key string) (bool, error) {
	v, ok := m[key]
	if !ok {
		return false, fmt.Errorf("missing key %q", key)
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("key %q: expected bool, got %T", key, v)
	}
	return b, nil
}

func MapFloat64(m map[string]any, key string) (float64, error) {
	v, ok := m[key]
	if !ok {
		return 0, fmt.Errorf("missing key %q", key)
	}
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		if err != nil {
			return 0, fmt.Errorf("key %q: %v", key, err)
		}
		return f, nil
	case float64:
		return n, nil
	case int:
		return float64(n), nil
	default:
		return 0, fmt.Errorf("key %q: unexpected type %T", key, v)
	}
}

func MapStringSlice(m map[string]any, key string) ([]string, error) {
	v, ok := m[key]
	if !ok {
		return nil, fmt.Errorf("missing key %q", key)
	}
	slice, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("key %q: expected []any, got %T", key, v)
	}
	result := make([]string, len(slice))
	for i, item := range slice {
		str, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("key %q: expected string at index %d, got %T", key, i, item)
		}
		result[i] = str
	}
	return result, nil
}
