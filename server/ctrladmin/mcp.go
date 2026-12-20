package ctrladmin

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/handlerutil"
)

func mcpHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Del("Access-Control-Allow-Origin")
		next.ServeHTTP(w, r)
	})
}

func (c *Controller) ServeMCP(r *http.Request) *Response {
	user := r.Context().Value(CtxUser).(*db.User)
	data := &templateData{MCPWrites: c.MCPWrites}
	if err := c.dbc.Omit("token_hash").Where("user_id = ?", user.ID).Order("id DESC").Find(&data.MCPConnections).Error; err != nil {
		return &Response{code: 500, err: "could not list MCP connections"}
	}
	return &Response{template: "mcp.tmpl", data: data}
}

func (c *Controller) ServeMCPCreate(r *http.Request) *Response {
	user := r.Context().Value(CtxUser).(*db.User)
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return &Response{redirect: "/admin/mcp", flashW: []string{"enter an agent name (1–64 characters)"}}
	}
	token, err := c.dbc.CreateMCPConnection(user.ID, name)
	if err != nil {
		return &Response{code: 500, err: "could not create MCP connection"}
	}
	return &Response{template: "mcp.tmpl", data: &templateData{
		MCPURL:   handlerutil.BaseURL(r) + c.resolveProxyPath("/mcp"),
		MCPToken: token,
	}}
}

func (c *Controller) ServeMCPRevoke(r *http.Request) *Response {
	user := r.Context().Value(CtxUser).(*db.User)
	id, err := strconv.Atoi(r.PostFormValue("id"))
	if err != nil || id < 1 {
		return &Response{code: 400, err: "invalid connection"}
	}
	deleted := c.dbc.Where("id = ? AND user_id = ?", id, user.ID).Delete(&db.MCPConnection{})
	if deleted.Error != nil {
		return &Response{code: 500, err: "could not revoke MCP connection"}
	}
	if deleted.RowsAffected == 0 {
		return &Response{code: 404, err: "MCP connection not found"}
	}
	return &Response{redirect: "/admin/mcp", flashN: []string{"MCP connection revoked"}}
}
