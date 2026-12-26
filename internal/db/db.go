package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS artists (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	name        TEXT NOT NULL UNIQUE,
	album_count INTEGER NOT NULL DEFAULT 0,
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS albums (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	artist_id         INTEGER NOT NULL REFERENCES artists(id),
	name              TEXT NOT NULL,
	artist_name       TEXT NOT NULL,
	dir_path          TEXT NOT NULL,
	year              INTEGER NOT NULL DEFAULT 0,
	genre             TEXT NOT NULL DEFAULT '',
	cover_source_type TEXT NOT NULL DEFAULT 'none',
	cover_source_path TEXT NOT NULL DEFAULT '',
	cover_hash        TEXT NOT NULL DEFAULT '',
	song_count        INTEGER NOT NULL DEFAULT 0,
	duration_sec      REAL NOT NULL DEFAULT 0,
	created_at        TEXT NOT NULL,
	updated_at        TEXT NOT NULL,
	UNIQUE(dir_path, name)
);

CREATE TABLE IF NOT EXISTS songs (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	album_id     INTEGER NOT NULL REFERENCES albums(id) ON DELETE CASCADE,
	artist_id    INTEGER NOT NULL REFERENCES artists(id),
	source_path  TEXT NOT NULL,
	cue_index    INTEGER NOT NULL DEFAULT 0,
	track_no     INTEGER NOT NULL DEFAULT 0,
	disc_no      INTEGER NOT NULL DEFAULT 1,
	title        TEXT NOT NULL,
	artist       TEXT NOT NULL,
	album        TEXT NOT NULL,
	album_artist TEXT NOT NULL DEFAULT '',
	year         INTEGER NOT NULL DEFAULT 0,
	genre        TEXT NOT NULL DEFAULT '',
	duration_sec REAL NOT NULL DEFAULT 0,
	start_sec    REAL NOT NULL DEFAULT 0,
	end_sec      REAL,
	is_cue_track INTEGER NOT NULL DEFAULT 0,
	suffix       TEXT NOT NULL,
	bit_rate     INTEGER NOT NULL DEFAULT 0,
	sample_rate  INTEGER NOT NULL DEFAULT 0,
	channels     INTEGER NOT NULL DEFAULT 0,
	size_bytes   INTEGER NOT NULL DEFAULT 0,
	content_type TEXT NOT NULL,
	file_mtime   INTEGER NOT NULL DEFAULT 0,
	content_fp   TEXT NOT NULL DEFAULT '',
	mbid         TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL,
	UNIQUE(source_path, is_cue_track, cue_index)
);

CREATE TABLE IF NOT EXISTS meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_artists_name_nocase ON artists(name COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_albums_artist_id    ON albums(artist_id);
CREATE INDEX IF NOT EXISTS idx_albums_name_nocase  ON albums(name COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_albums_year         ON albums(year);
CREATE INDEX IF NOT EXISTS idx_albums_genre        ON albums(genre COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_songs_album_order   ON songs(album_id, disc_no, track_no, id);
CREATE INDEX IF NOT EXISTS idx_songs_artist_id     ON songs(artist_id);
CREATE INDEX IF NOT EXISTS idx_songs_source_path   ON songs(source_path);
CREATE INDEX IF NOT EXISTS idx_songs_genre_id      ON songs(genre COLLATE NOCASE, id);
CREATE INDEX IF NOT EXISTS idx_songs_year          ON songs(year);
CREATE INDEX IF NOT EXISTS idx_songs_title_nocase  ON songs(title COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_songs_artist_nocase ON songs(artist COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_songs_album_artist_nocase ON songs(album_artist COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_songs_content_fp    ON songs(content_fp);
CREATE INDEX IF NOT EXISTS idx_songs_mbid          ON songs(mbid);
`

const userSchemaSQL = `
CREATE TABLE IF NOT EXISTS users (
	username   TEXT PRIMARY KEY,
	password   TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS bookmarks (
	username    TEXT NOT NULL,
	song_key    TEXT NOT NULL,
	title       TEXT NOT NULL DEFAULT '',
	album       TEXT NOT NULL DEFAULT '',
	artist      TEXT NOT NULL DEFAULT '',
	year        INTEGER NOT NULL DEFAULT 0,
	position_ms INTEGER NOT NULL DEFAULT 0,
	comment     TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	changed_at  TEXT NOT NULL,
	PRIMARY KEY (username, song_key)
);

CREATE TABLE IF NOT EXISTS starred (
	username   TEXT NOT NULL,
	item_type  TEXT NOT NULL, -- 'song', 'album', 'artist'
	item_key   TEXT NOT NULL,
	title      TEXT NOT NULL DEFAULT '',
	album      TEXT NOT NULL DEFAULT '',
	artist     TEXT NOT NULL DEFAULT '',
	year       INTEGER NOT NULL DEFAULT 0,
	starred_at TEXT NOT NULL,
	PRIMARY KEY (username, item_type, item_key)
);

CREATE TABLE IF NOT EXISTS ratings (
	username   TEXT NOT NULL,
	item_type  TEXT NOT NULL, -- 'song', 'album', 'artist'
	item_key   TEXT NOT NULL,
	title      TEXT NOT NULL DEFAULT '',
	album      TEXT NOT NULL DEFAULT '',
	artist     TEXT NOT NULL DEFAULT '',
	year       INTEGER NOT NULL DEFAULT 0,
	rating     INTEGER NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (username, item_type, item_key)
);

CREATE TABLE IF NOT EXISTS play_stats (
	username        TEXT NOT NULL,
	song_key        TEXT NOT NULL,
	title           TEXT NOT NULL DEFAULT '',
	album           TEXT NOT NULL DEFAULT '',
	artist          TEXT NOT NULL DEFAULT '',
	year            INTEGER NOT NULL DEFAULT 0,
	play_count      INTEGER NOT NULL DEFAULT 0,
	first_played_at TEXT NOT NULL,
	last_played_at  TEXT NOT NULL,
	PRIMARY KEY (username, song_key)
);

CREATE INDEX IF NOT EXISTS idx_user_bookmarks_user        ON bookmarks(username);
CREATE INDEX IF NOT EXISTS idx_user_starred_user_type     ON starred(username, item_type);
CREATE INDEX IF NOT EXISTS idx_user_ratings_user_type     ON ratings(username, item_type);
CREATE INDEX IF NOT EXISTS idx_user_play_stats_user_last  ON play_stats(username, last_played_at DESC);
CREATE INDEX IF NOT EXISTS idx_user_play_stats_user_count ON play_stats(username, play_count DESC);

CREATE TABLE IF NOT EXISTS playlists (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	username   TEXT NOT NULL,
	name       TEXT NOT NULL,
	comment    TEXT NOT NULL DEFAULT '',
	is_public  INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	changed_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS playlist_songs (
	playlist_id INTEGER NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
	position    INTEGER NOT NULL,
	song_key    TEXT NOT NULL,
	title       TEXT NOT NULL DEFAULT '',
	album       TEXT NOT NULL DEFAULT '',
	artist      TEXT NOT NULL DEFAULT '',
	year        INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (playlist_id, position)
);

CREATE INDEX IF NOT EXISTS idx_user_playlists_user ON playlists(username);

CREATE TABLE IF NOT EXISTS play_queue (
	username         TEXT PRIMARY KEY,
	current_song_key TEXT NOT NULL DEFAULT '',
	position_ms      INTEGER NOT NULL DEFAULT 0,
	changed_by       TEXT NOT NULL DEFAULT '',
	changed_at       TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS user_tracks (
	track_uid    TEXT PRIMARY KEY,
	mbid         TEXT NOT NULL DEFAULT '',
	content_fp   TEXT NOT NULL DEFAULT '',
	rel_path     TEXT NOT NULL DEFAULT '',
	cue_index    INTEGER NOT NULL DEFAULT 0,
	norm_title   TEXT NOT NULL DEFAULT '',
	norm_album   TEXT NOT NULL DEFAULT '',
	norm_artist  TEXT NOT NULL DEFAULT '',
	title        TEXT NOT NULL DEFAULT '',
	album        TEXT NOT NULL DEFAULT '',
	artist       TEXT NOT NULL DEFAULT '',
	year         INTEGER NOT NULL DEFAULT 0,
	duration_sec REAL NOT NULL DEFAULT 0,
	disc_no      INTEGER NOT NULL DEFAULT 1,
	track_no     INTEGER NOT NULL DEFAULT 0,
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS user_albums (
	album_uid   TEXT PRIMARY KEY,
	mbid        TEXT NOT NULL DEFAULT '',
	rel_dir     TEXT NOT NULL DEFAULT '',
	cover_hash  TEXT NOT NULL DEFAULT '',
	norm_name   TEXT NOT NULL DEFAULT '',
	norm_artist TEXT NOT NULL DEFAULT '',
	name        TEXT NOT NULL DEFAULT '',
	artist_name TEXT NOT NULL DEFAULT '',
	year        INTEGER NOT NULL DEFAULT 0,
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS user_artists (
	artist_uid TEXT PRIMARY KEY,
	mbid       TEXT NOT NULL DEFAULT '',
	norm_name  TEXT NOT NULL DEFAULT '',
	name       TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS bookmarks_v2 (
	username    TEXT NOT NULL,
	track_uid   TEXT NOT NULL,
	position_ms INTEGER NOT NULL DEFAULT 0,
	comment     TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	changed_at  TEXT NOT NULL,
	PRIMARY KEY (username, track_uid)
);

CREATE TABLE IF NOT EXISTS starred_v2 (
	username   TEXT NOT NULL,
	item_type  TEXT NOT NULL, -- 'song', 'album', 'artist'
	item_uid   TEXT NOT NULL,
	starred_at TEXT NOT NULL,
	PRIMARY KEY (username, item_type, item_uid)
);

CREATE TABLE IF NOT EXISTS ratings_v2 (
	username   TEXT NOT NULL,
	item_type  TEXT NOT NULL, -- 'song', 'album', 'artist'
	item_uid   TEXT NOT NULL,
	rating     INTEGER NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (username, item_type, item_uid)
);

CREATE TABLE IF NOT EXISTS play_stats_v2 (
	username        TEXT NOT NULL,
	track_uid       TEXT NOT NULL,
	play_count      INTEGER NOT NULL DEFAULT 0,
	first_played_at TEXT NOT NULL,
	last_played_at  TEXT NOT NULL,
	PRIMARY KEY (username, track_uid)
);

CREATE TABLE IF NOT EXISTS playlist_songs_v2 (
	playlist_id INTEGER NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
	position    INTEGER NOT NULL,
	track_uid   TEXT NOT NULL,
	PRIMARY KEY (playlist_id, position)
);

CREATE TABLE IF NOT EXISTS play_queue_v2 (
	username          TEXT PRIMARY KEY,
	current_track_uid TEXT NOT NULL DEFAULT '',
	position_ms       INTEGER NOT NULL DEFAULT 0,
	changed_by        TEXT NOT NULL DEFAULT '',
	changed_at        TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS play_queue_songs_v2 (
	username  TEXT NOT NULL REFERENCES play_queue_v2(username) ON DELETE CASCADE,
	position  INTEGER NOT NULL,
	track_uid TEXT NOT NULL,
	PRIMARY KEY (username, position)
);

CREATE INDEX IF NOT EXISTS idx_user_tracks_mbid     ON user_tracks(mbid);
CREATE INDEX IF NOT EXISTS idx_user_tracks_fp       ON user_tracks(content_fp);
CREATE INDEX IF NOT EXISTS idx_user_tracks_path     ON user_tracks(rel_path, cue_index);
CREATE INDEX IF NOT EXISTS idx_user_tracks_norm     ON user_tracks(norm_title, norm_album, norm_artist);
CREATE INDEX IF NOT EXISTS idx_user_albums_dir      ON user_albums(rel_dir);
CREATE INDEX IF NOT EXISTS idx_user_albums_cover    ON user_albums(cover_hash);
CREATE INDEX IF NOT EXISTS idx_user_albums_norm     ON user_albums(norm_name, norm_artist);
CREATE INDEX IF NOT EXISTS idx_user_artists_norm    ON user_artists(norm_name);
CREATE INDEX IF NOT EXISTS idx_bookmarks_v2_user    ON bookmarks_v2(username);
CREATE INDEX IF NOT EXISTS idx_starred_v2_user_type ON starred_v2(username, item_type);
CREATE INDEX IF NOT EXISTS idx_ratings_v2_user_type ON ratings_v2(username, item_type);
CREATE INDEX IF NOT EXISTS idx_play_stats_v2_user   ON play_stats_v2(username, last_played_at DESC);

CREATE TABLE IF NOT EXISTS play_queue_songs (
	username TEXT NOT NULL REFERENCES play_queue(username) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	song_key TEXT NOT NULL,
	title    TEXT NOT NULL DEFAULT '',
	album    TEXT NOT NULL DEFAULT '',
	artist   TEXT NOT NULL DEFAULT '',
	year     INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (username, position)
);
`

type Store struct {
	DB        *sql.DB
	UserDB    *sql.DB
	MediaRoot string
}

func (s *Store) SetMediaRoot(root string) {
	s.MediaRoot = root
}

func openSQLite(dbPath string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", dbPath)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	sqlDB.SetMaxOpenConns(4)
	sqlDB.SetMaxIdleConns(4)

	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	var journalMode string
	if err := sqlDB.QueryRow(`PRAGMA journal_mode = WAL;`).Scan(&journalMode); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("enable WAL: %w", err)
	}
	if _, err := sqlDB.Exec(`PRAGMA foreign_keys = ON; PRAGMA synchronous = NORMAL; PRAGMA busy_timeout = 5000;`); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("apply pragmas: %w", err)
	}
	return sqlDB, nil
}

// Open opens library.db and automatically opens user.db in the same directory.
func Open(dbPath string) (*Store, error) {
	return OpenWithUserDB(dbPath, filepath.Join(filepath.Dir(dbPath), "user.db"))
}

// OpenUserDBOnly opens only user.db without creating or migrating library.db.
// Used by the `user` CLI subcommand to avoid unnecessary overhead and migration races.
func OpenUserDBOnly(userDBPath string) (*Store, error) {
	userDB, err := openSQLite(userDBPath)
	if err != nil {
		return nil, fmt.Errorf("open user db: %w", err)
	}
	if _, err := userDB.Exec(userSchemaSQL); err != nil {
		userDB.Close()
		return nil, fmt.Errorf("migrate user schema: %w", err)
	}
	_ = os.Chmod(userDBPath, 0o600)
	st := &Store{UserDB: userDB}
	st.migrateLegacyUserTables()
	return st, nil
}

// OpenWithUserDB opens separate SQLite databases for media library metadata and user data.
func OpenWithUserDB(dbPath, userDBPath string) (*Store, error) {
	if userDBPath == "" {
		userDBPath = filepath.Join(filepath.Dir(dbPath), "user.db")
	}
	libDB, err := openSQLite(dbPath)
	if err != nil {
		return nil, err
	}
	if _, err := libDB.Exec(schemaSQL); err != nil {
		libDB.Close()
		return nil, fmt.Errorf("migrate library schema: %w", err)
	}
	// Idempotent column migration for existing databases created before cover_hash.
	_, _ = libDB.Exec(`ALTER TABLE albums ADD COLUMN cover_hash TEXT NOT NULL DEFAULT '';`)
	_, _ = libDB.Exec(`CREATE INDEX IF NOT EXISTS idx_albums_cover_hash ON albums(cover_hash);`)
	_, _ = libDB.Exec(`ALTER TABLE songs ADD COLUMN content_fp TEXT NOT NULL DEFAULT '';`)
	_, _ = libDB.Exec(`ALTER TABLE songs ADD COLUMN mbid TEXT NOT NULL DEFAULT '';`)
	_, _ = libDB.Exec(`CREATE INDEX IF NOT EXISTS idx_songs_content_fp ON songs(content_fp);`)

	userDB, err := openSQLite(userDBPath)
	if err != nil {
		libDB.Close()
		return nil, fmt.Errorf("open user db: %w", err)
	}
	if _, err := userDB.Exec(userSchemaSQL); err != nil {
		libDB.Close()
		userDB.Close()
		return nil, fmt.Errorf("migrate user schema: %w", err)
	}

	// Restrict user.db file permissions (contains Subsonic credentials) on POSIX filesystems.
	_ = os.Chmod(userDBPath, 0o600)

	st := &Store{DB: libDB, UserDB: userDB}
	st.migrateLegacyUserTables()
	return st, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var firstErr error
	if s.UserDB != nil {
		if err := s.UserDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.DB != nil {
		if err := s.DB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
