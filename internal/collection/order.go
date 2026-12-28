package collection

import (
	"cmp"
	"slices"
	"strings"
)

// Order uses the persisted sort identifiers. Entry order preserves the
// order from each input's directory walk or archive.
type Order int

const (
	Natural Order = iota
	Simple
	Entry
)

func (o Order) String() string {
	switch o {
	case Simple:
		return "Simple"
	case Entry:
		return "Entry order"
	default:
		return "Natural"
	}
}

func (o Order) Sort(paths []ImagePath) {
	switch o {
	case Simple:
		slices.SortFunc(paths, func(a, b ImagePath) int {
			if n := strings.Compare(a.Path, b.Path); n != 0 {
				return n
			}
			return cmp.Compare(a.EntryNumber, b.EntryNumber)
		})
	case Entry:
	default:
		NaturalOrder(paths)
	}
}

// NaturalOrder compares ASCII digit runs as numbers and everything else
// bytewise. Equal numbers with different padding are ordered by the full
// spelling only after the remaining text and numbers have been compared.
// Physical order disambiguates repeated names in an archive.
func NaturalOrder(paths []ImagePath) {
	if len(paths) < 2 {
		return
	}
	skip := sharedPrefix(paths)
	slices.SortFunc(paths, func(a, b ImagePath) int {
		if order := compareNames(a.Path[skip:], b.Path[skip:]); order != 0 {
			return order
		}
		return cmp.Compare(a.EntryNumber, b.EntryNumber)
	})
}

// Avoid comparing a long folder or archive path for every pair. Never cut
// through a number: dropping "10" from "102" and "1002" would make them tie.
func sharedPrefix(paths []ImagePath) int {
	prefix := paths[0].Path
	for i := 1; i < len(paths); i++ {
		path := paths[i].Path
		if strings.HasPrefix(path, prefix) {
			continue
		}
		n := 0
		for n < len(path) && n < len(prefix) && path[n] == prefix[n] {
			n++
		}
		if n == 0 {
			return 0
		}
		prefix = prefix[:n]
	}
	n := len(prefix)
	for n > 0 && digit(prefix[n-1]) {
		n--
	}
	return n
}

func digit(c byte) bool { return '0' <= c && c <= '9' }

// number returns the significant digits and advances past all padding.
// Comparing length and then bytes works even when the number exceeds uint64.
func number(s string) (string, string) {
	i := 0
	for i < len(s) && s[i] == '0' {
		i++
	}
	j := i
	for j < len(s) && digit(s[j]) {
		j++
	}
	return s[i:j], s[j:]
}

func compareNames(left, right string) int {
	a, b := left, right
	for len(a) > 0 && len(b) > 0 {
		if digit(a[0]) && digit(b[0]) {
			var na, nb string
			na, a = number(a)
			nb, b = number(b)
			if len(na) != len(nb) {
				return len(na) - len(nb)
			}
			if na != nb {
				return strings.Compare(na, nb)
			}
			continue
		}
		if a[0] != b[0] {
			return int(a[0]) - int(b[0])
		}
		a, b = a[1:], b[1:]
	}
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(left, right)
}
