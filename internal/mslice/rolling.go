package mslice

type RollingSlice[T comparable] struct {
	slice []T
	size  int
	index int
}

func NewRollingSlice[T comparable](size int) *RollingSlice[T] {
	return &RollingSlice[T]{
		slice: make([]T, 0, size),
		size:  size,
		index: 0,
	}
}

func (rs *RollingSlice[T]) Add(item T) {
	if len(rs.slice) < rs.size {
		rs.slice = append(rs.slice, item)
	} else {
		rs.slice[rs.index] = item
	}
	rs.index = (rs.index + 1) % rs.size
}

func (rs *RollingSlice[T]) Count(target T) int {
	count := 0
	for _, v := range rs.slice {
		if v == target {
			count++
		}
	}
	return count
}
