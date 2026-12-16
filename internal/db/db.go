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
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL,
	UNIQUE(source_path, is_cue_track, cue_index)
);

CREATE TABLE IF NOT EXISTS meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS bookmarks (
	username    TEXT NOT NULL,
	song_id     INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
	position_ms INTEGER NOT NULL DEFAULT 0,
	comment     TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	changed_at  TEXT NOT NULL,
	PRIMARY KEY (username, song_id)
);

CREATE INDEX IF NOT EXISTS idx_albums_artist_id   ON albums(artist_id);
CREATE INDEX IF NOT EXISTS idx_albums_year        ON albums(year);
CREATE INDEX IF NOT EXISTS idx_albums_genre       ON albums(genre COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_songs_album_order  ON songs(album_id, disc_no, track_no, id);
CREATE INDEX IF NOT EXISTS idx_songs_artist_id    ON songs(artist_id);
CREATE INDEX IF NOT EXISTS idx_songs_source_path  ON songs(source_path);
`

type Store struct {
	DB *sql.DB
}

func Open(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", dbPath)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// WAL mode lets readers run concurrently with the single scanner writer, so API
	// queries stay responsive during scans. All writes come from one scanner goroutine;
	// busy_timeout covers the rare overlap.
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
	if _, err := sqlDB.Exec(schemaSQL); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	// Idempotent column migration for existing databases created before cover_hash.
	_, _ = sqlDB.Exec(`ALTER TABLE albums ADD COLUMN cover_hash TEXT NOT NULL DEFAULT '';`)
	_, _ = sqlDB.Exec(`CREATE INDEX IF NOT EXISTS idx_albums_cover_hash ON albums(cover_hash);`)
	return &Store{DB: sqlDB}, nil
}

func (s *Store) Close() error {
	if s == nil || s.DB == nil {
		return nil
	}
	return s.DB.Close()
}
