package subsonic

import (
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
)

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	slog.Info("user login",
		"user", r.FormValue("u"),
		"client", r.FormValue("c"),
		"api_version", r.FormValue("v"),
		"remote_addr", r.RemoteAddr,
	)
	s.writeResponse(w, r, okResponse())
}

func (s *Server) handleGetLicense(w http.ResponseWriter, r *http.Request) {
	resp := okResponse()
	resp.License = &License{
		Valid:          true,
		Email:          "local@mini-subsonic",
		LicenseExpires: "2099-12-31T23:59:59Z",
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetOpenSubsonicExtensions(w http.ResponseWriter, r *http.Request) {
	resp := okResponse()
	resp.OpenSubsonicExt = []OpenSubsonicExtension{
		{Name: "formPost", Versions: []int{1}},
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetMusicFolders(w http.ResponseWriter, r *http.Request) {
	resp := okResponse()
	resp.MusicFolders = &MusicFolders{
		MusicFolder: []MusicFolder{
			{ID: 1, Name: "Music"},
		},
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetIndexes(w http.ResponseWriter, r *http.Request) {
	artists, err := s.store.ListArtists()
	if err != nil {
		s.writeResponse(w, r, errResponse(0, "Failed to list artists: "+err.Error()))
		return
	}
	resp := okResponse()
	resp.Indexes = &Indexes{
		LastModified:    time.Now().UnixMilli(),
		IgnoredArticles: "",
		Index:           groupArtistsByIndex(artists),
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetArtists(w http.ResponseWriter, r *http.Request) {
	artists, err := s.store.ListArtists()
	if err != nil {
		s.writeResponse(w, r, errResponse(0, "Failed to list artists: "+err.Error()))
		return
	}
	resp := okResponse()
	resp.Artists = &ArtistsID3{
		IgnoredArticles: "",
		Index:           groupArtistsByIndex(artists),
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetArtist(w http.ResponseWriter, r *http.Request) {
	id, ok := parseIDParam(r.FormValue("id"))
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	artist, err := s.store.GetArtistByID(id)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if artist == nil {
		s.writeResponse(w, r, errResponse(70, "Artist not found"))
		return
	}
	albums, err := s.store.ListAlbumsByArtist(artist.ID)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	outAlbums := make([]AlbumID3, 0, len(albums))
	for _, a := range albums {
		outAlbums = append(outAlbums, toAlbumID3(a))
	}
	resp := okResponse()
	resp.Artist = &ArtistWithAlbumsID3{
		ID:         formatArtistID(artist.ID),
		Name:       artist.Name,
		AlbumCount: artist.AlbumCount,
		Album:      outAlbums,
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetAlbum(w http.ResponseWriter, r *http.Request) {
	id, ok := parseIDParam(r.FormValue("id"))
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	album, err := s.store.GetAlbumByID(id)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if album == nil {
		s.writeResponse(w, r, errResponse(70, "Album not found"))
		return
	}
	songs, err := s.store.ListSongsByAlbum(album.ID)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	whitelisted := s.isWhitelisted(r)
	coverID := albumCoverID(*album)
	outSongs := make([]Child, 0, len(songs))
	for _, sg := range songs {
		outSongs = append(outSongs, s.toChild(sg, coverID, whitelisted))
	}
	resp := okResponse()
	resp.Album = &AlbumWithSongsID3{
		ID:        formatAlbumID(album.ID),
		Name:      album.Name,
		Artist:    album.ArtistName,
		ArtistID:  formatArtistID(album.ArtistID),
		CoverArt:  coverID,
		SongCount: album.SongCount,
		Duration:  int(math.Round(album.DurationSec)),
		Year:      album.Year,
		Genre:     album.Genre,
		Song:      outSongs,
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetAlbumList2(w http.ResponseWriter, r *http.Request) {
	listType := strings.TrimSpace(r.FormValue("type"))
	if listType == "" {
		listType = "alphabeticalByName"
	}
	size := parseIntDefault(r.FormValue("size"), 10)
	offset := parseIntDefault(r.FormValue("offset"), 0)
	fromYear := parseIntDefault(r.FormValue("fromYear"), 0)
	toYear := parseIntDefault(r.FormValue("toYear"), 0)
	genre := strings.TrimSpace(r.FormValue("genre"))

	albums, err := s.store.ListAlbumsQuery(db.AlbumListOptions{
		Type:     listType,
		Size:     size,
		Offset:   offset,
		FromYear: fromYear,
		ToYear:   toYear,
		Genre:    genre,
	})
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	out := make([]AlbumID3, 0, len(albums))
	for _, a := range albums {
		out = append(out, toAlbumID3(a))
	}
	resp := okResponse()
	resp.AlbumList2 = &AlbumList2{Album: out}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetSong(w http.ResponseWriter, r *http.Request) {
	id, ok := parseIDParam(r.FormValue("id"))
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	song, err := s.store.GetSongByID(id)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if song == nil {
		s.writeResponse(w, r, errResponse(70, "Song not found"))
		return
	}
	coverID := ""
	if album, err := s.store.GetAlbumByID(song.AlbumID); err == nil && album != nil {
		coverID = albumCoverID(*album)
	}
	c := s.toChild(*song, coverID, s.isWhitelisted(r))
	resp := okResponse()
	resp.Song = &c
	s.writeResponse(w, r, resp)
}

func (s *Server) handleSearch3(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.FormValue("query"))
	q = strings.Trim(q, `"`)

	artistCount := parseIntDefault(r.FormValue("artistCount"), 20)
	artistOffset := parseIntDefault(r.FormValue("artistOffset"), 0)
	albumCount := parseIntDefault(r.FormValue("albumCount"), 20)
	albumOffset := parseIntDefault(r.FormValue("albumOffset"), 0)
	songCount := parseIntDefault(r.FormValue("songCount"), 20)
	songOffset := parseIntDefault(r.FormValue("songOffset"), 0)

	artists, err := s.store.SearchArtists(q, artistCount, artistOffset)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	albums, err := s.store.SearchAlbums(q, albumCount, albumOffset)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	songs, err := s.store.SearchSongs(q, songCount, songOffset)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}

	res := &SearchResult3{}
	for _, a := range artists {
		res.Artist = append(res.Artist, ArtistID3{
			ID:         formatArtistID(a.ID),
			Name:       a.Name,
			AlbumCount: a.AlbumCount,
		})
	}
	albumCoverCache := make(map[int64]string)
	for _, a := range albums {
		cid := albumCoverID(a)
		albumCoverCache[a.ID] = cid
		res.Album = append(res.Album, toAlbumID3(a))
	}
	var missingIDs []int64
	seenMissing := make(map[int64]bool)
	for _, sg := range songs {
		if _, ok := albumCoverCache[sg.AlbumID]; !ok && !seenMissing[sg.AlbumID] {
			seenMissing[sg.AlbumID] = true
			missingIDs = append(missingIDs, sg.AlbumID)
		}
	}
	if len(missingIDs) > 0 {
		if types, err := s.store.LookupAlbumCoverTypes(missingIDs); err == nil {
			for id, ct := range types {
				if ct != "" && ct != "none" {
					albumCoverCache[id] = fmt.Sprintf("al-%d", id)
				} else {
					albumCoverCache[id] = ""
				}
			}
		}
	}
	whitelisted := s.isWhitelisted(r)
	for _, sg := range songs {
		res.Song = append(res.Song, s.toChild(sg, albumCoverCache[sg.AlbumID], whitelisted))
	}

	resp := okResponse()
	resp.SearchResult3 = res
	s.writeResponse(w, r, resp)
}

func formatArtistID(id int64) string { return strconv.FormatInt(id, 10) }
func formatAlbumID(id int64) string  { return strconv.FormatInt(id, 10) }
func formatSongID(id int64) string   { return strconv.FormatInt(id, 10) }

func albumCoverID(a db.AlbumRecord) string {
	if a.CoverSourceType == "" || a.CoverSourceType == "none" {
		return ""
	}
	return fmt.Sprintf("al-%d", a.ID)
}

func toAlbumID3(a db.AlbumRecord) AlbumID3 {
	return AlbumID3{
		ID:        formatAlbumID(a.ID),
		Name:      a.Name,
		Artist:    a.ArtistName,
		ArtistID:  formatArtistID(a.ArtistID),
		CoverArt:  albumCoverID(a),
		SongCount: a.SongCount,
		Duration:  int(math.Round(a.DurationSec)),
		Year:      a.Year,
		Genre:     a.Genre,
	}
}

func (s *Server) toChild(sg db.SongRecord, coverID string, whitelisted bool) Child {
	relPath := sg.SourcePath
	if rel, err := filepath.Rel(s.cfg.MediaRoot, sg.SourcePath); err == nil {
		relPath = filepath.ToSlash(rel)
	}
	c := Child{
		ID:           formatSongID(sg.ID),
		Parent:       formatAlbumID(sg.AlbumID),
		IsDir:        false,
		Title:        sg.Title,
		Album:        sg.Album,
		Artist:       sg.Artist,
		Track:        sg.TrackNo,
		DiscNumber:   sg.DiscNo,
		Year:         sg.Year,
		Genre:        sg.Genre,
		CoverArt:     coverID,
		Size:         sg.SizeBytes,
		ContentType:  sg.ContentType,
		Suffix:       sg.Suffix,
		Duration:     int(math.Round(sg.DurationSec)),
		BitRate:      sg.BitRate,
		Path:         relPath,
		AlbumID:      formatAlbumID(sg.AlbumID),
		ArtistID:     formatArtistID(sg.ArtistID),
		Type:         "music",
		IsVideo:      false,
		SamplingRate: sg.SampleRate,
		ChannelCount: sg.Channels,
	}
	if whitelisted {
		// Whitelisted local networks receive direct play; TAK/CUE still slice to lossless FLAC.
		if sg.IsCueTrack || strings.EqualFold(sg.Suffix, "tak") {
			c.TranscodedSuffix = "flac"
			c.TranscodedContentType = "audio/flac"
		}
	} else if s.shouldTranscodeSong(sg) {
		c.TranscodedSuffix, c.TranscodedContentType = targetTranscodeType(s.cfg.TranscodeFormat)
	}
	return c
}

func isLosslessSong(sg db.SongRecord) bool {
	if sg.IsCueTrack {
		return true
	}
	switch strings.ToLower(sg.Suffix) {
	case "flac", "tak", "wav", "ape", "wv", "alac", "tta":
		return true
	case "m4a":
		// Distinguish ALAC (.m4a, typically >700 kbps) from lossy AAC (.m4a)
		return sg.BitRate >= 700
	default:
		return false
	}
}

func (s *Server) shouldTranscodeSong(sg db.SongRecord) bool {
	switch s.cfg.TranscodeMode {
	case config.TranscodeAll:
		return true
	case config.TranscodeLossless:
		return isLosslessSong(sg)
	case config.TranscodeNone:
		// TAK and CUE-split tracks still require slicing/decoding for standard clients.
		return sg.IsCueTrack || strings.EqualFold(sg.Suffix, "tak")
	default:
		return isLosslessSong(sg)
	}
}

func targetTranscodeType(format string) (suffix, contentType string) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "opus":
		return "opus", "audio/ogg"
	default:
		return "mp3", "audio/mpeg"
	}
}

func groupArtistsByIndex(artists []db.ArtistRecord) []Index {
	buckets := make(map[string][]ArtistID3)
	for _, a := range artists {
		key := "#"
		for _, r := range a.Name {
			ur := unicode.ToUpper(r)
			if ur >= 'A' && ur <= 'Z' {
				key = string(ur)
			}
			break
		}
		buckets[key] = append(buckets[key], ArtistID3{
			ID:         formatArtistID(a.ID),
			Name:       a.Name,
			AlbumCount: a.AlbumCount,
		})
	}
	var keys []string
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == "#" {
			return false
		}
		if keys[j] == "#" {
			return true
		}
		return keys[i] < keys[j]
	})
	out := make([]Index, 0, len(keys))
	for _, k := range keys {
		out = append(out, Index{Name: k, Artist: buckets[k]})
	}
	return out
}

func parseIDParam(raw string) (int64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	for _, prefix := range []string{"al-", "ar-", "tr-", "sg-"} {
		if strings.HasPrefix(raw, prefix) {
			raw = strings.TrimPrefix(raw, prefix)
			break
		}
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func parseIntDefault(raw string, def int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

func (s *Server) handleStartScan(w http.ResponseWriter, r *http.Request) {
	slog.Info("client requested scan",
		"user", r.FormValue("u"),
		"client", r.FormValue("c"),
		"remote_addr", r.RemoteAddr,
	)
	s.scanMgr.TriggerAsync("api")
	s.writeScanStatus(w, r)
}

func (s *Server) handleGetScanStatus(w http.ResponseWriter, r *http.Request) {
	s.writeScanStatus(w, r)
}

func (s *Server) writeScanStatus(w http.ResponseWriter, r *http.Request) {
	st := s.scanMgr.Status()
	lastScan := ""
	if !st.LastScan.IsZero() {
		lastScan = st.LastScan.UTC().Format(time.RFC3339)
	}
	resp := okResponse()
	resp.ScanStatus = &ScanStatus{
		Scanning:    st.Scanning,
		Count:       st.Count,
		FolderCount: 1,
		LastScan:    lastScan,
	}
	s.writeResponse(w, r, resp)
}
