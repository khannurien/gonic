package ctrlmcp

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"go.senan.xyz/gonic/server/ctrlsubsonic/spec"
	"go.senan.xyz/gonic/server/ctrlsubsonic/specid"
)

type page struct {
	Limit  int `json:"limit,omitempty" jsonschema:"Items per category (default 20, maximum 100)"`
	Offset int `json:"offset,omitempty" jsonschema:"Zero-based start in each category"`
}

func (p page) size() int {
	if p.Limit <= 0 {
		return 20
	}
	return min(p.Limit, 100)
}

func window[T any](items []T, p page) []T {
	start := min(max(0, p.Offset), len(items))
	return items[start:min(len(items), start+p.size())]
}

func summaries[T any](items []*T, describe func(*T) result) []result {
	out := make([]result, 0, len(items))
	for _, item := range items {
		out = append(out, describe(item))
	}
	return out
}

// Keep file paths, cover tokens and streaming details out of tool results.
func track(t *spec.TrackChild) result {
	return result{"id": t.ID, "title": t.Title, "artist": cmp.Or(t.DisplayArtist, t.Artist), "artistId": t.ArtistID,
		"album": t.Album, "albumId": t.AlbumID, "seconds": t.Duration, "year": t.Year,
		"genre": t.Genre, "plays": t.PlayCount, "starred": t.Starred != nil}
}

func album(a *spec.Album) result {
	return result{"id": a.ID, "name": a.Name, "artist": cmp.Or(a.DisplayArtist, a.Artist), "artistId": a.ArtistID,
		"year": a.Year, "genre": a.Genre, "trackCount": a.TrackCount, "seconds": a.Duration,
		"plays": a.PlayCount, "starred": a.Starred != nil}
}

func artist(a *spec.Artist) result {
	return result{"id": a.ID, "name": a.Name, "albumCount": a.AlbumCount, "starred": a.Starred != nil}
}

func playlist(p *spec.Playlist) result {
	return result{"id": p.ID, "name": p.Name, "owner": p.Owner, "trackCount": p.SongCount, "public": p.Public}
}

type searchInput struct {
	page
	Query string `json:"query"`
}

type filters struct {
	Genre    string `json:"genre,omitempty"`
	FromYear int    `json:"fromYear,omitempty"`
	ToYear   int    `json:"toYear,omitempty"`
}

func (f filters) values() url.Values {
	v := url.Values{}
	if f.Genre != "" {
		v.Set("genre", f.Genre)
	}
	if f.FromYear != 0 {
		v.Set("fromYear", strconv.Itoa(f.FromYear))
	}
	if f.ToYear != 0 {
		v.Set("toYear", strconv.Itoa(f.ToYear))
	}
	return v
}

type browseInput struct {
	page
	filters
	Type string `json:"type" jsonschema:"newest, recent, frequent, highest, starred, random, alphabeticalByArtist, alphabeticalByName, byGenre (requires genre), or byYear (uses fromYear and toYear)"`
}

type randomInput struct {
	filters
	Limit int `json:"limit,omitempty" jsonschema:"Number of tracks (default 20, maximum 100)"`
}

func (l *library) registerReads(s *mcp.Server) {
	add(s, "search_library", "Search artists, albums and tracks by name.", true, l.search)
	add(s, "browse_albums", "Browse albums by ordering or filter. Recent means recently played.", true, l.browse)
	add(s, "random_tracks", "Sample tracks, optionally by genre and year range.", true, l.random)
	add(s, "get_genres", "List genres and their album and track counts.", true, func(ctx context.Context, p page) (result, error) {
		r, err := l.call(ctx, l.ServeGetGenres, nil)
		if err != nil {
			return nil, err
		}
		return result{"genres": window(r.Genres.List, p), "total": len(r.Genres.List)}, nil
	})
	add(s, "get_favorites", "List starred artists, albums and tracks, newest stars first.", true, func(ctx context.Context, p page) (result, error) {
		r, err := l.call(ctx, l.ServeGetStarredTwo, nil)
		if err != nil {
			return nil, err
		}
		f := r.StarredTwo
		return result{"artists": summaries(window(f.Artists, p), artist), "albums": summaries(window(f.Albums, p), album),
			"tracks": summaries(window(f.Tracks, p), track)}, nil
	})
	add(s, "list_playlists", "List visible playlists, including read-only collections (co- IDs).", true, func(ctx context.Context, p page) (result, error) {
		r, err := l.call(ctx, l.ServeGetPlaylists, nil)
		if err != nil {
			return nil, err
		}
		return result{"playlists": summaries(window(r.Playlists.List, p), playlist), "total": len(r.Playlists.List)}, nil
	})
	add(s, "get_now_playing", "Get this user's last reported track within the past hour.", true, func(ctx context.Context, _ struct{}) (result, error) {
		r, err := l.call(ctx, l.ServeGetNowPlaying, nil)
		if err != nil {
			return nil, err
		}
		for _, entry := range r.NowPlaying.List {
			if entry.PlayerID == currentUser(ctx).ID {
				return result{"track": track(&entry.TrackChild), "minutesAgo": entry.MinutesAgo}, nil
			}
		}
		return result{"track": nil}, nil
	})
	l.details(s, "get_artist", "Get an artist and their album appearances.", l.ServeGetArtist, specid.Artist)
	l.details(s, "get_album", "Get an album and its ordered tracks.", l.ServeGetAlbum, specid.Album)
	l.details(s, "get_track", "Get one track by ID.", l.ServeGetSong, specid.Track)
	l.details(s, "get_playlist", "Get a playlist or collection and its tracks.", l.ServeGetPlaylist, specid.Playlist, specid.Collection)
	l.details(s, "get_collection", "Get a collection and its ordered albums.", l.ServeGetCollection, specid.Collection)
}

func (l *library) search(ctx context.Context, in searchInput) (result, error) {
	if strings.TrimSpace(in.Query) == "" {
		return nil, errors.New("provide a search query")
	}
	v := url.Values{"query": {in.Query}}
	for _, kind := range []string{"artist", "album", "song"} {
		v.Set(kind+"Count", strconv.Itoa(in.size()))
		v.Set(kind+"Offset", strconv.Itoa(max(0, in.Offset)))
	}
	r, err := l.call(ctx, l.ServeSearchThree, v)
	if err != nil {
		return nil, err
	}
	hits := r.SearchResultThree
	return result{"artists": summaries(hits.Artists, artist), "albums": summaries(hits.Albums, album), "tracks": summaries(hits.Tracks, track)}, nil
}

func (l *library) browse(ctx context.Context, in browseInput) (result, error) {
	if in.Type == "byGenre" && in.Genre == "" {
		return nil, errors.New("provide a genre")
	}
	v := in.values()
	v.Set("type", in.Type)
	v.Set("size", strconv.Itoa(in.size()))
	v.Set("offset", strconv.Itoa(max(0, in.Offset)))
	r, err := l.call(ctx, l.ServeGetAlbumListTwo, v)
	if err != nil {
		return nil, err
	}
	return result{"albums": summaries(r.AlbumsTwo.List, album)}, nil
}

func (l *library) random(ctx context.Context, in randomInput) (result, error) {
	v := in.values()
	v.Set("size", strconv.Itoa(page{Limit: in.Limit}.size()))
	r, err := l.call(ctx, l.ServeGetRandomSongs, v)
	if err != nil {
		return nil, err
	}
	return result{"tracks": summaries(r.RandomTracks.List, track)}, nil
}

type detailInput struct {
	page
	ID string `json:"id" jsonschema:"Exact ID from a gonic tool result"`
}

func validID(raw string, kinds ...specid.IDT) bool {
	id, err := specid.New(raw)
	return err == nil && slices.Contains(kinds, id.Type) && (id.Value > 0 || id.StringValue != "")
}

func (l *library) details(s *mcp.Server, name, desc string, handler func(*http.Request) *spec.Response, kinds ...specid.IDT) {
	add(s, name, desc, true, func(ctx context.Context, in detailInput) (result, error) {
		if !validID(in.ID, kinds...) {
			return nil, errors.New("invalid ID for this tool")
		}
		r, err := l.call(ctx, handler, url.Values{"id": {in.ID}})
		if err != nil {
			return nil, err
		}
		switch {
		case r.Artist != nil:
			return result{"artist": artist(r.Artist), "albums": summaries(window(r.Artist.Albums, in.page), album)}, nil
		case r.Album != nil:
			return result{"album": album(r.Album), "tracks": summaries(window(r.Album.Tracks, in.page), track)}, nil
		case r.Track != nil:
			return result{"track": track(r.Track)}, nil
		case r.Playlist != nil:
			tracks := summaries(window(r.Playlist.List, in.page), track)
			// Subsonic renders shared M3Us with the owner's listening data.
			if r.Playlist.Owner != currentUser(ctx).Name {
				for _, item := range tracks {
					delete(item, "plays")
					delete(item, "starred")
				}
			}
			return result{"playlist": playlist(r.Playlist), "tracks": tracks}, nil
		case r.Collection != nil:
			c := r.Collection
			return result{"id": c.ID, "name": c.Name, "albumCount": c.AlbumCount, "albums": summaries(window(c.List, in.page), album)}, nil
		default:
			return nil, errors.New("empty gonic response")
		}
	})
}
