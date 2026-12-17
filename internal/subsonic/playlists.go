package subsonic

import (
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"mini-subsonic/internal/db"
)

// parseOrderedIDList preserves order and duplicates (playlists may contain the same song twice).
func parseOrderedIDList(raws []string) []int64 {
	var out []int64
	for _, raw := range raws {
		if id, ok := parseIDParam(raw); ok {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) handleGetPlaylists(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("username"))
	if user == "" {
		user = strings.TrimSpace(r.FormValue("u"))
	}
	list, err := s.store.ListPlaylists(user)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}

	var coverAlbumIDs []int64
	seen := make(map[int64]bool)
	for _, pl := range list {
		if pl.CoverAlbumID > 0 && !seen[pl.CoverAlbumID] {
			seen[pl.CoverAlbumID] = true
			coverAlbumIDs = append(coverAlbumIDs, pl.CoverAlbumID)
		}
	}
	coverMap, _ := s.store.LookupAlbumCoverIDs(coverAlbumIDs)

	out := make([]Playlist, 0, len(list))
	for _, pl := range list {
		out = append(out, Playlist{
			ID:        strconv.FormatInt(pl.ID, 10),
			Name:      pl.Name,
			Comment:   pl.Comment,
			Owner:     pl.Username,
			Public:    pl.Public,
			SongCount: pl.SongCount,
			Duration:  int(math.Round(pl.DurationSec)),
			Created:   pl.CreatedAt,
			Changed:   pl.ChangedAt,
			CoverArt:  coverMap[pl.CoverAlbumID],
		})
	}

	resp := okResponse()
	resp.Playlists = &Playlists{Playlist: out}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetPlaylist(w http.ResponseWriter, r *http.Request) {
	id, ok := parseIDParam(r.FormValue("id"))
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	pl, err := s.store.GetPlaylist(id)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if pl == nil {
		s.writeResponse(w, r, errResponse(70, "Playlist not found"))
		return
	}
	s.writePlaylistWithSongs(w, r, pl)
}

func (s *Server) handleCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := strings.TrimSpace(r.FormValue("u"))
	name := strings.TrimSpace(r.FormValue("name"))
	rawPlaylistID := strings.TrimSpace(r.FormValue("playlistId"))
	songIDs := parseOrderedIDList(r.Form["songId"])

	if rawPlaylistID != "" {
		plID, ok := parseIDParam(rawPlaylistID)
		if !ok {
			s.writeResponse(w, r, errResponse(10, "Invalid parameter 'playlistId'"))
			return
		}
		pl, err := s.store.ReplacePlaylistSongs(plID, name, songIDs)
		if err != nil {
			slog.Error("createPlaylist replace failed", "user", user, "playlist_id", plID, "err", err)
			s.writeResponse(w, r, errResponse(0, err.Error()))
			return
		}
		if pl == nil {
			s.writeResponse(w, r, errResponse(70, "Playlist not found"))
			return
		}
		slog.Info("user replaced playlist", "user", user, "playlist_id", pl.ID, "name", pl.Name, "songs", pl.SongCount)
		s.writePlaylistWithSongs(w, r, pl)
		return
	}

	if name == "" {
		s.writeResponse(w, r, errResponse(10, "Missing required parameter 'name' or 'playlistId'"))
		return
	}
	pl, err := s.store.CreatePlaylist(user, name, songIDs)
	if err != nil {
		slog.Error("createPlaylist failed", "user", user, "name", name, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	slog.Info("user created playlist", "user", user, "playlist_id", pl.ID, "name", pl.Name, "songs", pl.SongCount)
	s.writePlaylistWithSongs(w, r, pl)
}

func (s *Server) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := strings.TrimSpace(r.FormValue("u"))
	plID, ok := parseIDParam(r.FormValue("playlistId"))
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'playlistId'"))
		return
	}

	var namePtr, commentPtr *string
	if _, has := r.Form["name"]; has {
		v := strings.TrimSpace(r.FormValue("name"))
		namePtr = &v
	}
	if _, has := r.Form["comment"]; has {
		v := strings.TrimSpace(r.FormValue("comment"))
		commentPtr = &v
	}
	var publicPtr *bool
	if _, has := r.Form["public"]; has {
		raw := strings.ToLower(strings.TrimSpace(r.FormValue("public")))
		v := raw == "true" || raw == "1"
		publicPtr = &v
	}

	addSongIDs := parseOrderedIDList(r.Form["songIdToAdd"])
	var removeIndices []int
	for _, rawIdx := range r.Form["songIndexToRemove"] {
		if idx, err := strconv.Atoi(strings.TrimSpace(rawIdx)); err == nil && idx >= 0 {
			removeIndices = append(removeIndices, idx)
		}
	}

	found, err := s.store.UpdatePlaylist(plID, namePtr, commentPtr, publicPtr, addSongIDs, removeIndices)
	if err != nil {
		slog.Error("updatePlaylist failed", "user", user, "playlist_id", plID, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if !found {
		s.writeResponse(w, r, errResponse(70, "Playlist not found"))
		return
	}

	slog.Info("user updated playlist", "user", user, "playlist_id", plID, "added", len(addSongIDs), "removed", len(removeIndices))
	s.writeResponse(w, r, okResponse())
}

func (s *Server) handleDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("u"))
	plID, ok := parseIDParam(r.FormValue("id"))
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	if err := s.store.DeletePlaylist(plID); err != nil {
		slog.Error("deletePlaylist failed", "user", user, "playlist_id", plID, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	slog.Info("user deleted playlist", "user", user, "playlist_id", plID)
	s.writeResponse(w, r, okResponse())
}

func (s *Server) writePlaylistWithSongs(w http.ResponseWriter, r *http.Request, pl *db.PlaylistRecord) {
	coverArt := ""
	if pl.CoverAlbumID > 0 {
		if cm, err := s.store.LookupAlbumCoverIDs([]int64{pl.CoverAlbumID}); err == nil {
			coverArt = cm[pl.CoverAlbumID]
		}
	}
	entries := s.songsToChildren(r, pl.Songs)
	resp := okResponse()
	resp.Playlist = &PlaylistWithSongs{
		ID:        strconv.FormatInt(pl.ID, 10),
		Name:      pl.Name,
		Comment:   pl.Comment,
		Owner:     pl.Username,
		Public:    pl.Public,
		SongCount: pl.SongCount,
		Duration:  int(math.Round(pl.DurationSec)),
		Created:   pl.CreatedAt,
		Changed:   pl.ChangedAt,
		CoverArt:  coverArt,
		Entry:     entries,
	}
	s.writeResponse(w, r, resp)
}
