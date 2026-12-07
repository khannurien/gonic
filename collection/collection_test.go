package collection

import (
	"fmt"
	"io"
	"log"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/deps"
)

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard)
	os.Exit(m.Run())
}

func TestCoverToken(t *testing.T) {
	t.Parallel()

	dbc, err := db.NewMock(deps.DBDriverOptions())
	require.NoError(t, err)
	t.Cleanup(func() { _ = dbc.Close() })

	var ids []int
	for i := range 3 {
		album := db.Album{RootDir: "/music", RightPath: fmt.Sprintf("album-%d", i), Cover: "cover.jpg"}
		require.NoError(t, dbc.Create(&album).Error)
		ids = append(ids, album.ID)
	}

	token := func(albumIDs ...int) string {
		t.Helper()
		tok, err := CoverToken(dbc, albumIDs)
		require.NoError(t, err)
		return tok
	}
	setOverride := func(albumID int, hash string) {
		t.Helper()
		require.NoError(t, dbc.Model(&db.Album{}).Where("id=?", albumID).Update("cover_override_hash", hash).Error)
	}

	require.Empty(t, token(), "no albums, no cover, no token")
	require.Empty(t, token([]int{}...))

	base := token(ids...)
	require.NotEmpty(t, base)
	require.Equal(t, base, token(ids...), "same albums in the same order give the same token")

	require.NotEqual(t, base, token(ids[2], ids[1], ids[0]), "album order changed")
	require.NotEqual(t, base, token(ids[1], ids[0], ids[2]), "album order changed")

	setOverride(ids[1], "0123456789abcdef")
	overridden := token(ids...)
	require.NotEqual(t, base, overridden, "member album's cover overridden")

	setOverride(ids[1], "fedcba9876543210")
	require.NotEqual(t, overridden, token(ids...), "member album's cover override replaced")

	setOverride(ids[1], "")
	require.Equal(t, base, token(ids...), "override removed, back to the original mosaic")
}
