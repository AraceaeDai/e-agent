package shell

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

const (
	maxStream  = 4 << 20
	maxOutputs = 4
)

type commandCapture struct {
	mu             sync.Mutex
	stdout, stderr strings.Builder
}

func (c *commandCapture) append(stream, chunk string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := &c.stdout
	if stream == "stderr" {
		b = &c.stderr
	}
	b.WriteString(chunk[:min(len(chunk), maxStream+1-b.Len())])
}

type cachedOutput struct {
	id, session, stdout, stderr string
}

type outputCache struct {
	mu      sync.Mutex
	entries [maxOutputs]cachedOutput
	next    int
}

func (c *outputCache) save(session, result string, capture *commandCapture) string {
	if capture.stdout.Len() <= wirefmt.ClipBytes && capture.stderr.Len() <= wirefmt.ClipBytes {
		return result
	}
	var reply map[string]any
	if json.Unmarshal([]byte(result), &reply) != nil || reply == nil {
		return result
	}
	entry := cachedOutput{id: rand.Text(), session: session}
	retain := func(stream, text string) string {
		if len(text) > maxStream {
			reply[stream+"_capped"] = true
			end := maxStream
			for end > 0 && !utf8.RuneStart(text[end]) {
				end--
			}
			text = text[:end]
		}
		reply[stream+"_bytes"] = len(text)
		return text
	}
	entry.stdout = retain("stdout", capture.stdout.String())
	entry.stderr = retain("stderr", capture.stderr.String())
	c.mu.Lock()
	c.entries[c.next] = entry
	c.next = (c.next + 1) % len(c.entries)
	c.mu.Unlock()
	reply["output_id"] = entry.id
	reply["read_more"] = "Use read_output with output_id, stream and byte offset"
	return wirefmt.Encode(reply)
}

func (c *outputCache) read(ctx context.Context, p tool.Args) (string, error) {
	id := p["output_id"].(string)
	stream, _ := p["stream"].(string)
	if stream == "" {
		stream = "stdout"
	}
	if stream != "stdout" && stream != "stderr" {
		return "", errors.New("expected stdout or stderr")
	}
	c.mu.Lock()
	var entry cachedOutput
	for _, e := range c.entries {
		if e.id == id && e.session == tool.SessionID(ctx) {
			entry = e
			break
		}
	}
	c.mu.Unlock()
	if entry.id == "" {
		return "", errors.New("unknown or expired output_id")
	}
	s := entry.stdout
	if stream == "stderr" {
		s = entry.stderr
	}
	offset, limit := 0, wirefmt.ClipBytes
	if v, ok := p["offset"].(float64); ok {
		offset = int(v)
	}
	if v, ok := p["limit"].(float64); ok {
		limit = int(v)
	}
	if offset < 0 || offset > len(s) || limit < 1 || limit > wirefmt.ClipBytes {
		return "", errors.New("invalid byte offset or limit (1..16000)")
	}
	if offset < len(s) && !utf8.RuneStart(s[offset]) {
		return "", errors.New("offset splits a UTF-8 character")
	}
	end := min(offset+limit, len(s))
	for end < len(s) && end > offset && !utf8.RuneStart(s[end]) {
		end--
	}
	if end == offset && offset < len(s) {
		return "", errors.New("increase limit to fit a UTF-8 character")
	}
	return wirefmt.Encode(tool.Args{"text": s[offset:end], "next_offset": end, "eof": end == len(s)}), nil
}
