package ctrlmcp

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"go.senan.xyz/gonic/server/ctrlsubsonic/specid"
)

type favoriteInput struct {
	ID      string `json:"id" jsonschema:"Track, album or artist ID"`
	Starred bool   `json:"starred"`
}

type createInput struct {
	Name     string   `json:"name"`
	TrackIDs []string `json:"trackIds" jsonschema:"Ordered track IDs (1 to 100)"`
}

type appendInput struct {
	ID       string   `json:"id" jsonschema:"Owned playlist ID (pl-)"`
	TrackIDs []string `json:"trackIds" jsonschema:"Ordered track IDs (1 to 100)"`
}

func (l *library) registerWrites(s *mcp.Server) {
	add(s, "set_favorite", "Star or unstar a track, album or artist.", false, l.favorite)
	add(s, "create_playlist", "Create a new private playlist from tracks.", false, l.createPlaylist)
	add(s, "append_to_playlist", "Append tracks to an owned playlist in order.", false, l.appendTracks)
}

func (l *library) favorite(ctx context.Context, in favoriteInput) (result, error) {
	id, err := specid.New(in.ID)
	if err != nil || id.Value <= 0 {
		return nil, errors.New("invalid ID")
	}
	// Subsonic star writes do not check for missing library items.
	get := l.ServeGetSong
	switch id.Type {
	case specid.Artist:
		get = l.ServeGetArtist
	case specid.Album:
		get = l.ServeGetAlbum
	case specid.Track:
	default:
		return nil, errors.New("expected a track, artist or album ID")
	}
	v := url.Values{"id": {in.ID}}
	if _, err := l.call(ctx, get, v); err != nil {
		return nil, err
	}
	set := l.ServeStar
	if !in.Starred {
		set = l.ServeUnstar
	}
	if _, err := l.call(ctx, set, v); err != nil {
		return nil, err
	}
	return result{"id": in.ID, "starred": in.Starred}, nil
}

func checkTracks(ids []string) error {
	if len(ids) == 0 || len(ids) > 100 {
		return errors.New("provide 1 to 100 track IDs")
	}
	for _, id := range ids {
		if !validID(id, specid.Track) {
			return errors.New("invalid track ID")
		}
	}
	return nil
}

func (l *library) createPlaylist(ctx context.Context, in createInput) (result, error) {
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 160 || strings.ContainsAny(in.Name, "\r\n\x00") {
		return nil, errors.New("provide a single-line playlist name (maximum 160 bytes)")
	}
	if err := checkTracks(in.TrackIDs); err != nil {
		return nil, err
	}
	r, err := l.call(ctx, l.ServeCreateOrUpdatePlaylist, url.Values{"name": {in.Name}, "songId": in.TrackIDs})
	if err != nil {
		return nil, err
	}
	return playlist(r.Playlist), nil
}

func (l *library) appendTracks(ctx context.Context, in appendInput) (result, error) {
	if !validID(in.ID, specid.Playlist) {
		return nil, errors.New("expected a playlist ID")
	}
	if err := checkTracks(in.TrackIDs); err != nil {
		return nil, err
	}
	v := url.Values{"id": {in.ID}}
	// Subsonic silently ignores updates from non-owners.
	r, err := l.call(ctx, l.ServeGetPlaylist, v)
	if err != nil {
		return nil, err
	}
	if r.Playlist.Owner != currentUser(ctx).Name {
		return nil, errors.New("only owned playlists can be changed")
	}
	v["songIdToAdd"] = in.TrackIDs
	if _, err := l.call(ctx, l.ServeUpdatePlaylist, v); err != nil {
		return nil, err
	}
	return result{"id": in.ID, "added": len(in.TrackIDs)}, nil
}
