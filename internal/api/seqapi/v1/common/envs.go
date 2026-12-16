package common

import (
	"slices"
	"strconv"
	"strings"
)

func SortEnvs(envs []string) {
	slices.SortStableFunc(envs, func(a, b string) int {
		isDigit := func(b byte) bool {
			return b >= '0' && b <= '9'
		}
		splitNum := func(s string) (int, string) {
			i := 0
			for i < len(s) && isDigit(s[i]) {
				i++
			}
			n, _ := strconv.Atoi(s[:i])
			return n, s[i:]
		}

		for a != "" && b != "" {
			if isDigit(a[0]) && isDigit(b[0]) {
				na, ra := splitNum(a)
				nb, rb := splitNum(b)
				if na != nb {
					return na - nb
				}
				a, b = ra, rb
				continue
			}
			if a[0] != b[0] {
				return strings.Compare(a, b)
			}
			a, b = a[1:], b[1:]
		}
		return len(a) - len(b)
	})
}
