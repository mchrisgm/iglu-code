package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// offer is what the person's AI assistant may use, as the server says it.
type offer struct {
	Instructions string `json:"instructions"`
	Tools        []struct {
		Name        string         `json:"name"`
		Title       string         `json:"title"`
		Description string         `json:"description"`
		InputSchema map[string]any `json:"input_schema"`
		Action      bool           `json:"action"`
		Destructive bool           `json:"destructive"`
	} `json:"tools"`
}

func (c *client) offer(ctx context.Context) (offer, error) {
	var o offer
	err := c.call(ctx, http.MethodGet, "/api/mcp", nil, nil, &o)
	return o, err
}

// assistant is iglu mcp (spec §26.4): it speaks the Model Context Protocol
// with an AI assistant on this computer, over standard input and output, and
// passes each call on. The server decides what a tool may do, does it and
// audits it, so this command holds no rules of its own.
//
// The list of tools is read once. A policy that changes later still counts on
// every call, but the assistant sees another list only once it starts again.
func (a *app) assistant(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return errUsage("mcp\nYour AI assistant runs it. iglu login --mcp says how to set that up")
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	o, err := c.offer(ctx)
	if err != nil {
		return err
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "iglu", Title: "Iglu", Version: a.version},
		&mcp.ServerOptions{Instructions: o.Instructions, Capabilities: &mcp.ServerCapabilities{}})
	for _, t := range o.Tools {
		server.AddTool(&mcp.Tool{Name: t.Name, Title: t.Title, Description: t.Description, InputSchema: t.InputSchema,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: !t.Action, DestructiveHint: &t.Destructive, OpenWorldHint: new(false)}},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return c.use(ctx, t.Name, req.Params.Arguments), nil
			})
	}
	err = server.Run(ctx, &mcp.IOTransport{Reader: a.in, Writer: unclosed{a.out}})
	if errors.Is(err, io.EOF) {
		return nil // the assistant has ended
	}
	return err
}

// use calls one tool. A refusal is an answer that the assistant reads, and
// not a failure of the protocol.
func (c *client) use(ctx context.Context, tool string, arguments json.RawMessage) *mcp.CallToolResult {
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	var out struct {
		Result json.RawMessage `json:"result"`
	}
	err := c.call(ctx, http.MethodPost, "/api/mcp/tools/"+tool, nil, map[string]any{"arguments": arguments}, &out)
	if err != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(out.Result)}}}
}

// unclosed is a writer that outlives the protocol.
type unclosed struct{ io.Writer }

func (unclosed) Close() error { return nil }

// setUp says how an assistant gets to use Iglu, once the computer is signed
// in for it.
func (a *app) setUp(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	if _, err := c.offer(ctx); err != nil {
		if no, ok := errors.AsType[*refused](err); ok && no.Code == "mcp_off" {
			return a.say("\nAn AI assistant cannot use Iglu yet: %s", no.Message)
		}
		return err
	}
	self, err := os.Executable() // in full: an assistant may not have this computer's PATH
	if err != nil {
		self = "iglu"
	}
	typed := self
	if strings.Contains(self, " ") {
		typed = `"` + self + `"`
	}
	entry, err := json.Marshal(map[string]any{"type": "stdio", "command": self, "args": []string{"mcp"}})
	if err != nil {
		return err
	}
	return a.say(assistantHelp, typed, entry)
}

const assistantHelp = `
What Iglu answers, such as the names and statuses of your igloos, goes to the AI service your
assistant uses. Add Iglu to the assistant, then start the assistant again:

Claude Code:
    claude mcp add --scope user iglu -- %s mcp

An assistant with a settings file, under "mcpServers". Claude Desktop has it in
claude_desktop_config.json, VS Code in .copilot/mcp-config.json in your home folder:
    "iglu": %s`
