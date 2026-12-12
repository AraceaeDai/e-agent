package policy

import (
	"encoding/json"
	"strings"
	"sync"
)

const defaultLoopThreshold = 3

// LoopDetector tracks consecutive identical tool invocations to detect repetitive doom loops.
// LoopDetector is safe for concurrent use.
type LoopDetector struct {
	mu        sync.Mutex
	threshold int
	lastTool  string
	lastArgs  string
	count     int
}

// NewLoopDetector creates a LoopDetector that triggers when the same tool and canonicalized
// arguments are invoked threshold times consecutively. If threshold <= 0, it defaults to 3.
func NewLoopDetector(threshold int) *LoopDetector {
	if threshold <= 0 {
		threshold = defaultLoopThreshold
	}
	return &LoopDetector{
		threshold: threshold,
	}
}

// Record logs a tool invocation and returns the consecutive repeat count and whether
// the count has reached or exceeded the configured threshold.
func (d *LoopDetector) Record(toolName, rawArgs string) (count int, triggered bool) {
	if d == nil {
		return 0, false
	}
	canonical := canonicalizeArgs(rawArgs)

	d.mu.Lock()
	defer d.mu.Unlock()

	threshold := d.threshold
	if threshold <= 0 {
		threshold = defaultLoopThreshold
	}

	if d.count > 0 && d.lastTool == toolName && d.lastArgs == canonical {
		d.count++
	} else {
		d.lastTool = toolName
		d.lastArgs = canonical
		d.count = 1
	}
	return d.count, d.count >= threshold
}

// Reset clears any tracked consecutive invocation state.
func (d *LoopDetector) Reset() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastTool = ""
	d.lastArgs = ""
	d.count = 0
}

func canonicalizeArgs(rawArgs string) string {
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed == "" {
		return ""
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
		if b, err := json.Marshal(parsed); err == nil {
			return string(b)
		}
	}
	return trimmed
}
