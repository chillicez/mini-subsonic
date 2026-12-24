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
		{Name: "songLyrics", Versions: []int{1}},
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
		Index:           groupArtistsByIndex(artists, true),
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetArtists(w http.ResponseWriter, r *http.Request) {
	artists, err := s.store.ListArtists()
	if err != nil {
		s.writeResponse(w, r, errResponse(0, "Failed to list artists: "+err.Error()))
		return
	}
	user := strings.TrimSpace(r.FormValue("u"))
	indexes := groupArtistsByIndex(artists, false)
	s.enrichIndexArtistsID3(user, indexes)
	resp := okResponse()
	resp.Artists = &ArtistsID3{
		IgnoredArticles: "",
		Index:           indexes,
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
	user := strings.TrimSpace(r.FormValue("u"))
	outAlbums := make([]AlbumID3, 0, len(albums))
	for _, a := range albums {
		outAlbums = append(outAlbums, toAlbumID3(a))
	}
	s.enrichAlbumsID3(user, outAlbums)
	artStarred, _ := s.store.GetStarredIDMap(user, "artist")
	artRatings, _ := s.store.GetRatingsIDMap(user, "artist")
	resp := okResponse()
	resp.Artist = &ArtistWithAlbumsID3{
		ID:         formatArtistID(artist.ID),
		Name:       artist.Name,
		AlbumCount: artist.AlbumCount,
		Starred:    artStarred[artist.ID],
		UserRating: artRatings[artist.ID],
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
	user := strings.TrimSpace(r.FormValue("u"))
	outSongs := make([]Child, 0, len(songs))
	for _, sg := range songs {
		outSongs = append(outSongs, s.toChild(sg, coverID, whitelisted))
	}
	s.enrichSongChildren(user, outSongs)
	albStarred, _ := s.store.GetStarredIDMap(user, "album")
	albRatings, _ := s.store.GetRatingsIDMap(user, "album")
	resp := okResponse()
	resp.Album = &AlbumWithSongsID3{
		ID:         formatAlbumID(album.ID),
		Name:       album.Name,
		Artist:     album.ArtistName,
		ArtistID:   formatArtistID(album.ArtistID),
		CoverArt:   coverID,
		SongCount:  album.SongCount,
		Duration:   int(math.Round(album.DurationSec)),
		Year:       album.Year,
		Genre:      album.Genre,
		Created:    album.CreatedAt,
		Starred:    albStarred[album.ID],
		UserRating: albRatings[album.ID],
		Song:       outSongs,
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

	user := strings.TrimSpace(r.FormValue("u"))
	albums, err := s.queryAlbumsForList(r, listType, size, offset, fromYear, toYear, genre)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	out := make([]AlbumID3, 0, len(albums))
	for _, a := range albums {
		out = append(out, toAlbumID3(a))
	}
	s.enrichAlbumsID3(user, out)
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
	items := []Child{c}
	s.enrichSongChildren(strings.TrimSpace(r.FormValue("u")), items)
	resp := okResponse()
	resp.Song = &items[0]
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
		if cids, err := s.store.LookupAlbumCoverIDs(missingIDs); err == nil {
			for id, cid := range cids {
				albumCoverCache[id] = cid
			}
		}
	}
	whitelisted := s.isWhitelisted(r)
	for _, sg := range songs {
		res.Song = append(res.Song, s.toChild(sg, albumCoverCache[sg.AlbumID], whitelisted))
	}

	user := strings.TrimSpace(r.FormValue("u"))
	s.enrichArtistsID3(user, res.Artist)
	s.enrichAlbumsID3(user, res.Album)
	s.enrichSongChildren(user, res.Song)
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
	if a.CoverHash != "" {
		return "cv-" + a.CoverHash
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
		Created:   a.CreatedAt,
	}
}

func (s *Server) toChild(sg db.SongRecord, coverID string, whitelisted bool) Child {
	relPath := sg.SourcePath
	cfg := s.currentCfg()
	if rel, err := filepath.Rel(cfg.MediaRoot, sg.SourcePath); err == nil {
		relPath = filepath.ToSlash(rel)
	}
	sizeBytes := sg.SizeBytes
	if sg.IsCueTrack {
		// Give each CUE-split track a unique virtual path so clients that key their local
		// playback/offline cache by Child.Path (e.g. Symfonium) never collide across tracks.
		ext := filepath.Ext(relPath)
		stem := strings.TrimSuffix(relPath, ext)
		trackIdx := sg.CueIndex
		if trackIdx <= 0 {
			trackIdx = sg.TrackNo
		}
		relPath = fmt.Sprintf("%s [Track %02d]%s", stem, trackIdx, ext)
		if sg.BitRate > 0 && sg.DurationSec > 0 {
			sizeBytes = int64(float64(sg.BitRate) * 1000.0 / 8.0 * sg.DurationSec)
		}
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
		Size:         sizeBytes,
		ContentType:  sg.ContentType,
		Suffix:       sg.Suffix,
		Duration:     int(math.Round(sg.DurationSec)),
		BitRate:      sg.BitRate,
		Path:         relPath,
		AlbumID:      formatAlbumID(sg.AlbumID),
		ArtistID:     formatArtistID(sg.ArtistID),
		Type:         "music",
		IsVideo:      false,
		Created:      sg.CreatedAt,
		SamplingRate: sg.SampleRate,
		ChannelCount: sg.Channels,
	}
	if whitelisted {
		// Whitelisted local networks receive direct play; CUE and rare lossless formats (TAK/APE/TTA)
		// decode losslessly to FLAC (or stream-copy for lossy mixes), and MPC transcodes to the configured
		// compatibility format (default opus; "mpc" streams directly), while WV/WAV stream directly.
		if s.needsLossyCompatTranscode(sg.Suffix) {
			c.TranscodedSuffix, c.TranscodedContentType = targetTranscodeType(s.currentCfg().TranscodeMpcFormat)
		} else if sg.IsCueTrack || needsLosslessDecode(sg.Suffix) {
			if isLosslessSong(sg) {
				c.TranscodedSuffix = "flac"
				c.TranscodedContentType = "audio/flac"
			} else {
				c.TranscodedSuffix = sg.Suffix
				c.TranscodedContentType = sg.ContentType
			}
		}
	} else if s.shouldTranscodeSong(sg) {
		cfg := s.currentCfg()
		if s.needsLossyCompatTranscode(sg.Suffix) && cfg.TranscodeMode != config.TranscodeAll {
			c.TranscodedSuffix, c.TranscodedContentType = targetTranscodeType(cfg.TranscodeMpcFormat)
		} else if cfg.TranscodeMode == config.TranscodeNone && needsLosslessDecode(sg.Suffix) {
			c.TranscodedSuffix = "flac"
			c.TranscodedContentType = "audio/flac"
		} else if sg.IsCueTrack && cfg.TranscodeMode == config.TranscodeNone {
			if isLosslessSong(sg) {
				c.TranscodedSuffix = "flac"
				c.TranscodedContentType = "audio/flac"
			} else {
				c.TranscodedSuffix = sg.Suffix
				c.TranscodedContentType = sg.ContentType
			}
		} else if cfg.TranscodeMode == config.TranscodeAll && sg.IsCueTrack && !isLosslessSong(sg) && s.shouldSkipLossyReencode(sg) {
			c.TranscodedSuffix = sg.Suffix
			c.TranscodedContentType = sg.ContentType
		} else {
			c.TranscodedSuffix, c.TranscodedContentType = targetTranscodeType(cfg.TranscodeFormat)
		}
	} else if sg.IsCueTrack {
		// Lossy CUE mix under lossless-only mode or below lossy_min_bitrate: stream-copy source format.
		c.TranscodedSuffix = sg.Suffix
		c.TranscodedContentType = sg.ContentType
	}
	return c
}

func isLosslessSong(sg db.SongRecord) bool {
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

// needsLosslessDecode reports rare lossless formats that standard Subsonic clients cannot
// natively decode over HTTP and should be decoded losslessly to FLAC (while .wv and .wav stream directly).
func needsLosslessDecode(suffix string) bool {
	switch strings.ToLower(strings.TrimSpace(suffix)) {
	case "tak", "ape", "tta":
		return true
	default:
		return false
	}
}

// needsLossyCompatTranscode reports lossy formats (such as Musepack .mpc) that most clients
// cannot natively decode and must always be transcoded regardless of lossy_min_bitrate,
// unless transcode.mpc_format is explicitly set to "mpc" (direct stream).
func (s *Server) needsLossyCompatTranscode(suffix string) bool {
	if strings.EqualFold(strings.TrimSpace(suffix), "mpc") {
		return !strings.EqualFold(strings.TrimSpace(s.currentCfg().TranscodeMpcFormat), "mpc")
	}
	return false
}

func isLossyFormat(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "mp3", "opus", "ogg", "aac", "m4a":
		return true
	default:
		return false
	}
}

func (s *Server) shouldSkipLossyReencode(sg db.SongRecord) bool {
	minBR := s.currentCfg().TranscodeLossyMinBitRate
	if minBR <= 0 {
		return false
	}
	if isLosslessSong(sg) || s.needsLossyCompatTranscode(sg.Suffix) {
		return false
	}
	return sg.BitRate > 0 && sg.BitRate < minBR
}

func (s *Server) shouldTranscodeSong(sg db.SongRecord) bool {
	if s.needsLossyCompatTranscode(sg.Suffix) {
		return true
	}
	switch s.currentCfg().TranscodeMode {
	case config.TranscodeAll:
		if isLosslessSong(sg) || sg.IsCueTrack {
			return true
		}
		return !s.shouldSkipLossyReencode(sg)
	case config.TranscodeLossless:
		return isLosslessSong(sg)
	case config.TranscodeNone:
		// TAK/APE/TTA and CUE-split tracks still require slicing/decoding for standard clients.
		return sg.IsCueTrack || needsLosslessDecode(sg.Suffix)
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

func groupArtistsByIndex(artists []db.ArtistRecord, prefixID bool) []Index {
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
		idStr := formatArtistID(a.ID)
		if prefixID {
			idStr = fmt.Sprintf("ar-%d", a.ID)
		}
		buckets[key] = append(buckets[key], ArtistID3{
			ID:         idStr,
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

func toAlbumChild(a db.AlbumRecord) Child {
	return Child{
		ID:       fmt.Sprintf("al-%d", a.ID),
		Parent:   fmt.Sprintf("ar-%d", a.ArtistID),
		IsDir:    true,
		Title:    a.Name,
		Album:    a.Name,
		Artist:   a.ArtistName,
		Year:     a.Year,
		Genre:    a.Genre,
		CoverArt: albumCoverID(a),
		Duration: int(math.Round(a.DurationSec)),
		AlbumID:  formatAlbumID(a.ID),
		ArtistID: formatArtistID(a.ArtistID),
		Created:  a.CreatedAt,
	}
}

func (s *Server) handleGetAlbumList(w http.ResponseWriter, r *http.Request) {
	listType := strings.TrimSpace(r.FormValue("type"))
	if listType == "" {
		listType = "alphabeticalByName"
	}
	albums, err := s.queryAlbumsForList(
		r,
		listType,
		parseIntDefault(r.FormValue("size"), 10),
		parseIntDefault(r.FormValue("offset"), 0),
		parseIntDefault(r.FormValue("fromYear"), 0),
		parseIntDefault(r.FormValue("toYear"), 0),
		strings.TrimSpace(r.FormValue("genre")),
	)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	out := make([]Child, 0, len(albums))
	for _, a := range albums {
		out = append(out, toAlbumChild(a))
	}
	s.enrichAlbumChildren(strings.TrimSpace(r.FormValue("u")), out)
	resp := okResponse()
	resp.AlbumList = &AlbumList{Album: out}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetMusicDirectory(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(r.FormValue("id"))
	id, ok := parseIDParam(rawID)
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}

	if strings.HasPrefix(rawID, "ar-") {
		artist, err := s.store.GetArtistByID(id)
		if err != nil {
			s.writeResponse(w, r, errResponse(0, err.Error()))
			return
		}
		if artist == nil {
			s.writeResponse(w, r, errResponse(70, "Directory not found"))
			return
		}
		albums, err := s.store.ListAlbumsByArtist(artist.ID)
		if err != nil {
			s.writeResponse(w, r, errResponse(0, err.Error()))
			return
		}
		children := make([]Child, 0, len(albums))
		for _, a := range albums {
			children = append(children, toAlbumChild(a))
		}
		resp := okResponse()
		resp.Directory = &Directory{ID: rawID, Name: artist.Name, Child: children}
		s.writeResponse(w, r, resp)
		return
	}

	album, err := s.store.GetAlbumByID(id)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if album != nil {
		songs, err := s.store.ListSongsByAlbum(album.ID)
		if err != nil {
			s.writeResponse(w, r, errResponse(0, err.Error()))
			return
		}
		whitelisted := s.isWhitelisted(r)
		coverID := albumCoverID(*album)
		children := make([]Child, 0, len(songs))
		for _, sg := range songs {
			children = append(children, s.toChild(sg, coverID, whitelisted))
		}
		resp := okResponse()
		resp.Directory = &Directory{
			ID:     rawID,
			Parent: fmt.Sprintf("ar-%d", album.ArtistID),
			Name:   album.Name,
			Child:  children,
		}
		s.writeResponse(w, r, resp)
		return
	}

	artist, err := s.store.GetArtistByID(id)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	if artist == nil {
		s.writeResponse(w, r, errResponse(70, "Directory not found"))
		return
	}
	albums, err := s.store.ListAlbumsByArtist(artist.ID)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	children := make([]Child, 0, len(albums))
	for _, a := range albums {
		children = append(children, toAlbumChild(a))
	}
	resp := okResponse()
	resp.Directory = &Directory{ID: rawID, Name: artist.Name, Child: children}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetGenres(w http.ResponseWriter, r *http.Request) {
	genres, err := s.store.ListGenres()
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	out := make([]Genre, 0, len(genres))
	for _, g := range genres {
		out = append(out, Genre{Value: g.Name, SongCount: g.SongCount, AlbumCount: g.AlbumCount})
	}
	resp := okResponse()
	resp.Genres = &Genres{Genre: out}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetSongsByGenre(w http.ResponseWriter, r *http.Request) {
	genre := strings.TrimSpace(r.FormValue("genre"))
	if genre == "" {
		s.writeResponse(w, r, errResponse(10, "Missing parameter 'genre'"))
		return
	}
	songs, err := s.store.ListSongsByGenre(genre, parseIntDefault(r.FormValue("count"), 10), parseIntDefault(r.FormValue("offset"), 0))
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	resp := okResponse()
	resp.SongsByGenre = &SongsList{Song: s.songsToChildren(r, songs)}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetRandomSongs(w http.ResponseWriter, r *http.Request) {
	songs, err := s.store.ListRandomSongs(
		parseIntDefault(r.FormValue("size"), 10),
		strings.TrimSpace(r.FormValue("genre")),
		parseIntDefault(r.FormValue("fromYear"), 0),
		parseIntDefault(r.FormValue("toYear"), 0),
	)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	resp := okResponse()
	resp.RandomSongs = &SongsList{Song: s.songsToChildren(r, songs)}
	s.writeResponse(w, r, resp)
}

func (s *Server) songsToChildren(r *http.Request, songs []db.SongRecord) []Child {
	if len(songs) == 0 {
		return nil
	}
	seen := make(map[int64]bool)
	var ids []int64
	for _, sg := range songs {
		if !seen[sg.AlbumID] {
			seen[sg.AlbumID] = true
			ids = append(ids, sg.AlbumID)
		}
	}
	coverMap := make(map[int64]string, len(ids))
	if cids, err := s.store.LookupAlbumCoverIDs(ids); err == nil {
		for id, cid := range cids {
			coverMap[id] = cid
		}
	}
	whitelisted := s.isWhitelisted(r)
	out := make([]Child, 0, len(songs))
	for _, sg := range songs {
		out = append(out, s.toChild(sg, coverMap[sg.AlbumID], whitelisted))
	}
	s.enrichSongChildren(strings.TrimSpace(r.FormValue("u")), out)
	return out
}

func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.FormValue("username"))
	if username == "" {
		username = strings.TrimSpace(r.FormValue("u"))
	}
	resp := okResponse()
	resp.User = &User{
		Username:            username,
		Email:               "local@mini-subsonic",
		ScrobblingEnabled:   true,
		AdminRole:           true,
		SettingsRole:        true,
		DownloadRole:        true,
		UploadRole:          false,
		PlaylistRole:        true,
		CoverArtRole:        true,
		CommentRole:         true,
		PodcastRole:         false,
		StreamRole:          true,
		JukeboxRole:         false,
		ShareRole:           false,
		VideoConversionRole: false,
		Folder:              []int{1},
	}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetInternetRadioStations(w http.ResponseWriter, r *http.Request) {
	resp := okResponse()
	resp.InternetRadioStations = &EmptyContainer{}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetBookmarks(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("u"))
	bms, err := s.store.ListBookmarks(user)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}

	var albumIDs []int64
	seen := make(map[int64]bool)
	for _, bm := range bms {
		if !seen[bm.Song.AlbumID] {
			seen[bm.Song.AlbumID] = true
			albumIDs = append(albumIDs, bm.Song.AlbumID)
		}
	}
	coverMap, _ := s.store.LookupAlbumCoverIDs(albumIDs)
	whitelisted := s.isWhitelisted(r)

	out := make([]Bookmark, 0, len(bms))
	for _, bm := range bms {
		out = append(out, Bookmark{
			Position: bm.PositionMs,
			Username: bm.Username,
			Comment:  bm.Comment,
			Created:  bm.CreatedAt,
			Changed:  bm.ChangedAt,
			Entry:    s.toChild(bm.Song, coverMap[bm.Song.AlbumID], whitelisted),
		})
	}
	resp := okResponse()
	resp.Bookmarks = &Bookmarks{Bookmark: out}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleCreateBookmark(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("u"))
	id, ok := parseIDParam(r.FormValue("id"))
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	posRaw := strings.TrimSpace(r.FormValue("position"))
	pos, err := strconv.ParseInt(posRaw, 10, 64)
	if err != nil || pos < 0 {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'position'"))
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
	comment := strings.TrimSpace(r.FormValue("comment"))
	if err := s.store.UpsertBookmark(user, song.ID, pos, comment); err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	s.writeResponse(w, r, okResponse())
}

func (s *Server) handleDeleteBookmark(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("u"))
	id, ok := parseIDParam(r.FormValue("id"))
	if !ok {
		s.writeResponse(w, r, errResponse(10, "Missing or invalid parameter 'id'"))
		return
	}
	if err := s.store.DeleteBookmark(user, id); err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	s.writeResponse(w, r, okResponse())
}

func (s *Server) handleGetNowPlaying(w http.ResponseWriter, r *http.Request) {
	resp := okResponse()
	resp.NowPlaying = &EmptyContainer{}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetArtistInfo2(w http.ResponseWriter, r *http.Request) {
	resp := okResponse()
	resp.ArtistInfo2 = &EmptyContainer{}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetAlbumInfo2(w http.ResponseWriter, r *http.Request) {
	resp := okResponse()
	resp.AlbumInfo = &EmptyContainer{}
	s.writeResponse(w, r, resp)
}

func (s *Server) handleGetTopSongs(w http.ResponseWriter, r *http.Request) {
	user := strings.TrimSpace(r.FormValue("u"))
	artist := strings.TrimSpace(r.FormValue("artist"))
	count := parseIntDefault(r.FormValue("count"), 50)
	songs, err := s.store.ListTopSongsByArtist(user, artist, count)
	if err != nil {
		s.writeResponse(w, r, errResponse(0, err.Error()))
		return
	}
	resp := okResponse()
	resp.TopSongs = &SongsList{Song: s.songsToChildren(r, songs)}
	s.writeResponse(w, r, resp)
}

// handleGetLyrics and handleGetLyricsBySongId are implemented in lyrics.go.
