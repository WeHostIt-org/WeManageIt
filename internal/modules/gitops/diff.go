package gitops

import (
	"fmt"
	"strings"
)

const (
	diffContext = 2
	maxDiffCost = 4_000_000 // LCS table cells; larger changes are summarized
)

// lineDiff renders a compact line diff: "+ " added, "- " removed, "  " context, "…" skipped.
func lineDiff(before, after string) string {
	a, b := lines(before), lines(after)
	if len(a)*len(b) > maxDiffCost {
		return fmt.Sprintf("… %d lines replaced by %d lines (too large to compare line by line)\n", len(a), len(b))
	}
	// lcs[i][j] is the common-subsequence length of a[i:] and b[j:].
	lcs := make([][]int32, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	type row struct {
		op   byte
		text string
	}
	rows := []row{}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			rows = append(rows, row{' ', a[i]})
			i++
			j++
		case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
			rows = append(rows, row{'-', a[i]})
			i++
		default:
			rows = append(rows, row{'+', b[j]})
			j++
		}
	}
	keep := make([]bool, len(rows))
	for n, r := range rows {
		if r.op != ' ' {
			for k := max(0, n-diffContext); k <= min(len(rows)-1, n+diffContext); k++ {
				keep[k] = true
			}
		}
	}
	var out strings.Builder
	skipped := false
	for n, r := range rows {
		if !keep[n] {
			if !skipped {
				out.WriteString("…\n")
			}
			skipped = true
			continue
		}
		skipped = false
		out.WriteByte(r.op)
		out.WriteByte(' ')
		out.WriteString(r.text)
		out.WriteByte('\n')
	}
	return out.String()
}
func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(s, "\r\n", "\n"), "\n"), "\n")
}
