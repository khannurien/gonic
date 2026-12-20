// Package ctrlmcp exposes a small allowlist of gonic operations over MCP.
package ctrlmcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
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
}

func New(dbc *db.DB, sub *ctrlsubsonic.Controller, readOnly bool) http.Handler {
	lib := &library{sub}
	s := mcp.NewServer(&mcp.Implementation{Name: gonic.Name, Version: gonic.Version}, nil)
	lib.registerReads(s)
	if !readOnly {
		lib.registerWrites(s)
	}
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 128 << 10})
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		var user *db.User
		if strings.EqualFold(scheme, "Bearer") && len(token) == 64 {
			var err error
			user, err = dbc.AuthenticateMCP(token)
			if err != nil {
				http.Error(w, "authentication unavailable", http.StatusInternalServerError)
				return
			}
		}
		if user == nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		// Keep identity request-scoped even when multiple agents share the server.
		ctx := context.WithValue(r.Context(), ctrlsubsonic.CtxUser, user)
		r.Header.Del("Authorization")
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
		transport.ServeHTTP(w, r.WithContext(ctx))
	}))
}

func currentUser(ctx context.Context) *db.User {
	user, _ := ctx.Value(ctrlsubsonic.CtxUser).(*db.User)
	return user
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
	if currentUser(ctx) == nil {
		return nil, errors.New("MCP user unavailable")
	}
	if values == nil {
		values = url.Values{}
	}
	values.Set("c", "gonic-mcp")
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
