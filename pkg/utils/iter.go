package utils

import (
	"iter"
	"slices"
)

func EmptySeq[T any]() iter.Seq[T] {
	return func(func(T) bool) {}
}

func Count[T any](seq iter.Seq[T]) int {
	n := 0
	for range seq {
		n++
	}

	return n
}

func Count2[K, V any](seq iter.Seq2[K, V]) int {
	n := 0
	for range seq {
		n++
	}

	return n
}

func IterOn[T any](values ...T) iter.Seq[T] {
	return slices.Values(values)
}

func SeqContains[T comparable](seq iter.Seq[T], value T) bool {
	for v := range seq {
		if v == value {
			return true
		}
	}

	return false
}

// ValuesPtr returns an iterator over the pointers to the values in the given slice.
// This allows iterating over the values without copying them.
func ValuesPtr[T any](values []T) iter.Seq[*T] {
	return func(yield func(*T) bool) {
		for i := range values {
			if !yield(&values[i]) {
				return
			}
		}
	}
}
