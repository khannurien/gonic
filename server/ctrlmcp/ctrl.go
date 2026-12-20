// Package ctrlmcp exposes a small allowlist of gonic operations over MCP.
package ctrlmcp

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"go.senan.xyz/gonic"
	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/server/ctrlsubsonic"
	"go.senan.xyz/gonic/server/ctrlsubsonic/params"
	"go.senan.xyz/gonic/server/ctrlsubsonic/spec"
)

type library struct {
	*ctrlsubsonic.Controller
	dbc      *db.DB
	userID   int
	username string
}

func New(dbc *db.DB, sub *ctrlsubsonic.Controller, token, username string, readOnly bool) (http.Handler, error) {
	if token == "" {
		return http.NotFoundHandler(), nil
	}
	if _, err := hex.DecodeString(token); err != nil || len(token) != 64 {
		return nil, errors.New("GONIC_MCP_TOKEN must be 64 hexadecimal characters")
	}
	if username == "" {
		return nil, errors.New("GONIC_MCP_USER is required")
	}
	user, err := dbc.GetUserByName(username)
	if err != nil {
		return nil, fmt.Errorf("lookup MCP user: %w", err)
	}
	if user == nil {
		return nil, errors.New("GONIC_MCP_USER must name an existing user")
	}
	lib := &library{sub, dbc, user.ID, user.Name}
	s := mcp.NewServer(&mcp.Implementation{Name: gonic.Name, Version: gonic.Version}, nil)
	lib.registerReads(s)
	if !readOnly {
		lib.registerWrites(s)
	}
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 128 << 10})
	protected := http.NewCrossOriginProtection().Handler(transport)
	path := []byte("/mcp/" + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if subtle.ConstantTimeCompare([]byte(r.URL.Path), path) != 1 {
			http.NotFound(w, r)
			return
		}
		// Large libraries can exceed gonic's normal five-second write deadline.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
		protected.ServeHTTP(w, r)
	}), nil
}

type result map[string]any

func add[In any](s *mcp.Server, name, description string, readOnly bool, fn func(context.Context, In) (result, error)) {
	mcp.AddTool(s, &mcp.Tool{
		Name: name, Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		out, err := fn(ctx, in)
		return nil, out, err
	})
}

// Invoke only explicitly registered handlers. Never forward the MCP URL,
// request headers, or client-supplied authentication parameters to Subsonic.
func (l *library) call(ctx context.Context, handler func(*http.Request) *spec.Response, values url.Values) (*spec.Response, error) {
	user, err := l.dbc.GetUserByID(l.userID)
	if err != nil || user == nil || user.Name != l.username {
		return nil, errors.New("MCP user unavailable")
	}
	if values == nil {
		values = url.Values{}
	}
	values.Set("c", "gonic-mcp")
	ctx = context.WithValue(ctx, ctrlsubsonic.CtxUser, user)
	ctx = context.WithValue(ctx, ctrlsubsonic.CtxParams, params.Params(values))
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return nil, err
	}
	resp := handler(r)
	if resp.Error != nil {
		// Raw Subsonic errors can include filesystem paths or database details.
		return nil, fmt.Errorf("gonic operation failed (code %d); check IDs and permissions", resp.Error.Code)
	}
	return resp, nil
}
