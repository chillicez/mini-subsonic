package subsonic

import "encoding/xml"

const (
	APIVersion    = "1.16.1"
	ServerType    = "mini-subsonic"
	ServerVersion = "0.10.1"
	XMLNamespace  = "http://subsonic.org/restapi"
)

type jsonEnvelope struct {
	Response *Response `json:"subsonic-response"`
}

type Response struct {
	XMLName               xml.Name                `xml:"subsonic-response" json:"-"`
	Xmlns                 string                  `xml:"xmlns,attr" json:"-"`
	Status                string                  `xml:"status,attr" json:"status"`
	Version               string                  `xml:"version,attr" json:"version"`
	Type                  string                  `xml:"type,attr" json:"type"`
	ServerVersion         string                  `xml:"serverVersion,attr" json:"serverVersion"`
	OpenSubsonic          bool                    `xml:"openSubsonic,attr" json:"openSubsonic"`
	Error                 *APIError               `xml:"error,omitempty" json:"error,omitempty"`
	License               *License                `xml:"license,omitempty" json:"license,omitempty"`
	OpenSubsonicExt       []OpenSubsonicExtension `xml:"openSubsonicExtensions,omitempty" json:"openSubsonicExtensions,omitempty"`
	MusicFolders          *MusicFolders           `xml:"musicFolders,omitempty" json:"musicFolders,omitempty"`
	Indexes               *Indexes                `xml:"indexes,omitempty" json:"indexes,omitempty"`
	Artists               *ArtistsID3             `xml:"artists,omitempty" json:"artists,omitempty"`
	Artist                *ArtistWithAlbumsID3    `xml:"artist,omitempty" json:"artist,omitempty"`
	Album                 *AlbumWithSongsID3      `xml:"album,omitempty" json:"album,omitempty"`
	AlbumList             *AlbumList              `xml:"albumList,omitempty" json:"albumList,omitempty"`
	AlbumList2            *AlbumList2             `xml:"albumList2,omitempty" json:"albumList2,omitempty"`
	Directory             *Directory              `xml:"directory,omitempty" json:"directory,omitempty"`
	Song                  *Child                  `xml:"song,omitempty" json:"song,omitempty"`
	RandomSongs           *SongsList              `xml:"randomSongs,omitempty" json:"randomSongs,omitempty"`
	SongsByGenre          *SongsList              `xml:"songsByGenre,omitempty" json:"songsByGenre,omitempty"`
	SimilarSongs          *SongsList              `xml:"similarSongs,omitempty" json:"similarSongs,omitempty"`
	SimilarSongs2         *SongsList              `xml:"similarSongs2,omitempty" json:"similarSongs2,omitempty"`
	TopSongs              *SongsList              `xml:"topSongs,omitempty" json:"topSongs,omitempty"`
	Genres                *Genres                 `xml:"genres,omitempty" json:"genres,omitempty"`
	User                  *User                   `xml:"user,omitempty" json:"user,omitempty"`
	Playlists             *Playlists              `xml:"playlists,omitempty" json:"playlists,omitempty"`
	Playlist              *PlaylistWithSongs      `xml:"playlist,omitempty" json:"playlist,omitempty"`
	Starred               *Starred                `xml:"starred,omitempty" json:"starred,omitempty"`
	Starred2              *Starred2               `xml:"starred2,omitempty" json:"starred2,omitempty"`
	InternetRadioStations *EmptyContainer         `xml:"internetRadioStations,omitempty" json:"internetRadioStations,omitempty"`
	Bookmarks             *Bookmarks              `xml:"bookmarks,omitempty" json:"bookmarks,omitempty"`
	PlayQueue             *PlayQueue              `xml:"playQueue,omitempty" json:"playQueue,omitempty"`
	NowPlaying            *EmptyContainer         `xml:"nowPlaying,omitempty" json:"nowPlaying,omitempty"`
	ArtistInfo2           *EmptyContainer         `xml:"artistInfo2,omitempty" json:"artistInfo2,omitempty"`
	AlbumInfo             *EmptyContainer         `xml:"albumInfo,omitempty" json:"albumInfo,omitempty"`
	Lyrics                *Lyrics                 `xml:"lyrics,omitempty" json:"lyrics,omitempty"`
	LyricsList            *LyricsList             `xml:"lyricsList,omitempty" json:"lyricsList,omitempty"`
	SearchResult3         *SearchResult3          `xml:"searchResult3,omitempty" json:"searchResult3,omitempty"`
	ScanStatus            *ScanStatus             `xml:"scanStatus,omitempty" json:"scanStatus,omitempty"`
}

type APIError struct {
	Code    int    `xml:"code,attr" json:"code"`
	Message string `xml:"message,attr" json:"message"`
}

type License struct {
	Valid          bool   `xml:"valid,attr" json:"valid"`
	Email          string `xml:"email,attr,omitempty" json:"email,omitempty"`
	LicenseExpires string `xml:"licenseExpires,attr,omitempty" json:"licenseExpires,omitempty"`
}

type OpenSubsonicExtension struct {
	Name     string `xml:"name,attr" json:"name"`
	Versions []int  `xml:"versions,attr" json:"versions"`
}

type MusicFolders struct {
	MusicFolder []MusicFolder `xml:"musicFolder" json:"musicFolder"`
}

type MusicFolder struct {
	ID   int    `xml:"id,attr" json:"id"`
	Name string `xml:"name,attr" json:"name"`
}

type Indexes struct {
	LastModified    int64   `xml:"lastModified,attr" json:"lastModified"`
	IgnoredArticles string  `xml:"ignoredArticles,attr" json:"ignoredArticles"`
	Index           []Index `xml:"index,omitempty" json:"index,omitempty"`
}

type ArtistsID3 struct {
	IgnoredArticles string  `xml:"ignoredArticles,attr" json:"ignoredArticles"`
	Index           []Index `xml:"index,omitempty" json:"index,omitempty"`
}

type Index struct {
	Name   string      `xml:"name,attr" json:"name"`
	Artist []ArtistID3 `xml:"artist,omitempty" json:"artist,omitempty"`
}

type ArtistID3 struct {
	ID         string `xml:"id,attr" json:"id"`
	Name       string `xml:"name,attr" json:"name"`
	AlbumCount int    `xml:"albumCount,attr" json:"albumCount"`
	Starred    string `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating int    `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
}

type ArtistWithAlbumsID3 struct {
	ID         string     `xml:"id,attr" json:"id"`
	Name       string     `xml:"name,attr" json:"name"`
	AlbumCount int        `xml:"albumCount,attr" json:"albumCount"`
	Starred    string     `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating int        `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	Album      []AlbumID3 `xml:"album,omitempty" json:"album,omitempty"`
}

type AlbumID3 struct {
	ID         string `xml:"id,attr" json:"id"`
	Name       string `xml:"name,attr" json:"name"`
	Artist     string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	ArtistID   string `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	CoverArt   string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	SongCount  int    `xml:"songCount,attr" json:"songCount"`
	Duration   int    `xml:"duration,attr" json:"duration"`
	Year       int    `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre      string `xml:"genre,attr,omitempty" json:"genre,omitempty"`
	Created    string `xml:"created,attr,omitempty" json:"created,omitempty"`
	Starred    string `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating int    `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
}

type AlbumWithSongsID3 struct {
	ID         string  `xml:"id,attr" json:"id"`
	Name       string  `xml:"name,attr" json:"name"`
	Artist     string  `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	ArtistID   string  `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	CoverArt   string  `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	SongCount  int     `xml:"songCount,attr" json:"songCount"`
	Duration   int     `xml:"duration,attr" json:"duration"`
	Year       int     `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre      string  `xml:"genre,attr,omitempty" json:"genre,omitempty"`
	Created    string  `xml:"created,attr,omitempty" json:"created,omitempty"`
	Starred    string  `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating int     `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	Song       []Child `xml:"song,omitempty" json:"song,omitempty"`
}

type AlbumList2 struct {
	Album []AlbumID3 `xml:"album,omitempty" json:"album,omitempty"`
}

type Child struct {
	ID                    string `xml:"id,attr" json:"id"`
	Parent                string `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	IsDir                 bool   `xml:"isDir,attr" json:"isDir"`
	Title                 string `xml:"title,attr" json:"title"`
	Album                 string `xml:"album,attr,omitempty" json:"album,omitempty"`
	Artist                string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	Track                 int    `xml:"track,attr,omitempty" json:"track,omitempty"`
	DiscNumber            int    `xml:"discNumber,attr,omitempty" json:"discNumber,omitempty"`
	Year                  int    `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre                 string `xml:"genre,attr,omitempty" json:"genre,omitempty"`
	CoverArt              string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	Size                  int64  `xml:"size,attr,omitempty" json:"size,omitempty"`
	ContentType           string `xml:"contentType,attr,omitempty" json:"contentType,omitempty"`
	Suffix                string `xml:"suffix,attr,omitempty" json:"suffix,omitempty"`
	TranscodedContentType string `xml:"transcodedContentType,attr,omitempty" json:"transcodedContentType,omitempty"`
	TranscodedSuffix      string `xml:"transcodedSuffix,attr,omitempty" json:"transcodedSuffix,omitempty"`
	Duration              int    `xml:"duration,attr,omitempty" json:"duration,omitempty"`
	BitRate               int    `xml:"bitRate,attr,omitempty" json:"bitRate,omitempty"`
	Path                  string `xml:"path,attr,omitempty" json:"path,omitempty"`
	AlbumID               string `xml:"albumId,attr,omitempty" json:"albumId,omitempty"`
	ArtistID              string `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	Type                  string `xml:"type,attr,omitempty" json:"type,omitempty"`
	IsVideo               bool   `xml:"isVideo,attr" json:"isVideo"`
	Created               string `xml:"created,attr,omitempty" json:"created,omitempty"`
	SamplingRate          int    `xml:"samplingRate,attr,omitempty" json:"samplingRate,omitempty"`
	ChannelCount          int    `xml:"channelCount,attr,omitempty" json:"channelCount,omitempty"`
	Starred               string `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating            int    `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	PlayCount             int    `xml:"playCount,attr,omitempty" json:"playCount,omitempty"`
	Played                string `xml:"played,attr,omitempty" json:"played,omitempty"`
}

type SearchResult3 struct {
	Artist []ArtistID3 `xml:"artist,omitempty" json:"artist,omitempty"`
	Album  []AlbumID3  `xml:"album,omitempty" json:"album,omitempty"`
	Song   []Child     `xml:"song,omitempty" json:"song,omitempty"`
}

type ScanStatus struct {
	Scanning    bool   `xml:"scanning,attr" json:"scanning"`
	Count       int    `xml:"count,attr" json:"count"`
	FolderCount int    `xml:"folderCount,attr,omitempty" json:"folderCount,omitempty"`
	LastScan    string `xml:"lastScan,attr,omitempty" json:"lastScan,omitempty"`
}

func okResponse() *Response {
	return &Response{
		Xmlns:         XMLNamespace,
		Status:        "ok",
		Version:       APIVersion,
		Type:          ServerType,
		ServerVersion: ServerVersion,
		OpenSubsonic:  true,
	}
}

func errResponse(code int, msg string) *Response {
	r := okResponse()
	r.Status = "failed"
	r.Error = &APIError{Code: code, Message: msg}
	return r
}

type AlbumList struct {
	Album []Child `xml:"album,omitempty" json:"album,omitempty"`
}

type Directory struct {
	ID     string  `xml:"id,attr" json:"id"`
	Parent string  `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	Name   string  `xml:"name,attr" json:"name"`
	Child  []Child `xml:"child,omitempty" json:"child,omitempty"`
}

type SongsList struct {
	Song []Child `xml:"song,omitempty" json:"song,omitempty"`
}

type Genres struct {
	Genre []Genre `xml:"genre,omitempty" json:"genre,omitempty"`
}

type Genre struct {
	Value      string `xml:",chardata" json:"value"`
	SongCount  int    `xml:"songCount,attr" json:"songCount"`
	AlbumCount int    `xml:"albumCount,attr" json:"albumCount"`
}

type User struct {
	Username            string `xml:"username,attr" json:"username"`
	Email               string `xml:"email,attr,omitempty" json:"email,omitempty"`
	ScrobblingEnabled   bool   `xml:"scrobblingEnabled,attr" json:"scrobblingEnabled"`
	AdminRole           bool   `xml:"adminRole,attr" json:"adminRole"`
	SettingsRole        bool   `xml:"settingsRole,attr" json:"settingsRole"`
	DownloadRole        bool   `xml:"downloadRole,attr" json:"downloadRole"`
	UploadRole          bool   `xml:"uploadRole,attr" json:"uploadRole"`
	PlaylistRole        bool   `xml:"playlistRole,attr" json:"playlistRole"`
	CoverArtRole        bool   `xml:"coverArtRole,attr" json:"coverArtRole"`
	CommentRole         bool   `xml:"commentRole,attr" json:"commentRole"`
	PodcastRole         bool   `xml:"podcastRole,attr" json:"podcastRole"`
	StreamRole          bool   `xml:"streamRole,attr" json:"streamRole"`
	JukeboxRole         bool   `xml:"jukeboxRole,attr" json:"jukeboxRole"`
	ShareRole           bool   `xml:"shareRole,attr" json:"shareRole"`
	VideoConversionRole bool   `xml:"videoConversionRole,attr" json:"videoConversionRole"`
	Folder              []int  `xml:"folder,omitempty" json:"folder,omitempty"`
}

type Playlists struct {
	Playlist []Playlist `xml:"playlist,omitempty" json:"playlist,omitempty"`
}

type Playlist struct {
	ID        string `xml:"id,attr" json:"id"`
	Name      string `xml:"name,attr" json:"name"`
	Comment   string `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	Owner     string `xml:"owner,attr,omitempty" json:"owner,omitempty"`
	Public    bool   `xml:"public,attr" json:"public"`
	SongCount int    `xml:"songCount,attr" json:"songCount"`
	Duration  int    `xml:"duration,attr" json:"duration"`
	Created   string `xml:"created,attr,omitempty" json:"created,omitempty"`
	Changed   string `xml:"changed,attr,omitempty" json:"changed,omitempty"`
	CoverArt  string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
}

type PlaylistWithSongs struct {
	ID        string  `xml:"id,attr" json:"id"`
	Name      string  `xml:"name,attr" json:"name"`
	Comment   string  `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	Owner     string  `xml:"owner,attr,omitempty" json:"owner,omitempty"`
	Public    bool    `xml:"public,attr" json:"public"`
	SongCount int     `xml:"songCount,attr" json:"songCount"`
	Duration  int     `xml:"duration,attr" json:"duration"`
	Created   string  `xml:"created,attr,omitempty" json:"created,omitempty"`
	Changed   string  `xml:"changed,attr,omitempty" json:"changed,omitempty"`
	CoverArt  string  `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	Entry     []Child `xml:"entry,omitempty" json:"entry,omitempty"`
}

type Starred struct {
	Artist []ArtistID3 `xml:"artist,omitempty" json:"artist,omitempty"`
	Album  []Child     `xml:"album,omitempty" json:"album,omitempty"`
	Song   []Child     `xml:"song,omitempty" json:"song,omitempty"`
}

type Starred2 struct {
	Artist []ArtistID3 `xml:"artist,omitempty" json:"artist,omitempty"`
	Album  []AlbumID3  `xml:"album,omitempty" json:"album,omitempty"`
	Song   []Child     `xml:"song,omitempty" json:"song,omitempty"`
}

type EmptyContainer struct{}

type Lyrics struct {
	Artist string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	Title  string `xml:"title,attr,omitempty" json:"title,omitempty"`
	Value  string `xml:",chardata" json:"value,omitempty"`
}

type LyricsList struct {
	StructuredLyrics []StructuredLyrics `xml:"structuredLyrics,omitempty" json:"structuredLyrics,omitempty"`
}

type StructuredLyrics struct {
	DisplayArtist string       `xml:"displayArtist,attr,omitempty" json:"displayArtist,omitempty"`
	DisplayTitle  string       `xml:"displayTitle,attr,omitempty" json:"displayTitle,omitempty"`
	Lang          string       `xml:"lang,attr" json:"lang"`
	Synced        bool         `xml:"synced,attr" json:"synced"`
	Line          []LyricsLine `xml:"line,omitempty" json:"line,omitempty"`
}

type LyricsLine struct {
	Start *int64 `xml:"start,attr,omitempty" json:"start,omitempty"`
	Value string `xml:",chardata" json:"value"`
}

type Bookmarks struct {
	Bookmark []Bookmark `xml:"bookmark,omitempty" json:"bookmark,omitempty"`
}

type Bookmark struct {
	Position int64  `xml:"position,attr" json:"position"`
	Username string `xml:"username,attr" json:"username"`
	Comment  string `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	Created  string `xml:"created,attr" json:"created"`
	Changed  string `xml:"changed,attr" json:"changed"`
	Entry    Child  `xml:"entry" json:"entry"`
}

type PlayQueue struct {
	Current   string  `xml:"current,attr,omitempty" json:"current,omitempty"`
	Position  int64   `xml:"position,attr,omitempty" json:"position,omitempty"`
	Username  string  `xml:"username,attr" json:"username"`
	Changed   string  `xml:"changed,attr,omitempty" json:"changed,omitempty"`
	ChangedBy string  `xml:"changedBy,attr,omitempty" json:"changedBy,omitempty"`
	Entry     []Child `xml:"entry,omitempty" json:"entry,omitempty"`
}
