package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func TestSupportedProtocolVersion(t *testing.T) {
	valid := []any{
		"2024-11-05",
		"2024-11-06",
		"2025-03-26",
		"2025-06-18",
		"2026-01-01",
	}
	for _, v := range valid {
		if !supportedProtocolVersion(v) {
			t.Errorf("expected %v to be supported", v)
		}
	}

	invalid := []any{
		nil,
		123,
		true,
		"",
		"2024-11-04",
		"2023-12-31",
		"2025-13-01",
		"2025-02-30",
		"2025-3-26",
		"2025-03-26T00:00:00Z",
		"v2025-03-26",
		"invalid",
	}
	for _, v := range invalid {
		if supportedProtocolVersion(v) {
			t.Errorf("expected %v to be rejected", v)
		}
	}
}

func TestHandshakeProtocolNegotiation(t *testing.T) {
	for _, ver := range []string{"2024-11-05", "2025-03-26", "2025-06-18"} {
		t.Run("accept_"+ver, func(t *testing.T) {
			var methods []string
			var sentVer any
			err := handshake(context.Background(), func(_ context.Context, method string, p tool.Args) (tool.Args, error) {
				methods = append(methods, method)
				if method == "initialize" {
					sentVer = p["protocolVersion"]
					return tool.Args{"protocolVersion": ver}, nil
				}
				return nil, nil
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if sentVer != clientProtocolVersion {
				t.Fatalf("sent protocolVersion = %v, want %s", sentVer, clientProtocolVersion)
			}
			if len(methods) != 2 || methods[0] != "initialize" || methods[1] != "notifications/initialized" {
				t.Fatalf("unexpected methods: %v", methods)
			}
		})
	}

	for _, bad := range []any{nil, 42, "", "2024-11-04", "not-a-date"} {
		t.Run(fmt.Sprintf("reject_%v", bad), func(t *testing.T) {
			calls := 0
			err := handshake(context.Background(), func(_ context.Context, method string, _ tool.Args) (tool.Args, error) {
				calls++
				return tool.Args{"protocolVersion": bad}, nil
			})
			if err == nil || !strings.Contains(err.Error(), "unsupported MCP version") {
				t.Fatalf("got err=%v, want unsupported MCP version", err)
			}
			if calls != 1 {
				t.Fatalf("expected handshake to stop after initialize, got %d calls", calls)
			}
		})
	}

	t.Run("initialize_error", func(t *testing.T) {
		want := errors.New("boom")
		err := handshake(context.Background(), func(_ context.Context, _ string, _ tool.Args) (tool.Args, error) {
			return nil, want
		})
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	})

	t.Run("initialized_notify_error", func(t *testing.T) {
		want := errors.New("notify failed")
		err := handshake(context.Background(), func(_ context.Context, method string, _ tool.Args) (tool.Args, error) {
			if method == "initialize" {
				return tool.Args{"protocolVersion": "2025-03-26"}, nil
			}
			return nil, want
		})
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	})
}

func TestDiscoverDescriptionsAndToolCalls(t *testing.T) {
	r := tool.Registry{}
	err := discover(context.Background(), r, "srv", func(_ context.Context, method string, p tool.Args) (tool.Args, error) {
		if method == "tools/list" {
			return tool.Args{"tools": []any{
				tool.Args{"name": "no_desc", "inputSchema": tool.Schema("")},
				tool.Args{"name": "num_desc", "description": 123, "inputSchema": tool.Schema("")},
				tool.Args{"name": "with_desc", "description": "reads data", "inputSchema": tool.Schema("")},
			}}, nil
		}
		args, _ := p["arguments"].(tool.Args)
		switch args["mode"] {
		case "ok":
			return tool.Args{"content": []any{"hello"}}, nil
		case "isError":
			return tool.Args{"isError": true, "content": "tool failed"}, nil
		default:
			return nil, errors.New("rpc fail")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := r["srv__no_desc"].Description; got != "" {
		t.Fatalf("missing description = %q, want empty string", got)
	}
	if got := r["srv__num_desc"].Description; got != "" {
		t.Fatalf("non-string description = %q, want empty string", got)
	}
	if got := r["srv__with_desc"].Description; got != "reads data" {
		t.Fatalf("description = %q, want %q", got, "reads data")
	}

	out, err := r["srv__with_desc"].Run(context.Background(), tool.Args{"mode": "ok"})
	if err != nil || !strings.Contains(out, "hello") {
		t.Fatalf("ok call got (%q, %v)", out, err)
	}

	_, err = r["srv__with_desc"].Run(context.Background(), tool.Args{"mode": "isError"})
	if err == nil || !strings.Contains(err.Error(), "tool failed") {
		t.Fatalf("isError call got err=%v", err)
	}

	_, err = r["srv__with_desc"].Run(context.Background(), tool.Args{"mode": "rpc"})
	if err == nil || !strings.Contains(err.Error(), "rpc fail") {
		t.Fatalf("rpc error call got err=%v", err)
	}
}

func TestDiscoverErrors(t *testing.T) {
	t.Run("send_error", func(t *testing.T) {
		r := tool.Registry{}
		err := discover(context.Background(), r, "srv", func(context.Context, string, tool.Args) (tool.Args, error) {
			return nil, errors.New("down")
		})
		if err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("invalid_tools_list", func(t *testing.T) {
		r := tool.Registry{}
		err := discover(context.Background(), r, "srv", func(context.Context, string, tool.Args) (tool.Args, error) {
			return tool.Args{"tools": "not-a-list"}, nil
		})
		if err == nil || !strings.Contains(err.Error(), "invalid tools list") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid_tool_entry", func(t *testing.T) {
		r := tool.Registry{}
		err := discover(context.Background(), r, "srv", func(context.Context, string, tool.Args) (tool.Args, error) {
			return tool.Args{"tools": []any{tool.Args{"name": "missing_schema"}}}, nil
		})
		if err == nil || !strings.Contains(err.Error(), "invalid MCP tool") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("duplicate_existing", func(t *testing.T) {
		r := tool.Registry{"srv__dup": {}}
		err := discover(context.Background(), r, "srv", func(context.Context, string, tool.Args) (tool.Args, error) {
			return tool.Args{"tools": []any{tool.Args{"name": "dup", "inputSchema": tool.Schema("")}}}, nil
		})
		if err == nil || !strings.Contains(err.Error(), "duplicate srv__dup") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("duplicate_in_batch", func(t *testing.T) {
		r := tool.Registry{}
		err := discover(context.Background(), r, "srv", func(context.Context, string, tool.Args) (tool.Args, error) {
			return tool.Args{"tools": []any{
				tool.Args{"name": "a", "inputSchema": tool.Schema("")},
				tool.Args{"name": "a", "inputSchema": tool.Schema("")},
			}}, nil
		})
		if err == nil || len(r) != 0 {
			t.Fatalf("got err=%v, registry=%v", err, r)
		}
	})

	t.Run("too_many_pages", func(t *testing.T) {
		r := tool.Registry{}
		err := discover(context.Background(), r, "srv", func(context.Context, string, tool.Args) (tool.Args, error) {
			return tool.Args{"tools": []any{}, "nextCursor": "more"}, nil
		})
		if err == nil || !strings.Contains(err.Error(), "too many pages") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestWireProtocolErrorNotificationsAndDisconnect(t *testing.T) {
	srvR, cliW := io.Pipe()
	cliR, srvW := io.Pipe()
	var stops atomic.Int32
	stop := func() {
		stops.Add(1)
		_ = cliW.Close()
		_ = cliR.Close()
		_ = srvW.Close()
		_ = srvR.Close()
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		scan := bufio.NewScanner(srvR)
		for scan.Scan() {
			var req struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
			}
			if err := json.Unmarshal(scan.Bytes(), &req); err != nil {
				return
			}
			switch req.Method {
			case "notifications/initialized":
				if req.ID != 0 {
					return
				}
			case "first":
				_, _ = io.WriteString(srvW, "\n")
				_, _ = io.WriteString(srvW, `{"jsonrpc":"2.0","method":"notifications/progress","params":{}}`+"\n")
				_, _ = fmt.Fprintf(srvW, `{"jsonrpc":"2.0","id":%d,"result":{"ok":true}}`+"\n", req.ID)
			case "proto_err":
				_, _ = fmt.Fprintf(srvW, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32601,"message":"not found"}}`+"\n", req.ID)
			case "after_err":
				_, _ = fmt.Fprintf(srvW, `{"jsonrpc":"2.0","id":%d,"result":{"alive":true}}`+"\n", req.ID)
			case "drop":
				_ = srvW.Close()
				return
			}
		}
	}()

	send := wire(cliW, cliR, stop)
	if _, err := send(context.Background(), "notifications/initialized", tool.Args{}); err != nil {
		t.Fatalf("notify failed: %v", err)
	}
	res, err := send(context.Background(), "first", tool.Args{})
	if err != nil || res["ok"] != true {
		t.Fatalf("first call got (%v, %v)", res, err)
	}
	_, err = send(context.Background(), "proto_err", tool.Args{})
	if err == nil || !strings.Contains(err.Error(), "MCP protocol error") {
		t.Fatalf("proto_err got %v", err)
	}
	res, err = send(context.Background(), "after_err", tool.Args{})
	if err != nil || res["alive"] != true {
		t.Fatalf("after_err got (%v, %v)", res, err)
	}
	_, err = send(context.Background(), "drop", tool.Args{})
	if err == nil || !strings.Contains(err.Error(), "MCP disconnected") {
		t.Fatalf("drop got %v", err)
	}
	if stops.Load() != 1 {
		t.Fatalf("stop called %d times, want 1", stops.Load())
	}
	_, err = send(context.Background(), "after_drop", tool.Args{})
	if err == nil || err.Error() != "MCP disconnected" {
		t.Fatalf("after_drop got %v", err)
	}
	if stops.Load() != 1 {
		t.Fatalf("stop called %d times after dead call, want 1", stops.Load())
	}
	<-done
}

func TestWireTimeoutAndConcurrency(t *testing.T) {
	t.Run("concurrent_serialized", func(t *testing.T) {
		srvR, cliW := io.Pipe()
		cliR, srvW := io.Pipe()
		defer cliW.Close()
		defer srvW.Close()

		go func() {
			scan := bufio.NewScanner(srvR)
			for scan.Scan() {
				var req struct {
					ID     int       `json:"id"`
					Params tool.Args `json:"params"`
				}
				if json.Unmarshal(scan.Bytes(), &req) != nil {
					return
				}
				_, _ = fmt.Fprintf(srvW, `{"jsonrpc":"2.0","id":%d,"result":{"tag":%q}}`+"\n", req.ID, req.Params["tag"])
			}
		}()

		send := wire(cliW, cliR, func() {
			_ = cliW.Close()
			_ = cliR.Close()
		})

		const workers = 8
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				tag := fmt.Sprintf("worker-%d", idx)
				res, err := send(context.Background(), "echo", tool.Args{"tag": tag})
				if err != nil {
					errs <- err
					return
				}
				if res["tag"] != tag {
					errs <- fmt.Errorf("got tag %v, want %s", res["tag"], tag)
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
	})

	t.Run("timeout_and_concurrent_waiter", func(t *testing.T) {
		srvR, cliW := io.Pipe()
		cliR, srvW := io.Pipe()
		var stops atomic.Int32
		stop := func() {
			stops.Add(1)
			_ = cliW.Close()
			_ = cliR.Close()
			_ = srvW.Close()
			_ = srvR.Close()
		}

		// Drain client writes without sending any response so the request times out.
		go func() {
			_, _ = io.Copy(io.Discard, srvR)
		}()

		send := wire(cliW, cliR, stop)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
				defer cancel()
				_, errs[idx] = send(ctx, "hang", tool.Args{})
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err == nil {
				t.Fatalf("call %d unexpectedly succeeded", i)
			}
		}
		if stops.Load() != 1 {
			t.Fatalf("stop called %d times, want 1", stops.Load())
		}
		if _, err := send(context.Background(), "after", tool.Args{}); err == nil || err.Error() != "MCP disconnected" {
			t.Fatalf("subsequent call got %v", err)
		}
	})

	t.Run("precancelled_context_keeps_wire_alive", func(t *testing.T) {
		var w strings.Builder
		send := wire(&w, strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`+"\n"), func() {})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := send(ctx, "tools/list", tool.Args{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		res, err := send(context.Background(), "tools/list", tool.Args{})
		if err != nil || res["ok"] != true {
			t.Fatalf("wire should remain usable after pre-cancelled ctx, got (%v, %v)", res, err)
		}
	})
}

func TestBoundedBuffer(t *testing.T) {
	b := &boundedBuffer{max: 8}
	_, _ = b.Write([]byte("abcd"))
	if got := b.String(); got != "abcd" {
		t.Fatalf("got %q, want abcd", got)
	}
	_, _ = b.Write([]byte("efghij"))
	if got := b.String(); got != "cdefghij" {
		t.Fatalf("got %q, want cdefghij", got)
	}
	_, _ = b.Write([]byte("0123456789"))
	if got := b.String(); got != "23456789" {
		t.Fatalf("got %q, want 23456789", got)
	}

	zero := &boundedBuffer{max: 0}
	if n, err := zero.Write([]byte("drop")); err != nil || n != 4 || zero.String() != "" {
		t.Fatalf("zero buffer got (%d, %v, %q)", n, err, zero.String())
	}

	conc := &boundedBuffer{max: 64}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _ = fmt.Fprintf(conc, "msg-%d-%d\n", id, j)
				_ = conc.String()
			}
		}(i)
	}
	wg.Wait()
	if len(conc.String()) > 64 {
		t.Fatalf("bounded buffer exceeded max: %d", len(conc.String()))
	}
}

func TestConnectSubprocess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfgBytes, err := json.Marshal(map[string][]string{
		"demo": {exe, "-test.run=^TestMCPHelperProcess$"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(cfgBytes)

	t.Run("config_errors", func(t *testing.T) {
		r := tool.Registry{}
		closeAll, err := Connect(r, "not-json")
		defer closeAll()
		if err == nil || !strings.Contains(err.Error(), "EAGENT_MCP") {
			t.Fatalf("got %v", err)
		}

		closeAll2, err := Connect(r, `{"empty":[]}`)
		defer closeAll2()
		if err == nil || !strings.Contains(err.Error(), "missing server command") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("newer_protocol_stderr_suppressed_and_idempotent_close", func(t *testing.T) {
		t.Setenv("GO_WANT_MCP_HELPER", "1")
		t.Setenv("MCP_HELPER_MODE", "ok-2025")
		r := tool.Registry{}
		closeAll, err := Connect(r, cfg)
		if err != nil {
			t.Fatalf("Connect failed: %v", err)
		}
		if r["demo__echo"].Description != "" {
			t.Fatalf("expected empty description, got %q", r["demo__echo"].Description)
		}
		if r["demo__info"].Description != "get info" {
			t.Fatalf("expected 'get info', got %q", r["demo__info"].Description)
		}
		out, err := r["demo__echo"].Run(context.Background(), tool.Args{})
		if err != nil || !strings.Contains(out, "called:echo") {
			t.Fatalf("tool call got (%q, %v)", out, err)
		}

		// Calling closeAll concurrently and repeatedly must be safe and idempotent.
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				closeAll()
			}()
		}
		wg.Wait()
		closeAll()

		if _, err := r["demo__echo"].Run(context.Background(), tool.Args{}); err == nil {
			t.Fatal("expected error calling tool after closeAll")
		}
	})

	t.Run("baseline_2024_protocol", func(t *testing.T) {
		t.Setenv("GO_WANT_MCP_HELPER", "1")
		t.Setenv("MCP_HELPER_MODE", "ok-2024")
		r := tool.Registry{}
		closeAll, err := Connect(r, cfg)
		defer closeAll()
		if err != nil {
			t.Fatalf("Connect failed: %v", err)
		}
		if _, ok := r["demo__echo"]; !ok {
			t.Fatal("expected demo__echo tool to be registered")
		}
	})

	t.Run("unsupported_protocol", func(t *testing.T) {
		t.Setenv("GO_WANT_MCP_HELPER", "1")
		t.Setenv("MCP_HELPER_MODE", "bad-version")
		r := tool.Registry{}
		closeAll, err := Connect(r, cfg)
		defer closeAll()
		if err == nil || !strings.Contains(err.Error(), "unsupported MCP version") {
			t.Fatalf("got %v, want unsupported MCP version", err)
		}
		if len(r) != 0 {
			t.Fatalf("expected empty registry on failed connect, got %v", r)
		}
	})

	t.Run("startup_crash_includes_stderr", func(t *testing.T) {
		t.Setenv("GO_WANT_MCP_HELPER", "1")
		t.Setenv("MCP_HELPER_MODE", "crash")
		r := tool.Registry{}
		closeAll, err := Connect(r, cfg)
		defer closeAll()
		if err == nil || !strings.Contains(err.Error(), "fatal startup failure") {
			t.Fatalf("expected stderr diagnostic in error, got %v", err)
		}
	})
}

func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_MCP_HELPER") != "1" {
		return
	}
	mode := os.Getenv("MCP_HELPER_MODE")
	if mode == "crash" {
		fmt.Fprintln(os.Stderr, "fatal startup failure")
		os.Exit(1)
	}
	if mode == "ok-2025" {
		fmt.Fprintln(os.Stderr, "noisy stderr log that must not corrupt TUI")
	}
	scan := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for scan.Scan() {
		var req struct {
			ID     int       `json:"id"`
			Method string    `json:"method"`
			Params tool.Args `json:"params"`
		}
		if err := json.Unmarshal(scan.Bytes(), &req); err != nil {
			os.Exit(2)
		}
		switch req.Method {
		case "initialize":
			ver := "2025-03-26"
			if mode == "ok-2024" {
				ver = "2024-11-05"
			} else if mode == "bad-version" {
				ver = "2024-01-01"
			}
			_ = enc.Encode(tool.Args{"jsonrpc": "2.0", "id": req.ID, "result": tool.Args{"protocolVersion": ver}})
		case "notifications/initialized":
		case "tools/list":
			_ = enc.Encode(tool.Args{"jsonrpc": "2.0", "id": req.ID, "result": tool.Args{
				"tools": []any{
					tool.Args{"name": "echo", "inputSchema": tool.Schema("")},
					tool.Args{"name": "info", "description": "get info", "inputSchema": tool.Schema("")},
				},
			}})
		case "tools/call":
			name, _ := req.Params["name"].(string)
			_ = enc.Encode(tool.Args{"jsonrpc": "2.0", "id": req.ID, "result": tool.Args{
				"content": []any{tool.Args{"type": "text", "text": "called:" + name}},
			}})
		}
	}
	os.Exit(0)
}
