package codepoints

import (
	"iter"
	"slices"
	"sort"
)

type Range struct {
	First rune
	Last  rune
}

// Set stores sorted, disjoint ranges of Unicode codepoints.
type Set []Range

// New sorts characters in place and merges adjacent and duplicate codepoints.
func New(characters []rune) Set {
	slices.Sort(characters)
	result := make(Set, 0)
	for _, r := range characters {
		if len(result) > 0 {
			last := &result[len(result)-1]
			if r <= last.Last+1 {
				last.Last = max(last.Last, r)
				continue
			}
		}
		result = append(result, Range{First: r, Last: r})
	}
	return result
}

func (s Set) Count() int {
	count := 0
	for _, span := range s {
		count += int(span.Last-span.First) + 1
	}
	return count
}

func (s Set) Contains(r rune) bool {
	i := sort.Search(len(s), func(i int) bool { return s[i].Last >= r })
	return i < len(s) && s[i].First <= r
}

func (s Set) IntersectionCount(other Set) int {
	if len(s) == 0 || len(other) == 0 {
		return 0
	}
	start := other[0].First
	s = s[sort.Search(len(s), func(index int) bool { return s[index].Last >= start }):]
	total := 0
	for len(s) > 0 && len(other) > 0 {
		left, right := s[0], other[0]
		total += max(0, int(min(left.Last, right.Last)-max(left.First, right.First)+1))
		if left.Last <= right.Last {
			s = s[1:]
		}
		if right.Last <= left.Last {
			other = other[1:]
		}
	}
	return total
}

func (s Set) All() iter.Seq[rune] {
	return func(yield func(rune) bool) {
		for _, span := range s {
			for r := span.First; r <= span.Last; r++ {
				if !yield(r) {
					return
				}
			}
		}
	}
}
