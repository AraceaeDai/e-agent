package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

const (
	minProtocolVersion    = "2024-11-05"
	clientProtocolVersion = "2025-03-26"
	stderrBufferLimit     = 4096
)

type rpc func(context.Context, string, tool.Args) (tool.Args, error)

type boundedBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if b.max <= 0 {
		return n, nil
	}
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		return n, nil
	}
	if excess := len(b.buf) + len(p) - b.max; excess > 0 {
		b.buf = append(b.buf[:0], b.buf[excess:]...)
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.buf))
}

func supportedProtocolVersion(v any) bool {
	s, ok := v.(string)
	if !ok || len(s) != len(minProtocolVersion) {
		return false
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil || t.Format("2006-01-02") != s {
		return false
	}
	return s >= minProtocolVersion
}

func handshake(ctx context.Context, send rpc) error {
	v, e := send(ctx, "initialize", tool.Args{
		"protocolVersion": clientProtocolVersion,
		"capabilities":    tool.Args{},
		"clientInfo":      tool.Args{"name": "eagent", "version": "1"},
	})
	if e != nil {
		return e
	}
	if !supportedProtocolVersion(v["protocolVersion"]) {
		return errors.New("unsupported MCP version")
	}
	_, e = send(ctx, "notifications/initialized", tool.Args{})
	return e
}

func discover(ctx context.Context, r tool.Registry, name string, send rpc) error {
	p := tool.Args{}
	batch := tool.Registry{}
	for page := 0; page < 100; page++ {
		v, e := send(ctx, "tools/list", p)
		if e != nil {
			return e
		}
		xs, ok := v["tools"].([]any)
		if !ok {
			return errors.New("invalid tools list")
		}
		for _, x := range xs {
			t, _ := x.(tool.Args)
			n, _ := t["name"].(string)
			s, _ := t["inputSchema"].(tool.Args)
			if n == "" || s == nil {
				return errors.New("invalid MCP tool")
			}
			key := name + "__" + n
			if _, ok := r[key]; ok {
				return errors.New("duplicate " + key)
			}
			desc, _ := t["description"].(string)
			e = batch.Add(key, tool.Tool{Source: name, Description: desc, Schema: s, Risk: true, Untrusted: true, Run: func(ctx context.Context, args tool.Args) (string, error) {
				v, e := send(ctx, "tools/call", tool.Args{"name": n, "arguments": args})
				if e != nil {
					return "", e
				}
				if v["isError"] == true {
					return "", errors.New(wirefmt.Clip(wirefmt.Encode(v)))
				}
				return wirefmt.Clip(wirefmt.Encode(v)), nil
			}})
			if e != nil {
				return e
			}
		}
		cursor, _ := v["nextCursor"].(string)
		if cursor == "" {
			for k, t := range batch {
				r[k] = t
			}
			return nil
		}
		p["cursor"] = cursor
	}
	return errors.New("too many pages")
}

func Connect(registry tool.Registry, config string) (func(), error) {
	noop := func() {}
	servers, err := ParseConfig(config)
	if err != nil {
		return noop, err
	}
	return connectServers(registry, "", servers)
}

func ConnectProject(registry tool.Registry, root, envConfig string) (func(), error) {
	var raw string
	if root != "" {
		var err error
		raw, err = fileio.Read(root, ".mcp.json")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return func() {}, fmt.Errorf(".mcp.json: %w", err)
		}
		if err == nil && raw == "" {
			return func() {}, errors.New(".mcp.json: empty config")
		}
	}
	return ConnectConfigured(registry, root, envConfig, raw)
}

// ConnectConfigured uses the already checked project configuration, if any.
func ConnectConfigured(registry tool.Registry, root, envConfig, projectConfig string) (func(), error) {
	noop := func() {}
	servers := map[string]ServerConfig{}
	if projectConfig != "" {
		parsed, err := ParseConfig(projectConfig)
		if err != nil {
			return noop, fmt.Errorf(".mcp.json: %w", err)
		}
		servers = parsed
	}
	if strings.TrimSpace(envConfig) != "" {
		parsed, err := ParseConfig(envConfig)
		if err != nil {
			return noop, err
		}
		for k, v := range parsed {
			servers[k] = v
		}
	}
	if len(servers) == 0 {
		return noop, nil
	}
	return connectServers(registry, root, servers)
}

func connectServers(registry tool.Registry, root string, servers map[string]ServerConfig) (func(), error) {
	var stops []func()
	closeAll := func() {
		for _, f := range stops {
			f()
		}
	}
	if len(servers) == 0 {
		return closeAll, nil
	}
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		srv := servers[name]
		if strings.TrimSpace(srv.Command) == "" {
			closeAll()
			return closeAll, errors.New("missing server command")
		}
		dir, e := resolveServerCwd(root, srv.Cwd)
		if e != nil {
			closeAll()
			return closeAll, e
		}
		cmd := exec.Command(srv.Command, srv.Args...)
		if dir != "" {
			cmd.Dir = dir
		}
		if len(srv.Env) > 0 {
			env := append([]string(nil), os.Environ()...)
			keys := make([]string, 0, len(srv.Env))
			for k := range srv.Env {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				env = append(env, k+"="+srv.Env[k])
			}
			cmd.Env = env
		}
		cmd.WaitDelay = time.Second
		stderr := &boundedBuffer{max: stderrBufferLimit}
		cmd.Stderr = stderr
		in, e := cmd.StdinPipe()
		if e != nil {
			closeAll()
			return closeAll, e
		}
		out, e := cmd.StdoutPipe()
		if e != nil {
			_ = in.Close()
			closeAll()
			return closeAll, e
		}
		if e = cmd.Start(); e != nil {
			_ = in.Close()
			_ = out.Close()
			closeAll()
			return closeAll, e
		}
		var stopOnce sync.Once
		stop := func() {
			stopOnce.Do(func() {
				_ = in.Close()
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				_ = cmd.Wait()
			})
		}
		stops = append(stops, stop)
		send := wire(in, out, stop)
		ctx := context.Background()
		if e = handshake(ctx, send); e != nil {
			closeAll()
			if msg := stderr.String(); msg != "" {
				return closeAll, fmt.Errorf("%w (stderr: %s)", e, wirefmt.ClipLimit(msg, 512))
			}
			return closeAll, e
		}
		if e = discover(ctx, registry, name, send); e != nil {
			closeAll()
			if msg := stderr.String(); msg != "" {
				return closeAll, fmt.Errorf("%w (stderr: %s)", e, wirefmt.ClipLimit(msg, 512))
			}
			return closeAll, e
		}
	}
	return closeAll, nil
}

// Calls are serialized by mu. A failed transport is retired, never retried.
func wire(w io.Writer, r io.Reader, stop func()) rpc {
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, 4<<20)
	var mu sync.Mutex
	var stopOnce sync.Once
	shutdown := func() {
		stopOnce.Do(func() {
			if stop != nil {
				stop()
			}
		})
	}
	id := 0
	dead := false
	return func(ctx context.Context, method string, p tool.Args) (tool.Args, error) {
		mu.Lock()
		defer mu.Unlock()
		if dead {
			return nil, errors.New("MCP disconnected")
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		msg := tool.Args{"jsonrpc": "2.0", "method": method, "params": p}
		notify := strings.HasPrefix(method, "notifications/")
		seq := 0
		if !notify {
			id++
			seq = id
			msg["id"] = seq
		}
		type result struct {
			v tool.Args
			e error
		}
		done := make(chan result, 1)
		go func() {
			if json.NewEncoder(w).Encode(msg) == nil {
				if notify {
					done <- result{}
					return
				}
				for scan.Scan() {
					line := bytes.TrimSpace(scan.Bytes())
					if len(line) == 0 {
						continue
					}
					var resp struct {
						ID     int
						Result tool.Args
						Error  tool.Args
						Method string
					}
					if json.Unmarshal(line, &resp) != nil {
						break
					}
					if resp.Method != "" && resp.ID == 0 {
						continue
					}
					if resp.ID != seq {
						break
					}
					if resp.Error != nil {
						done <- result{nil, errors.New("MCP protocol error: " + wirefmt.Clip(wirefmt.Encode(resp.Error)))}
						return
					}
					if resp.Result != nil {
						done <- result{resp.Result, nil}
						return
					}
					break
				}
			}
			done <- result{nil, io.EOF}
		}()
		ctx, c := context.WithTimeout(ctx, 30*time.Second)
		defer c()
		select {
		case x := <-done:
			if x.e != io.EOF {
				return x.v, x.e
			}
		case <-ctx.Done():
		}
		dead = true
		shutdown()
		return nil, errors.New("MCP disconnected, cancelled or timed out; outcome unknown")
	}
}
