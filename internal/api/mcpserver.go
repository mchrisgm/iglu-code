package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mchrisgm/iglu-code/internal/cliapi"
	"github.com/mchrisgm/iglu-code/internal/clitoken"
	"github.com/mchrisgm/iglu-code/internal/identity"
)

// mcpServer is Iglu's own MCP address (extension spec §50): the tools of iglu
// mcp and more, over Streamable HTTP. It is stateless, so that any of several
// Iglu servers answers.
func (s *Server) mcpServer() http.Handler {
	type key struct{} // the session, for the server that answers one request
	protocol := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		session, _ := r.Context().Value(key{}).(identity.Session)
		return s.mcpFor(r.Context(), session)
	}, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, MaxRequestBodyBytes: maxBodyBytes, PropagateRequestCancellation: true,
		// It refuses a proxy on this machine, which passes on the public name.
		// A page that rebinds a name to this machine has no token to send.
		DisableLocalhostProtection: true,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != "" && !sameOrigin(r) {
			WriteError(w, http.StatusForbidden, "bad_origin", "This request did not come from Iglu's own pages.", nil)
			return
		}
		ctx := r.Context()
		session, err := s.assistantSession(&ctx, r)
		if errors.Is(err, clitoken.ErrNoToken) {
			challenge := `Bearer resource_metadata="` + s.address(r.Context()) + `/.well-known/oauth-protected-resource` + mcpPath + `", scope="` + strings.Join(cliapi.AssistantScopes, " ") + `"`
			if r.Header.Get("Authorization") != "" {
				challenge += `, error="invalid_token"`
			}
			w.Header().Set("WWW-Authenticate", challenge)
			WriteError(w, http.StatusUnauthorized, "unauthenticated", "Sign in to Iglu from the assistant, or give it a key from Profile in Iglu.", nil)
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "assistant token check failed", "event", "auth.session_check_failed", "error", err.Error())
			WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
			return
		}
		protocol.ServeHTTP(w, r.WithContext(context.WithValue(ctx, key{}, session)))
	})
}

// assistantSession is the session of a request to mcpPath: its person's, with
// their admin rights if they gave the assistant those and signed in recently
// enough for them to count (extension spec §52).
func (s *Server) assistantSession(ctx *context.Context, r *http.Request) (identity.Session, error) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if s.cliTokens == nil || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return identity.Session{}, clitoken.ErrNoToken
	}
	t, err := s.cliTokens.CheckAssistant(*ctx, token)
	if err != nil {
		return identity.Session{}, err
	}
	session := tokenSession(t)
	if slices.Contains(t.Scopes, cliapi.ScopeMCPAdmin) {
		provider := identity.Provider(t.Confirmed.Provider)
		until, err := s.identity.AdminUntil(*ctx, t.UserID, provider, t.Confirmed.At)
		if err != nil {
			return identity.Session{}, err
		}
		if time.Now().Before(until) {
			session.AuthProvider, session.Company, session.AuthenticatedAt = provider, true, t.Confirmed.At
			if provider == identity.Home { // a device is asked for the passcode once (home spec §44.1)
				session.AuthenticatedAt = time.Now()
			}
		}
	}
	noteLogUser(*ctx, t.UserID)
	*ctx = context.WithValue(context.WithValue(*ctx, sessionKey{}, session), scopesKey{}, t.Scopes)
	return session, nil
}

// mcpFor is the MCP server that one request of an assistant sees.
func (s *Server) mcpFor(ctx context.Context, session identity.Session) *mcp.Server {
	level, logs, err := s.mcpMay(ctx, session.UserID)
	if err != nil {
		slog.ErrorContext(ctx, "an assistant's policies cannot be read", "event", "mcp.policies_failed", "error", err.Error())
		return nil // answers 400
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "iglu", Title: "Iglu", Version: Version()},
		&mcp.ServerOptions{Instructions: instructionsFor(level), Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}})
	for _, t := range offeredTools(level, logs) {
		server.AddTool(&mcp.Tool{Name: t.Name, Title: t.Title, Description: t.Description, InputSchema: t.InputSchema,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: !t.Action, DestructiveHint: &t.Destructive, OpenWorldHint: new(false)}},
			func(call context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				// The request's own values, and the end the protocol gives the call.
				work, stop := context.WithCancel(ctx)
				defer stop()
				defer context.AfterFunc(call, stop)()
				return s.answerTool(work, session, t.Name, req.Params.Arguments), nil
			})
	}
	return server
}

// answerTool runs one tool. A refusal is an answer that the assistant reads,
// and not a failure of the protocol.
func (s *Server) answerTool(ctx context.Context, session identity.Session, tool string, arguments json.RawMessage) *mcp.CallToolResult {
	text := func(text string, failed bool) *mcp.CallToolResult {
		return &mcp.CallToolResult{IsError: failed, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	}
	args := map[string]any{}
	if len(arguments) > 0 && json.Unmarshal(arguments, &args) != nil {
		return text("The arguments of "+tool+" must be an object.", true)
	}
	if args == nil { // some assistants send null for none
		args = map[string]any{}
	}
	result, err := s.callMcp(ctx, session, tool, args)
	if no := (refusedErr{}); errors.As(err, &no) {
		return text(no.body.Message, true)
	}
	var raw []byte
	if err == nil {
		raw, err = json.Marshal(result)
	}
	if err != nil {
		slog.ErrorContext(ctx, "a tool failed", "event", "mcp.tool_failed", "tool", tool, "error", err.Error())
		return text("Something went wrong on Iglu's side.", true)
	}
	return text(string(raw), false)
}
