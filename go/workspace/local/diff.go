package local

import (
	"fmt"
	"strings"
)

const (
	diffContextLines = 3
	maxLCSCells      = 1_000_000
)

type diffOpKind uint8

const (
	opEqual diffOpKind = iota
	opDelete
	opInsert
)

type diffOp struct {
	kind   diffOpKind
	text   string
	oldIdx int
	newIdx int
}

// unifiedDiff renders a standard unified diff between oldContent and newContent.
// When existed is false, it emits a new-file diff against /dev/null.
func unifiedDiff(displayPath, oldContent, newContent string, existed bool) string {
	var b strings.Builder
	if !existed {
		fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n", displayPath)
		newLines := splitDiffLines(newContent)
		if len(newLines) == 0 {
			b.WriteString("@@ -0,0 +0,0 @@\n")
			return b.String()
		}
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(newLines))
		for _, line := range newLines {
			b.WriteByte('+')
			b.WriteString(line)
			b.WriteByte('\n')
		}
		return b.String()
	}

	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", displayPath, displayPath)
	if oldContent == newContent {
		return b.String()
	}

	oldLines := splitDiffLines(oldContent)
	newLines := splitDiffLines(newContent)
	ops := computeDiffOps(oldLines, newLines)

	hasChanges := false
	for _, op := range ops {
		if op.kind != opEqual {
			hasChanges = true
			break
		}
	}
	// Handle trailing-newline-only changes (e.g. "foo" -> "foo\n").
	if !hasChanges && len(oldLines) > 0 {
		last := len(oldLines) - 1
		ops = ops[:last]
		ops = append(ops,
			diffOp{kind: opDelete, text: oldLines[last], oldIdx: last, newIdx: last},
			diffOp{kind: opInsert, text: newLines[last], oldIdx: last + 1, newIdx: last},
		)
		hasChanges = true
	}
	if !hasChanges {
		return b.String()
	}

	writeHunks(&b, ops, diffContextLines)
	return b.String()
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if strings.HasSuffix(s, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func computeDiffOps(oldLines, newLines []string) []diffOp {
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}

	ops := make([]diffOp, 0, len(oldLines)+len(newLines))
	for i := 0; i < prefix; i++ {
		ops = append(ops, diffOp{kind: opEqual, text: oldLines[i], oldIdx: i, newIdx: i})
	}

	midOld := oldLines[prefix : len(oldLines)-suffix]
	midNew := newLines[prefix : len(newLines)-suffix]

	switch {
	case len(midOld) == 0:
		for j, line := range midNew {
			ops = append(ops, diffOp{kind: opInsert, text: line, oldIdx: prefix, newIdx: prefix + j})
		}
	case len(midNew) == 0:
		for i, line := range midOld {
			ops = append(ops, diffOp{kind: opDelete, text: line, oldIdx: prefix + i, newIdx: prefix})
		}
	case len(midOld)*len(midNew) <= maxLCSCells:
		ops = append(ops, lcsDiffOps(midOld, midNew, prefix)...)
	default:
		for i, line := range midOld {
			ops = append(ops, diffOp{kind: opDelete, text: line, oldIdx: prefix + i, newIdx: prefix})
		}
		for j, line := range midNew {
			ops = append(ops, diffOp{kind: opInsert, text: line, oldIdx: prefix + len(midOld), newIdx: prefix + j})
		}
	}

	oldOff := len(oldLines) - suffix
	newOff := len(newLines) - suffix
	for k := 0; k < suffix; k++ {
		ops = append(ops, diffOp{kind: opEqual, text: oldLines[oldOff+k], oldIdx: oldOff + k, newIdx: newOff + k})
	}
	return ops
}

func lcsDiffOps(midOld, midNew []string, offset int) []diffOp {
	m, n := len(midOld), len(midNew)
	cols := n + 1
	dp := make([]int, (m+1)*cols)
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if midOld[i] == midNew[j] {
				dp[i*cols+j] = dp[(i+1)*cols+(j+1)] + 1
			} else {
				down := dp[(i+1)*cols+j]
				right := dp[i*cols+(j+1)]
				if down >= right {
					dp[i*cols+j] = down
				} else {
					dp[i*cols+j] = right
				}
			}
		}
	}

	ops := make([]diffOp, 0, m+n)
	i, j := 0, 0
	for i < m || j < n {
		if i < m && j < n && midOld[i] == midNew[j] {
			ops = append(ops, diffOp{kind: opEqual, text: midOld[i], oldIdx: offset + i, newIdx: offset + j})
			i++
			j++
		} else if i < m && (j == n || dp[(i+1)*cols+j] >= dp[i*cols+(j+1)]) {
			ops = append(ops, diffOp{kind: opDelete, text: midOld[i], oldIdx: offset + i, newIdx: offset + j})
			i++
		} else {
			ops = append(ops, diffOp{kind: opInsert, text: midNew[j], oldIdx: offset + i, newIdx: offset + j})
			j++
		}
	}
	return ops
}

func writeHunks(b *strings.Builder, ops []diffOp, ctx int) {
	type span struct{ lo, hi int }
	var spans []span
	for idx, op := range ops {
		if op.kind == opEqual {
			continue
		}
		lo := max(0, idx-ctx)
		hi := min(len(ops), idx+ctx+1)
		if len(spans) > 0 && lo <= spans[len(spans)-1].hi {
			spans[len(spans)-1].hi = max(spans[len(spans)-1].hi, hi)
		} else {
			spans = append(spans, span{lo: lo, hi: hi})
		}
	}

	for _, sp := range spans {
		slice := ops[sp.lo:sp.hi]
		oldStart0 := slice[0].oldIdx
		newStart0 := slice[0].newIdx
		oldCount, newCount := 0, 0
		for _, op := range slice {
			switch op.kind {
			case opEqual:
				oldCount++
				newCount++
			case opDelete:
				oldCount++
			case opInsert:
				newCount++
			}
		}
		oldStart := oldStart0 + 1
		if oldCount == 0 {
			oldStart = oldStart0
		}
		newStart := newStart0 + 1
		if newCount == 0 {
			newStart = newStart0
		}
		fmt.Fprintf(b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for _, op := range slice {
			switch op.kind {
			case opEqual:
				b.WriteByte(' ')
			case opDelete:
				b.WriteByte('-')
			case opInsert:
				b.WriteByte('+')
			}
			b.WriteString(op.text)
			b.WriteByte('\n')
		}
	}
}
