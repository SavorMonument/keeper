package mslice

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
