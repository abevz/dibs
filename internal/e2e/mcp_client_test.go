package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"time"
)

// MCPClient sends one request at a time over a single stdio session.
type MCPClient struct {
	h      *Harness
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	out    *json.Decoder
	stderr bytes.Buffer
	id     int
}

func (h *Harness) StartMCP() *MCPClient {
	h.t.Helper()
	c := &MCPClient{h: h}
	h.t.Cleanup(c.Close)
	c.Restart()
	return c
}

func (c *MCPClient) Restart() {
	t := c.h.t
	t.Helper()
	c.Close()
	c.stderr.Reset()
	cmd := c.h.command(context.Background(), "dibs-mcp")
	cmd.Stderr = &c.stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c.cmd, c.stdin, c.out, c.id = cmd, in, json.NewDecoder(out), 0
	const protocol = "2025-03-26"
	var init struct {
		ProtocolVersion string
		ServerInfo      struct{ Name, Version string }
	}
	c.request("initialize", map[string]any{
		"protocolVersion": protocol, "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "e2e", "version": "1"},
	}, &init)
	if init.ProtocolVersion != protocol || init.ServerInfo.Name != "dibs-mcp" || init.ServerInfo.Version != revision {
		t.Fatalf("unexpected initialize: %+v", init)
	}
	c.request("notifications/initialized", map[string]any{}, nil)
}

func (c *MCPClient) Close() {
	if c.cmd == nil {
		return
	}
	t := c.h.t
	t.Helper()
	cmd := c.cmd
	defer time.AfterFunc(timeout, func() { _ = cmd.Process.Kill() }).Stop()
	_ = c.stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Errorf("dibs-mcp: %v: %s", err, c.stderr.String())
	}
	c.cmd = nil
}

func (c *MCPClient) request(method string, params, dst any) {
	t := c.h.t
	t.Helper()
	cmd := c.cmd
	defer time.AfterFunc(timeout, func() { _ = cmd.Process.Kill() }).Stop()
	msg := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if dst != nil {
		c.id++
		msg["id"] = c.id
	}
	if err := json.NewEncoder(c.stdin).Encode(msg); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if dst == nil {
		return
	}
	var resp struct {
		JSONRPC string
		ID      int
		Result  json.RawMessage
		Error   *struct {
			Code    int
			Message string
		}
	}
	if err := c.out.Decode(&resp); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if resp.JSONRPC != "2.0" || resp.ID != c.id || resp.Error != nil {
		t.Fatalf("%s: jsonrpc=%q id=%d want %d error=%+v", method, resp.JSONRPC, resp.ID, c.id, resp.Error)
	}
	if err := json.Unmarshal(resp.Result, dst); err != nil {
		t.Fatalf("%s result: %v", method, err)
	}
}

func (c *MCPClient) ListTools() []string {
	c.h.t.Helper()
	var result struct{ Tools []struct{ Name string } }
	c.request("tools/list", map[string]any{}, &result)
	var names []string
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

type ToolResult struct {
	IsError           bool
	StructuredContent json.RawMessage
	Content           []struct{ Text string }
}

func (c *MCPClient) CallTool(name string, args map[string]any) ToolResult {
	c.h.t.Helper()
	var result ToolResult
	c.request("tools/call", map[string]any{"name": name, "arguments": args}, &result)
	return result
}
