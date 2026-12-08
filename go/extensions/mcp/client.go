package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"eagent/internal/wirefmt"
	"eagent/sdk/tool"
)

type rpc func(context.Context, string, tool.Args) (tool.Args, error)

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
			e = batch.Add(key, tool.Tool{Source: name, Description: fmt.Sprint(t["description"]), Schema: s, Risk: true, Run: func(ctx context.Context, args tool.Args) (string, error) {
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
	var stops []func()
	closeAll := func() {
		for _, f := range stops {
			f()
		}
	}
	var servers map[string][]string
	if json.Unmarshal([]byte(config), &servers) != nil {
		return closeAll, errors.New("EAGENT_MCP expects JSON server to argv map")
	}
	for name, args := range servers {
		if len(args) == 0 {
			return closeAll, errors.New("missing server command")
		}
		cmd := exec.Command(args[0], args[1:]...)
		in, e := cmd.StdinPipe()
		if e != nil {
			return closeAll, e
		}
		out, e := cmd.StdoutPipe()
		if e != nil {
			return closeAll, e
		}
		if e = cmd.Start(); e != nil {
			return closeAll, e
		}
		stop := func() { in.Close(); cmd.Process.Kill(); cmd.Wait() }
		stops = append(stops, stop)
		send := wire(in, out, stop)
		ctx := context.Background()
		v, e := send(ctx, "initialize", tool.Args{"protocolVersion": "2024-11-05", "capabilities": tool.Args{}, "clientInfo": tool.Args{"name": "eagent", "version": "1"}})
		if e != nil {
			return closeAll, e
		}
		if v["protocolVersion"] != "2024-11-05" {
			return closeAll, errors.New("unsupported MCP version")
		}
		if _, e = send(ctx, "notifications/initialized", tool.Args{}); e != nil {
			return closeAll, e
		}
		if e = discover(ctx, registry, name, send); e != nil {
			return closeAll, e
		}
	}
	return closeAll, nil
}

// Calls are serialized by the agent loop. A failed transport is retired, never retried.
func wire(w io.Writer, r io.Reader, stop func()) rpc {
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, 4<<20)
	id := 0
	dead := false
	return func(ctx context.Context, method string, p tool.Args) (tool.Args, error) {
		if dead {
			return nil, errors.New("MCP disconnected")
		}
		id++
		seq := id
		msg := tool.Args{"jsonrpc": "2.0", "method": method, "params": p}
		notify := method == "notifications/initialized"
		if !notify {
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
					var resp struct {
						ID     int
						Result tool.Args
						Error  tool.Args
						Method string
					}
					if json.Unmarshal(scan.Bytes(), &resp) != nil {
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
		stop()
		return nil, errors.New("MCP disconnected, cancelled or timed out; outcome unknown")
	}
}
