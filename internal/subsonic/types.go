package subsonic

import "encoding/xml"

const (
	APIVersion    = "1.16.1"
	ServerType    = "mini-subsonic"
	ServerVersion = "0.1.0"
	XMLNamespace  = "http://subsonic.org/restapi"
)

type jsonEnvelope struct {
	Response *Response `json:"subsonic-response"`
}

type Response struct {
	XMLName         xml.Name                `xml:"subsonic-response" json:"-"`
	Xmlns           string                  `xml:"xmlns,attr" json:"-"`
	Status          string                  `xml:"status,attr" json:"status"`
	Version         string                  `xml:"version,attr" json:"version"`
	Type            string                  `xml:"type,attr" json:"type"`
	ServerVersion   string                  `xml:"serverVersion,attr" json:"serverVersion"`
	OpenSubsonic    bool                    `xml:"openSubsonic,attr" json:"openSubsonic"`
	Error           *APIError               `xml:"error,omitempty" json:"error,omitempty"`
	License         *License                `xml:"license,omitempty" json:"license,omitempty"`
	OpenSubsonicExt []OpenSubsonicExtension `xml:"openSubsonicExtensions,omitempty" json:"openSubsonicExtensions,omitempty"`
	MusicFolders    *MusicFolders           `xml:"musicFolders,omitempty" json:"musicFolders,omitempty"`
	Indexes         *Indexes                `xml:"indexes,omitempty" json:"indexes,omitempty"`
	Artists         *ArtistsID3             `xml:"artists,omitempty" json:"artists,omitempty"`
	Artist          *ArtistWithAlbumsID3    `xml:"artist,omitempty" json:"artist,omitempty"`
	Album           *AlbumWithSongsID3      `xml:"album,omitempty" json:"album,omitempty"`
	AlbumList2      *AlbumList2             `xml:"albumList2,omitempty" json:"albumList2,omitempty"`
	Song            *Child                  `xml:"song,omitempty" json:"song,omitempty"`
	SearchResult3   *SearchResult3          `xml:"searchResult3,omitempty" json:"searchResult3,omitempty"`
	ScanStatus      *ScanStatus             `xml:"scanStatus,omitempty" json:"scanStatus,omitempty"`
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
}

type ArtistWithAlbumsID3 struct {
	ID         string     `xml:"id,attr" json:"id"`
	Name       string     `xml:"name,attr" json:"name"`
	AlbumCount int        `xml:"albumCount,attr" json:"albumCount"`
	Album      []AlbumID3 `xml:"album,omitempty" json:"album,omitempty"`
}

type AlbumID3 struct {
	ID        string `xml:"id,attr" json:"id"`
	Name      string `xml:"name,attr" json:"name"`
	Artist    string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	ArtistID  string `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	CoverArt  string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	SongCount int    `xml:"songCount,attr" json:"songCount"`
	Duration  int    `xml:"duration,attr" json:"duration"`
	Year      int    `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre     string `xml:"genre,attr,omitempty" json:"genre,omitempty"`
}

type AlbumWithSongsID3 struct {
	ID        string  `xml:"id,attr" json:"id"`
	Name      string  `xml:"name,attr" json:"name"`
	Artist    string  `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	ArtistID  string  `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	CoverArt  string  `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	SongCount int     `xml:"songCount,attr" json:"songCount"`
	Duration  int     `xml:"duration,attr" json:"duration"`
	Year      int     `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre     string  `xml:"genre,attr,omitempty" json:"genre,omitempty"`
	Song      []Child `xml:"song,omitempty" json:"song,omitempty"`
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
	SamplingRate          int    `xml:"samplingRate,attr,omitempty" json:"samplingRate,omitempty"`
	ChannelCount          int    `xml:"channelCount,attr,omitempty" json:"channelCount,omitempty"`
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
