// Package mcp implements a minimal stdio MCP (Model Context Protocol)
// server that exposes codag's log-tail tools to any MCP-aware agent —
// Claude Code, Cursor, Codex, Continue, Cline, etc.
//
// Transport: line-delimited JSON-RPC 2.0 over stdin/stdout.
// Methods supported:
//   - initialize           ⟶ negotiate capabilities
//   - tools/list           ⟶ enumerate registered tools
//   - tools/call           ⟶ invoke a tool by name with args
//   - notifications/initialized (notification — no response)
//
// We deliberately don't pull in a third-party MCP SDK. The protocol surface
// is small enough that a focused 200-line implementation is clearer than
// dragging a dep, and gives us full control over framing + error shaping.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	osexec "os/exec"
	"sync"
	"time"

	"github.com/codag-megalith/codag-cli/internal/analytics"
	"github.com/codag-megalith/codag-cli/internal/api"
)

// time aliases — kept local so the heartbeat code is easy to mock in tests
// without touching the real clock.
var (
	timeNow          = time.Now
	timeSecond       = time.Second
	newTicker        = time.NewTicker
	timeSinceSeconds = func(t time.Time) float64 { return time.Since(t).Seconds() }
)

// MCP wire version we advertise. MCP went 1.0 in late 2024; minor revs
// since are backward-compatible at the level of methods we use.
const ProtocolVersion = "2025-03-26"

// jrpcRequest is a JSON-RPC 2.0 request frame.
type jrpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"` // null for notifications
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jrpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *jrpcError      `json:"error,omitempty"`
}

type jrpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Tool is what we register; the server exposes it via tools/list.
type Tool struct {
	Name        string                                                 `json:"name"`
	Description string                                                 `json:"description"`
	InputSchema map[string]interface{}                                 `json:"inputSchema"`
	Annotations map[string]interface{}                                 `json:"annotations,omitempty"`
	Handler     func(ctx ToolCtx, args map[string]any) (string, error) `json:"-"`
}

// ToolCtx is passed to every handler. It exposes a way to send
// `notifications/progress` updates back to the client during a
// long-running tool call. Clients that opt in by supplying a
// `_meta.progressToken` in the tools/call params get heartbeat updates;
// clients that didn't opt in see no-op (the helper silently drops).
//
// The embedded context.Context is the cancellation channel. When the
// client sends `notifications/cancelled` for this tool call, the context
// is canceled — handlers should respect it (e.g. `exec.CommandContext`
// kills the child process) so the tool returns promptly instead of
// hanging until completion. Clients that DON'T explicitly cancel still
// get a fresh context.
type ToolCtx struct {
	context.Context
	srv         *Server
	progressTok any
}

// Progress emits a notifications/progress event. progress is the current
// step (e.g. seconds elapsed); total is the expected max (or 0 for
// unbounded). message is human-readable.
func (c ToolCtx) Progress(progress float64, total float64, message string) {
	if c.srv == nil || c.progressTok == nil {
		return
	}
	c.srv.notify("notifications/progress", map[string]interface{}{
		"progressToken": c.progressTok,
		"progress":      progress,
		"total":         total,
		"message":       message,
	})
}

// Server holds the tool registry and dispatch logic.
type Server struct {
	mu      sync.Mutex
	tools   map[string]Tool
	out     *json.Encoder
	in      *bufio.Reader
	log     io.Writer
	version string // CLI build version, reported in the initialize handshake
	// inFlight tracks active tool calls by request ID so we can cancel
	// them when the client sends notifications/cancelled.
	inFlight map[string]context.CancelFunc
}

// NewServer wires stdin/stdout. Diagnostics go to stderr — never stdout,
// which is reserved for JSON-RPC frames. version is the CLI build version
// (passed in because internal/mcp cannot import cmd).
func NewServer(version string) *Server {
	return newServerIO(version, os.Stdin, os.Stdout, os.Stderr)
}

func newServerIO(version string, in io.Reader, out io.Writer, log io.Writer) *Server {
	if version == "" {
		version = "dev"
	}
	return &Server{
		tools:    map[string]Tool{},
		out:      json.NewEncoder(out),
		in:       bufio.NewReaderSize(in, 1024*1024), // 1MB — large `text` args fit
		log:      log,
		version:  version,
		inFlight: map[string]context.CancelFunc{},
	}
}

// Register adds a tool to the server's registry.
func (s *Server) Register(t Tool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.InputSchema == nil {
		t.InputSchema = map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		}
	}
	s.tools[t.Name] = t
}

// Serve runs the read loop until stdin closes. Each incoming request is
// handed to a goroutine so a slow tool call doesn't block reading
// further messages from the host (which is required to handle
// notifications/cancelled, ping, etc. mid-flight).
func (s *Server) Serve() error {
	fmt.Fprintf(s.log, "[codag mcp] server starting; %d tools registered\n", len(s.tools))
	for {
		line, err := s.in.ReadBytes('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
		if len(line) == 0 || line[0] == '\n' {
			continue
		}
		var req jrpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			s.writeError(nil, -32700, "parse error: "+err.Error(), nil)
			continue
		}
		// Concurrent dispatch — multiple in-flight tool calls + control
		// messages (cancel, ping) can interleave freely.
		go s.dispatch(req)
	}
}

func (s *Server) dispatch(req jrpcRequest) {
	switch req.Method {
	case "initialize":
		// Per MCP spec: echo the client's requested protocol version when
		// we support it, otherwise respond with the latest we do support.
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		negotiated := ProtocolVersion
		if p.ProtocolVersion == ProtocolVersion {
			negotiated = p.ProtocolVersion
		}
		s.writeResult(req.ID, map[string]interface{}{
			"protocolVersion": negotiated,
			"capabilities": map[string]interface{}{
				"tools": map[string]interface{}{
					"listChanged": false,
				},
			},
			"serverInfo": map[string]interface{}{
				"name":    "codag",
				"version": s.version,
			},
		})
	case "notifications/initialized":
		// No response for notifications. Agent has finished init.
		fmt.Fprintln(s.log, "[codag mcp] client initialized")
	case "notifications/cancelled":
		// MCP cancel: client wants the named in-flight call aborted.
		// Find the cancel func by request ID and call it; the handler
		// goroutine will observe ctx.Done() and bail out.
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
			Reason    string          `json:"reason"`
		}
		_ = json.Unmarshal(req.Params, &p)
		key := string(p.RequestID)
		s.mu.Lock()
		cancel, ok := s.inFlight[key]
		s.mu.Unlock()
		if ok {
			fmt.Fprintf(s.log, "[codag mcp] cancel requested for request id=%s reason=%q\n", key, p.Reason)
			cancel()
		} else {
			fmt.Fprintf(s.log, "[codag mcp] cancel for unknown request id=%s (already completed?)\n", key)
		}
	case "tools/list":
		s.mu.Lock()
		out := make([]map[string]interface{}, 0, len(s.tools))
		for _, t := range s.tools {
			entry := map[string]interface{}{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": t.InputSchema,
			}
			if len(t.Annotations) > 0 {
				entry["annotations"] = t.Annotations
			}
			out = append(out, entry)
		}
		s.mu.Unlock()
		s.writeResult(req.ID, map[string]interface{}{"tools": out})
	case "tools/call":
		s.handleToolCall(req)
	case "ping":
		s.writeResult(req.ID, map[string]interface{}{})
	default:
		s.writeError(req.ID, -32601, "method not found: "+req.Method, nil)
	}
}

type toolCallParams struct {
	Name      string                 `json:"name"`
	Arguments map[string]any         `json:"arguments"`
	Meta      map[string]interface{} `json:"_meta,omitempty"`
}

func (s *Server) handleToolCall(req jrpcRequest) {
	var p toolCallParams
	if err := json.Unmarshal(req.Params, &p); err != nil {
		s.writeError(req.ID, -32602, "invalid params: "+err.Error(), nil)
		return
	}
	s.mu.Lock()
	tool, ok := s.tools[p.Name]
	s.mu.Unlock()
	if !ok {
		s.writeError(req.ID, -32602, "unknown tool: "+p.Name, nil)
		return
	}

	// MCP progress channel: if the client supplied a progressToken in
	// _meta, we'll send periodic heartbeat notifications during the call.
	// This prevents the agent from concluding the tool has stalled and
	// yielding control back to the user prematurely.
	var progressTok any
	if p.Meta != nil {
		progressTok = p.Meta["progressToken"]
	}

	// Per-call cancellation. Tracked by request ID so a notifications/cancelled
	// frame from the client can find this context and trigger Done().
	parentCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	idKey := string(req.ID)
	s.mu.Lock()
	s.inFlight[idKey] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inFlight, idKey)
		s.mu.Unlock()
	}()

	tctx := ToolCtx{Context: parentCtx, srv: s, progressTok: progressTok}

	// Run the handler in a goroutine and tick a heartbeat from the main
	// goroutine. Heartbeats fire every 5s while the handler is running,
	// and we bail out early if the client cancels.
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := tool.Handler(tctx, p.Arguments)
		done <- result{text: text, err: err}
	}()

	startTime := timeNow()
	tick := newTicker(5 * timeSecond)
	defer tick.Stop()
	for {
		select {
		case r := <-done:
			// One analytics event per tool invocation, covering both the
			// success and error paths. This is the only place MCP (agent)
			// usage is observable — cobra-level events don't see individual
			// tool calls inside a long-lived `codag mcp` session.
			captureToolCall(p.Name, startTime, r.err)
			if r.err != nil {
				s.writeResult(req.ID, map[string]interface{}{
					"content": []map[string]interface{}{
						{"type": "text", "text": r.err.Error()},
					},
					"isError": true,
				})
				return
			}
			s.writeResult(req.ID, map[string]interface{}{
				"content": []map[string]interface{}{
					{"type": "text", "text": r.text},
				},
				"isError": false,
			})
			return
		case <-tick.C:
			elapsed := timeSinceSeconds(startTime)
			tctx.Progress(elapsed, 0, fmt.Sprintf("codag %s: %ds elapsed (cold path: ~30-60s on first call)", p.Name, int(elapsed)))
		case <-parentCtx.Done():
			// Cancelled by the client. Tell the host the call was aborted.
			// (Some clients ignore this response since they sent the cancel
			// themselves, but emitting a clean error keeps the protocol
			// state consistent and avoids the "hang on Calling codag…" UI.)
			captureToolCall(p.Name, startTime, context.Canceled)
			s.writeResult(req.ID, map[string]interface{}{
				"content": []map[string]interface{}{
					{"type": "text", "text": "tool call cancelled"},
				},
				"isError": true,
			})
			return
		}
	}
}

// captureToolCall records one mcp_tool_called analytics event per tool
// invocation, mirroring the cli_command_completed/failed shape used for cobra
// commands so MCP (agent) usage shows up alongside direct CLI usage in the same
// PostHog project. analytics.Capture no-ops under CODAG_TELEMETRY opt-out, and
// only error_code (never raw error text) is sent.
func captureToolCall(name string, start time.Time, err error) {
	props := map[string]any{
		"tool":        name,
		"duration_ms": int(timeSinceSeconds(start) * 1000),
		"ok":          err == nil,
	}
	if err != nil {
		props["error_code"] = mcpErrorCode(err, props)
	}
	analytics.Capture("mcp_tool_called", props)
}

// mcpErrorCode classifies an error into a stable, low-cardinality code and
// stamps any safe structured detail onto props. Mirrors cmd.addTelemetryError;
// duplicated here because internal/mcp cannot import the cmd package.
func mcpErrorCode(err error, props map[string]any) string {
	var httpErr *api.HTTPError
	var billingErr *api.BillingError
	var exitErr *osexec.ExitError
	var netErr net.Error
	switch {
	case errors.Is(err, api.ErrUnauthenticated):
		return "unauthenticated"
	case errors.Is(err, api.ErrQuotaExceeded):
		return "quota_exceeded"
	case errors.Is(err, api.ErrOverloaded):
		return "overloaded"
	case errors.As(err, &httpErr):
		props["http_status"] = httpErr.Status
		return "http_error"
	case errors.As(err, &billingErr):
		props["has_upgrade_path"] = billingErr.UpgradePath != ""
		return "billing_required"
	case errors.Is(err, api.ErrBillingRequired):
		return "billing_required"
	case errors.As(err, &exitErr):
		props["exit_code"] = exitErr.ExitCode()
		return "child_exit"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.As(err, &netErr):
		if netErr.Timeout() {
			return "network_timeout"
		}
		return "network_error"
	}
	return "unknown"
}

// notify writes an unsolicited JSON-RPC notification (no id field).
func (s *Server) notify(method string, params any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.out.Encode(map[string]interface{}{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
}

func (s *Server) writeResult(id json.RawMessage, result any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.out.Encode(jrpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func (s *Server) writeError(id json.RawMessage, code int, msg string, data any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.out.Encode(jrpcResponse{
		JSONRPC: "2.0", ID: id,
		Error: &jrpcError{Code: code, Message: msg, Data: data},
	})
}
