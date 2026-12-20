package ctrladmin

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/sentriz/gormstore"
	"github.com/stretchr/testify/require"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/deps"
)

func TestMCPConnections(t *testing.T) {
	d, err := db.NewMock(deps.DBDriverOptions())
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	user := db.User{Name: "listener", Password: "password"}
	require.NoError(t, d.Create(&user).Error)
	c, err := New(d, gormstore.New(d.DB, []byte("session key")), nil, nil, nil, func(path string) string { return "/music" + path })
	require.NoError(t, err)

	var cookie *http.Cookie
	request := func(method, path, body, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.com"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 303, request("POST", "/mcp/create", "name=agent", "").Code)
	login := request("POST", "/login_do", "username=listener&password=password", "")
	require.Equal(t, "/music/admin/home", login.Header().Get("Location"))
	cookie = login.Result().Cookies()[0]
	require.Equal(t, 403, request("POST", "/mcp/create", "name=agent", "https://other.example").Code)
	require.Equal(t, 303, request("POST", "/mcp/create", "name=+", "").Code)
	require.Contains(t, request("GET", "/mcp", "", "").Body.String(), "no connections yet")

	page := request("POST", "/mcp/create", "name=desk", "")
	require.Equal(t, 200, page.Code, page.Body.String())
	require.Equal(t, "no-store", page.Header().Get("Cache-Control"))
	token := regexp.MustCompile(`[0-9a-f]{64}`).FindString(page.Body.String())
	require.NotEmpty(t, token)
	require.Contains(t, page.Body.String(), `value="https://example.com/music/mcp/`+token+`"`)
	require.Equal(t, 1, strings.Count(page.Body.String(), token))
	conn, err := d.LookupMCPConnection(token)
	require.NoError(t, err)
	require.Len(t, conn.TokenHash, 32)
	require.Equal(t, user.ID, conn.UserID)
	list := request("GET", "/mcp", "", "").Body.String()
	require.Contains(t, list, "desk")
	require.Contains(t, list, "never used")
	require.NotContains(t, list, token)
	owner, err := d.AuthenticateMCP(token)
	require.NoError(t, err)
	require.Equal(t, user.ID, owner.ID)
	require.Contains(t, request("GET", "/mcp", "", "").Body.String(), "last used")

	listenerCookie := cookie
	cookie = nil
	require.NoError(t, d.Create(&db.User{Name: "other", Password: "password", IsAdmin: true}).Error)
	cookie = request("POST", "/login_do", "username=other&password=password", "").Result().Cookies()[0]
	require.Contains(t, request("GET", "/mcp", "", "").Body.String(), "no connections yet")
	require.Equal(t, 404, request("POST", "/mcp/revoke", "id="+strconv.Itoa(conn.ID), "").Code)
	cookie = listenerCookie
	require.Contains(t, request("GET", "/mcp", "", "").Body.String(), "desk")
	require.Equal(t, 303, request("POST", "/mcp/revoke", "id="+strconv.Itoa(conn.ID), "").Code)
	require.Contains(t, request("GET", "/mcp", "", "").Body.String(), "no connections yet")
}
