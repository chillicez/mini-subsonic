package subsonic

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mini-subsonic/internal/db"
)

func parseIDList(raws []string) []int64 {
	var out []int64
	seen := make(map[int64]bool, len(raws))
	for _, raw := range raws {
		if id, ok := parseIDParam(raw); ok && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) handleStar(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := strings.TrimSpace(r.FormValue("u"))
	songIDs := parseIDList(r.Form["id"])
	albumIDs := parseIDList(r.Form["albumId"])
	artistIDs := parseIDList(r.Form["artistId"])

	if len(songIDs) == 0 && len(albumIDs) == 0 && len(artistIDs) == 0 {
		s.writeResponse(w, r, errResponse(10, "Missing required parameter: id, albumId, or artistId"))
		return
	}
	if err := s.store.StarItems(user, "song", songIDs); err != nil {
		slog.Error("star songs failed", "user", user, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if err := s.store.StarItems(user, "album", albumIDs); err != nil {
		slog.Error("star albums failed", "user", user, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if err := s.store.StarItems(user, "artist", artistIDs); err != nil {
		slog.Error("star artists failed", "user", user, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}

	slog.Info("user starred items", "user", user, "songs", len(songIDs), "albums", len(albumIDs), "artists", len(artistIDs))
	s.writeResponse(w, r, okResponse())
}

func (s *Server) handleUnstar(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := strings.TrimSpace(r.FormValue("u"))
	songIDs := parseIDList(r.Form["id"])
	albumIDs := parseIDList(r.Form["albumId"])
	artistIDs := parseIDList(r.Form["artistId"])

	if len(songIDs) == 0 && len(albumIDs) == 0 && len(artistIDs) == 0 {
		s.writeResponse(w, r, errResponse(10, "Missing required parameter: id, albumId, or artistId"))
		return
	}
	if err := s.store.UnstarItems(user, "song", songIDs); err != nil {
		slog.Error("unstar songs failed", "user", user, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if err := s.store.UnstarItems(user, "album", albumIDs); err != nil {
		slog.Error("unstar albums failed", "user", user, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if err := s.store.UnstarItems(user, "artist", artistIDs); err != nil {
		slog.Error("unstar artists failed", "user", user, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}

	slog.Info("user unstarred items", "user", user, "songs", len(songIDs), "albums", len(albumIDs), "artists", len(artistIDs))
	s.writeResponse(w, r, okResponse())
}

func (s *Server) handleSetRating(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("u"))
	rawID := strings.TrimSpace(r.FormValue("id"))
	id, ok := parseIDParam(rawID)
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	rawRating := strings.TrimSpace(r.FormValue("rating"))
	rating, err := strconv.Atoi(rawRating)
	if err != nil || rating < 0 || rating > 5 {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'rating' (expected 0..5)"))
		return
	}

	itemType := "song"
	switch {
	case strings.HasPrefix(rawID, "al-"):
		itemType = "album"
	case strings.HasPrefix(rawID, "ar-"):
		itemType = "artist"
	default:
		if sg, err := s.store.GetSongByID(id); err == nil && sg != nil {
			itemType = "song"
		} else if al, err := s.store.GetAlbumByID(id); err == nil && al != nil {
			itemType = "album"
		} else if ar, err := s.store.GetArtistByID(id); err == nil && ar != nil {
			itemType = "artist"
		}
	}

	if err := s.store.SetRating(user, itemType, id, rating); err != nil {
		slog.Error("setRating failed", "user", user, "item_type", itemType, "item_id", id, "rating", rating, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}

	slog.Info("user setRating", "user", user, "item_type", itemType, "item_id", id, "rating", rating)
	s.writeResponse(w, r, okResponse())
}

func isUnknownArtist(artist string) bool {
	switch strings.ToLower(strings.TrimSpace(artist)) {
	case "", "unknown artist", "unkown artist", "unknown", "未知艺术家", "未知藝術家", "不明なアーティスト":
		return true
	default:
		return false
	}
}

func (s *Server) handleScrobble(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := strings.TrimSpace(r.FormValue("u"))
	subParam := strings.ToLower(strings.TrimSpace(r.FormValue("submission")))
	// Per Subsonic spec, submission defaults to true; submission=false is a "now playing" ping.
	if subParam == "false" || subParam == "0" {
		s.writeResponse(w, r, okResponse())
		return
	}

	ids := parseIDList(r.Form["id"])
	times := r.Form["time"]
	songsByID, err := s.store.GetSongsByIDs(ids)
	if err != nil {
		slog.Error("scrobble lookup songs failed", "user", user, "count", len(ids), "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	for i, id := range ids {
		sgVal, ok := songsByID[id]
		if !ok {
			continue
		}
		sg := &sgVal
		if isUnknownArtist(sg.Artist) && isUnknownArtist(sg.AlbumArtist) {
			slog.Info("user scrobble ignored (unknown artist)", "user", user, "song_id", id, "title", sg.Title, "artist", sg.Artist, "album_artist", sg.AlbumArtist)
			continue
		}
		playedAt := time.Now().UTC()
		if i < len(times) {
			if ms, err := strconv.ParseInt(strings.TrimSpace(times[i]), 10, 64); err == nil && ms > 0 {
				playedAt = time.UnixMilli(ms).UTC()
			}
		}
		if err := s.store.RecordSongPlay(user, *sg, playedAt); err != nil {
			slog.Error("scrobble record play failed", "user", user, "song_id", id, "err", err)
		} else {
			slog.Info("user scrobble recorded", "user", user, "song_id", id, "title", sg.Title, "played_at", playedAt.Format(time.RFC3339))
		}
	}
	s.writeResponse(w, r, okResponse())
}

func (s *Server) handleGetStarred(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("u"))
	artists, err := s.store.ListStarredArtists(user)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	albums, err := s.store.ListStarredAlbums(user, 0, 0)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	songs, err := s.store.ListStarredSongs(user)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}

	outArtists := make([]ArtistID3, 0, len(artists))
	for _, a := range artists {
		outArtists = append(outArtists, ArtistID3{
			ID:         formatArtistID(a.ID),
			Name:       a.Name,
			AlbumCount: a.AlbumCount,
		})
	}
	s.enrichArtistsID3(user, outArtists)

	outAlbums := make([]Child, 0, len(albums))
	for _, a := range albums {
		outAlbums = append(outAlbums, toAlbumChild(a))
	}
	s.enrichAlbumChildren(user, outAlbums)

	outSongs := s.songsToChildren(r, songs)

	resp := okResponse()
	resp.Starred = &Starred{
		Artist: outArtists,
		Album:  outAlbums,
		Song:   outSongs,
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetStarred2(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("u"))
	artists, err := s.store.ListStarredArtists(user)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	albums, err := s.store.ListStarredAlbums(user, 0, 0)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	songs, err := s.store.ListStarredSongs(user)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}

	outArtists := make([]ArtistID3, 0, len(artists))
	for _, a := range artists {
		outArtists = append(outArtists, ArtistID3{
			ID:         formatArtistID(a.ID),
			Name:       a.Name,
			AlbumCount: a.AlbumCount,
		})
	}
	s.enrichArtistsID3(user, outArtists)

	outAlbums := make([]AlbumID3, 0, len(albums))
	for _, a := range albums {
		outAlbums = append(outAlbums, toAlbumID3(a))
	}
	s.enrichAlbumsID3(user, outAlbums)

	outSongs := s.songsToChildren(r, songs)

	resp := okResponse()
	resp.Starred2 = &Starred2{
		Artist: outArtists,
		Album:  outAlbums,
		Song:   outSongs,
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) enrichSongChildren(user string, items []Child) {
	if len(items) == 0 {
		return
	}
	ids := make([]int64, 0, len(items))
	for i := range items {
		if id, ok := parseIDParam(items[i].ID); ok {
			ids = append(ids, id)
		}
	}
	starred, ratings, stats, _ := s.store.GetSongPrefsForIDs(user, ids)
	if len(starred) == 0 && len(ratings) == 0 && len(stats) == 0 {
		return
	}
	for i := range items {
		id, ok := parseIDParam(items[i].ID)
		if !ok {
			continue
		}
		if ts, ok := starred[id]; ok {
			items[i].Starred = ts
		}
		if rt, ok := ratings[id]; ok {
			items[i].UserRating = rt
		}
		if ps, ok := stats[id]; ok {
			items[i].PlayCount = ps.PlayCount
			items[i].Played = ps.LastPlayedAt
		}
	}
}

func (s *Server) enrichAlbumChildren(user string, items []Child) {
	if len(items) == 0 {
		return
	}
	ids := make([]int64, 0, len(items))
	for i := range items {
		if id, ok := parseIDParam(items[i].ID); ok {
			ids = append(ids, id)
		}
	}
	starred, ratings, _ := s.store.GetAlbumPrefsForIDs(user, ids)
	if len(starred) == 0 && len(ratings) == 0 {
		return
	}
	for i := range items {
		id, ok := parseIDParam(items[i].ID)
		if !ok {
			continue
		}
		if ts, ok := starred[id]; ok {
			items[i].Starred = ts
		}
		if rt, ok := ratings[id]; ok {
			items[i].UserRating = rt
		}
	}
}

func (s *Server) enrichAlbumsID3(user string, items []AlbumID3) {
	if len(items) == 0 {
		return
	}
	ids := make([]int64, 0, len(items))
	for i := range items {
		if id, ok := parseIDParam(items[i].ID); ok {
			ids = append(ids, id)
		}
	}
	starred, ratings, _ := s.store.GetAlbumPrefsForIDs(user, ids)
	if len(starred) == 0 && len(ratings) == 0 {
		return
	}
	for i := range items {
		id, ok := parseIDParam(items[i].ID)
		if !ok {
			continue
		}
		if ts, ok := starred[id]; ok {
			items[i].Starred = ts
		}
		if rt, ok := ratings[id]; ok {
			items[i].UserRating = rt
		}
	}
}

func (s *Server) enrichIndexArtistsID3(user string, indexes []Index) {
	if len(indexes) == 0 {
		return
	}
	var ids []int64
	for idx := range indexes {
		for i := range indexes[idx].Artist {
			if id, ok := parseIDParam(indexes[idx].Artist[i].ID); ok {
				ids = append(ids, id)
			}
		}
	}
	starred, ratings, _ := s.store.GetArtistPrefsForIDs(user, ids)
	if len(starred) == 0 && len(ratings) == 0 {
		return
	}
	for idx := range indexes {
		items := indexes[idx].Artist
		for i := range items {
			id, ok := parseIDParam(items[i].ID)
			if !ok {
				continue
			}
			if ts, ok := starred[id]; ok {
				items[i].Starred = ts
			}
			if rt, ok := ratings[id]; ok {
				items[i].UserRating = rt
			}
		}
	}
}

func (s *Server) enrichArtistsID3(user string, items []ArtistID3) {
	if len(items) == 0 {
		return
	}
	ids := make([]int64, 0, len(items))
	for i := range items {
		if id, ok := parseIDParam(items[i].ID); ok {
			ids = append(ids, id)
		}
	}
	starred, ratings, _ := s.store.GetArtistPrefsForIDs(user, ids)
	if len(starred) == 0 && len(ratings) == 0 {
		return
	}
	for i := range items {
		id, ok := parseIDParam(items[i].ID)
		if !ok {
			continue
		}
		if ts, ok := starred[id]; ok {
			items[i].Starred = ts
		}
		if rt, ok := ratings[id]; ok {
			items[i].UserRating = rt
		}
	}
}

func (s *Server) handleSavePlayQueue(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := strings.TrimSpace(r.FormValue("u"))
	client := strings.TrimSpace(r.FormValue("c"))
	songIDs := parseOrderedIDList(r.Form["id"])

	var currentID int64
	if rawCur := strings.TrimSpace(r.FormValue("current")); rawCur != "" {
		if id, ok := parseIDParam(rawCur); ok {
			currentID = id
		}
	}
	var posMs int64
	if rawPos := strings.TrimSpace(r.FormValue("position")); rawPos != "" {
		if v, err := strconv.ParseInt(rawPos, 10, 64); err == nil && v >= 0 {
			posMs = v
		}
	}

	if err := s.store.SavePlayQueue(user, songIDs, currentID, posMs, client); err != nil {
		slog.Error("savePlayQueue failed", "user", user, "err", err)
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	slog.Info("user saved play queue", "user", user, "client", client, "songs", len(songIDs), "current", currentID, "position_ms", posMs)
	s.writeResponse(w, r, okResponse())
}

func (s *Server) handleGetPlayQueue(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("u"))
	pq, err := s.store.GetPlayQueue(user)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	resp := okResponse()
	if pq != nil {
		entries := s.songsToChildren(r, pq.Songs)
		resp.PlayQueue = &PlayQueue{
			Current:   strconv.FormatInt(pq.CurrentSongID, 10),
			Position:  pq.PositionMs,
			Username:  pq.Username,
			Changed:   pq.ChangedAt,
			ChangedBy: pq.ChangedBy,
			Entry:     entries,
		}
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) queryAlbumsForList(r *http.Request, listType string, size, offset, fromYear, toYear int, genre string) ([]db.AlbumRecord, error) {
	user := strings.TrimSpace(r.FormValue("u"))
	switch strings.ToLower(listType) {
	case "starred":
		return s.store.ListStarredAlbums(user, size, offset)
	case "frequent":
		return s.store.ListFrequentAlbums(user, size, offset)
	case "recent":
		return s.store.ListRecentAlbums(user, size, offset)
	case "highest":
		return s.store.ListHighestRatedAlbums(user, size, offset)
	default:
		return s.store.ListAlbumsQuery(db.AlbumListOptions{
			Type:     listType,
			Size:     size,
			Offset:   offset,
			FromYear: fromYear,
			ToYear:   toYear,
			Genre:    genre,
		})
	}
}
