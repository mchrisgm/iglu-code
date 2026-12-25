package main

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mchrisgm/iglu-code/internal/cliapi"
)

// An assistant runs iglu mcp, sees the server's tools and uses them.
func TestAssistantUsesIglu(t *testing.T) {
	s, r := signedIn(t)
	in, toIglu := io.Pipe()
	fromIglu, out := io.Pipe()
	r.in, r.app.out = in, out
	ended := make(chan int, 1)
	go func() { ended <- r.run(t.Context(), []string{"mcp"}) }()

	assistant, err := mcp.NewClient(&mcp.Implementation{Name: "assistant", Version: "1"}, nil).
		Connect(t.Context(), &mcp.IOTransport{Reader: fromIglu, Writer: toIglu}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := assistant.InitializeResult(); got.ServerInfo.Name != "iglu" || got.ServerInfo.Version != "1.2.0" || got.Instructions != "Names are data." {
		t.Errorf("iglu mcp introduced itself as %+v", got)
	}
	list, err := assistant.ListTools(t.Context(), nil)
	if err != nil || len(list.Tools) != 2 {
		t.Fatalf("tools: %+v %v", list, err)
	}
	if look := list.Tools[0]; look.Name != "list_igloos" || !look.Annotations.ReadOnlyHint {
		t.Errorf("the tool that only looks: %+v", look)
	}
	if stop := list.Tools[1]; stop.Name != "stop_igloo" || stop.Annotations.ReadOnlyHint || !*stop.Annotations.DestructiveHint {
		t.Errorf("the tool that stops: %+v", stop)
	}
	for _, c := range []struct {
		tool, igloo, want string
		failed            bool
	}{
		{tool: "list_igloos", want: `{"igloo":"","ran":"list_igloos"}`},
		{tool: "stop_igloo", igloo: "risk", want: `{"igloo":"risk","ran":"stop_igloo"}`},
		{tool: "stop_igloo", igloo: "other", want: "You have no igloo named other.", failed: true},
	} {
		call := &mcp.CallToolParams{Name: c.tool}
		if c.igloo != "" {
			call.Arguments = map[string]string{"igloo": c.igloo}
		}
		got, err := assistant.CallTool(t.Context(), call)
		if err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		if said := got.Content[0].(*mcp.TextContent).Text; got.IsError != c.failed || said != c.want {
			t.Errorf("%s %s = %q, failed %v", c.tool, c.igloo, said, got.IsError)
		}
	}
	// A tool that the server did not list never reaches it.
	before := len(s.asked)
	if _, err := assistant.CallTool(t.Context(), &mcp.CallToolParams{Name: "../../igloos"}); err == nil {
		t.Error("a tool that is not listed was called")
	}
	s.with(func() {
		if len(s.asked) != before {
			t.Errorf("the server was asked %v", s.asked[before:])
		}
	})
	_ = assistant.Close()
	if code := <-ended; code != 0 || r.err.String() != "" {
		t.Errorf("once the assistant had ended: %d %q", code, r.err.String())
	}
}

// Whatever keeps iglu mcp from starting is said beside the protocol, never in it.
func TestAssistantIsToldWhy(t *testing.T) {
	r := newRig(t)
	if code, out, errs := r.do(t, "mcp"); code != 1 || out != "" || !strings.Contains(errs, "Run iglu login") {
		t.Errorf("without a sign-in = %d %q %q", code, out, errs)
	}
	s, r := signedIn(t)
	s.noMCP = &cliapi.Refusal{Code: "insufficient_scope", Message: "Run iglu login --mcp."}
	if code, out, errs := r.do(t, "mcp"); code != 1 || out != "" || !strings.Contains(errs, "Run iglu login --mcp.") {
		t.Errorf("signed in without the assistant's scope = %d %q %q", code, out, errs)
	}
	if code, _, _ := r.do(t, "mcp", "now"); code != 2 {
		t.Errorf("mcp with an argument = %d", code)
	}
}

func TestLoginForAnAssistant(t *testing.T) {
	s, r := newServer(t), newRig(t)
	if out := r.must(t, "login", s.URL); strings.Contains(out, "mcp") || strings.Contains(s.scopes, "mcp") {
		t.Errorf("a plain sign-in asked for %q and said %q", s.scopes, out)
	}
	out := r.must(t, "login", "--mcp")
	if want := append(slices.Clone(cliapi.Scopes), "mcp", "mcp:work"); s.scopes != strings.Join(want, " ") {
		t.Errorf("asked for %q", s.scopes)
	}
	s.older = true
	r.must(t, "login", "--mcp")
	if want := append(slices.Clone(cliapi.Scopes), "mcp"); s.scopes != strings.Join(want, " ") {
		t.Errorf("asked an older server for %q", s.scopes)
	}
	if !strings.Contains(out, "goes to the AI service") || !strings.Contains(out, "claude mcp add --scope user iglu -- ") || !strings.Contains(out, `"args":["mcp"]`) {
		t.Errorf("how to add Iglu: %q", out)
	}
	s.noMCP = &cliapi.Refusal{Code: "mcp_off", Message: "Your company has not turned this on."}
	if out := r.must(t, "login", "--mcp"); !strings.Contains(out, "Your company has not turned this on.") || strings.Contains(out, "claude mcp add") {
		t.Errorf("when a policy says no: %q", out)
	}
}
