package util

import (
	"reflect"
	"testing"
)

func TestRollingSlice_AddLenAndCount(t *testing.T) {
	rs := NewRollingSlice[int](3)

	rs.Add(1)
	rs.Add(2)
	rs.Add(1)

	if got := rs.Len(); got != 3 {
		t.Fatalf("Len() = %d, want 3", got)
	}
	if got := rs.Count(1); got != 2 {
		t.Fatalf("Count(1) = %d, want 2", got)
	}
	if got := rs.Count(2); got != 1 {
		t.Fatalf("Count(2) = %d, want 1", got)
	}
	if got := rs.Count(9); got != 0 {
		t.Fatalf("Count(9) = %d, want 0", got)
	}
}

func TestRollingSlice_AsSliceBeforeFull(t *testing.T) {
	rs := NewRollingSlice[int](5)

	rs.Add(10)
	rs.Add(20)
	rs.Add(30)

	want := []int{10, 20, 30}
	got := rs.AsSlice()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AsSlice() = %v, want %v", got, want)
	}
}

func TestRollingSlice_AsSliceAfterWrap(t *testing.T) {
	rs := NewRollingSlice[int](3)

	rs.Add(1)
	rs.Add(2)
	rs.Add(3)
	rs.Add(4)

	want := []int{2, 3, 4}
	got := rs.AsSlice()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AsSlice() = %v, want %v", got, want)
	}

	if got := rs.Len(); got != 3 {
		t.Fatalf("Len() = %d, want 3", got)
	}
	if got := rs.Count(1); got != 0 {
		t.Fatalf("Count(1) = %d, want 0", got)
	}
	if got := rs.Count(4); got != 1 {
		t.Fatalf("Count(4) = %d, want 1", got)
	}
}

func TestRollingSlice_AsSliceAfterMultipleWraps(t *testing.T) {
	rs := NewRollingSlice[string](3)

	rs.Add("a")
	rs.Add("b")
	rs.Add("c")
	rs.Add("d")
	rs.Add("e")

	want := []string{"c", "d", "e"}
	got := rs.AsSlice()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AsSlice() = %v, want %v", got, want)
	}
}
