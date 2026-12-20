package ctrlmcp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/deps"
	playlistp "go.senan.xyz/gonic/playlist"
	"go.senan.xyz/gonic/server/ctrlsubsonic"
)

const testToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func fixture(t *testing.T) (*db.DB, *ctrlsubsonic.Controller) {
	t.Helper()
	d, err := db.NewMock(deps.DBDriverOptions())
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	require.NoError(t, d.Create(&db.User{Name: "vincent", Password: "private"}).Error)
	a := db.Album{RootDir: "/music", RightPath: "Test", TagTitle: "Test"}
	require.NoError(t, d.Create(&a).Error)
	require.NoError(t, d.Create(&db.Track{Filename: "private.flac", AlbumID: a.ID, TagTitle: "Test Song"}).Error)
	store, err := playlistp.NewStore(t.TempDir())
	require.NoError(t, err)
	sub, err := ctrlsubsonic.New(d, nil, false, []ctrlsubsonic.MusicPath{{Path: "/music"}}, "/podcasts", "", nil, nil, store, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	require.NoError(t, err)
	return d, sub
}

func connect(t *testing.T, d *db.DB, h http.Handler, name string) (*mcp.ClientSession, string) {
	t.Helper()
	user, err := d.GetUserByName(name)
	require.NoError(t, err)
	token, err := d.CreateMCPConnection(user.ID, "agent")
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { session.Close() })
	return session, token
}

func call(t *testing.T, s *mcp.ClientSession, name string, args result) map[string]any {
	t.Helper()
	r, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.False(t, r.IsError, "%s: %v", name, r.Content)
	require.IsType(t, map[string]any{}, r.StructuredContent)
	return r.StructuredContent.(map[string]any)
}

func TestBearerConnection(t *testing.T) {
	d, sub := fixture(t)
	h := New(d, sub, false)
	s, token := connect(t, d, h, "vincent")
	check := func(path, auth string, status int) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.Header.Set("Authorization", auth)
		h.ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
		require.NotContains(t, w.Body.String(), token)
		require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
	}
	check("/mcp", "", 401)
	check("/mcp", "Bearer "+testToken, 401)
	check("/mcp/"+token, "", 404)

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	r.Header.Set("Origin", "https://other.example")
	r.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(w, r)
	require.Equal(t, 403, w.Code)

	other := db.User{Name: "other", Password: "password"}
	require.NoError(t, d.Create(&other).Error)
	second, secondToken := connect(t, d, h, other.Name)
	playlist := call(t, s, "create_playlist", result{"name": "agent playlist", "trackIds": []string{"tr-1"}})
	require.Equal(t, "vincent", playlist["owner"])
	conn, err := d.LookupMCPConnection(token)
	require.NoError(t, err)
	require.NotNil(t, conn.LastUsedAt)
	require.NoError(t, d.Delete(conn).Error)
	check("/mcp", "Bearer "+token, 401)
	playlist = call(t, second, "create_playlist", result{"name": "other playlist", "trackIds": []string{"tr-1"}})
	require.Equal(t, "other", playlist["owner"])
	require.NoError(t, d.Delete(&other).Error)
	check("/mcp", "Bearer "+secondToken, 401)
}

func TestReadOnly(t *testing.T) {
	d, sub := fixture(t)
	s, _ := connect(t, d, New(d, sub, true), "vincent")
	tools, err := s.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 12)
	for _, tool := range tools.Tools {
		require.True(t, tool.Annotations.ReadOnlyHint, tool.Name)
	}
	_, err = s.CallTool(t.Context(), &mcp.CallToolParams{Name: "set_favorite", Arguments: result{"id": "tr-1", "starred": true}})
	require.Error(t, err)
	hits := call(t, s, "search_library", result{"query": "Test", "limit": 1})
	require.Len(t, hits["tracks"], 1)
	tr := hits["tracks"].([]any)[0].(map[string]any)
	require.Equal(t, "Test Song", tr["title"])
	require.NotContains(t, tr, "path")
	require.Equal(t, false, tr["starred"])
	next := call(t, s, "search_library", result{"query": "Test", "offset": 1})
	require.Empty(t, next["tracks"])
	call(t, s, "get_album", result{"id": "al-1"})
	call(t, s, "browse_albums", result{"type": "byYear", "fromYear": 1980})
	call(t, s, "random_tracks", result{"genre": "jazz"})
	for _, tool := range []string{"get_favorites", "get_genres", "get_now_playing", "list_playlists"} {
		call(t, s, tool, result{})
	}
	require.NoError(t, d.Model(&db.User{}).Where("name = ?", "vincent").Update("name", "renamed").Error)
	call(t, s, "get_genres", result{})
}

func TestWrites(t *testing.T) {
	d, sub := fixture(t)
	s, _ := connect(t, d, New(d, sub, false), "vincent")
	for _, starred := range []bool{true, false} {
		call(t, s, "set_favorite", result{"id": "tr-1", "starred": starred})
		tr := call(t, s, "get_track", result{"id": "tr-1"})
		require.Equal(t, starred, tr["track"].(map[string]any)["starred"])
	}
	p := call(t, s, "create_playlist", result{"name": "Test", "trackIds": []string{"tr-1"}})
	require.Equal(t, "vincent", p["owner"])
	require.Equal(t, false, p["public"])
	call(t, s, "append_to_playlist", result{"id": p["id"], "trackIds": []string{"tr-1"}})
	got := call(t, s, "get_playlist", result{"id": p["id"]})
	require.Len(t, got["tracks"], 2)
	first := call(t, s, "get_playlist", result{"id": p["id"], "limit": 1})
	require.Len(t, first["tracks"], 1)
}
