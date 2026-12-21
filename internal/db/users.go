package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrUserExists   = errors.New("user already exists")
	ErrUserNotFound = errors.New("user not found")
	ErrEmptyUser    = errors.New("username must not be empty")
)

// UserRecord stores a Subsonic user account in user.db.
// Subsonic token authentication (md5(password+salt)) requires the server to read
// the password, so empty password enables LAN/VPN passwordless access for that user.
type UserRecord struct {
	Username  string
	Password  string
	CreatedAt string
	UpdatedAt string
}

func (s *Store) CountUsers() (int, error) {
	if s == nil || s.UserDB == nil {
		return 0, nil
	}
	var n int
	if err := s.UserDB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

func (s *Store) GetUser(username string) (*UserRecord, error) {
	username = strings.TrimSpace(username)
	if username == "" || s == nil || s.UserDB == nil {
		return nil, nil
	}
	var u UserRecord
	err := s.UserDB.QueryRow(
		`SELECT username, password, created_at, updated_at FROM users WHERE username = ?`,
		username,
	).Scan(&u.Username, &u.Password, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) ListUsers() ([]UserRecord, error) {
	if s == nil || s.UserDB == nil {
		return nil, nil
	}
	rows, err := s.UserDB.Query(`SELECT username, password, created_at, updated_at FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []UserRecord
	for rows.Next() {
		var u UserRecord
		if err := rows.Scan(&u.Username, &u.Password, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CreateUser(username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return ErrEmptyUser
	}
	existing, err := s.GetUser(username)
	if err != nil {
		return err
	}
	if existing != nil {
		return fmt.Errorf("%w: %s", ErrUserExists, username)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.UserDB.Exec(
		`INSERT INTO users (username, password, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		username, password, now, now,
	)
	return err
}

func (s *Store) SetUserPassword(username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return ErrEmptyUser
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.UserDB.Exec(
		`UPDATE users SET password = ?, updated_at = ? WHERE username = ?`,
		password, now, username,
	)
	if err != nil {
		return err
	}
	aff, _ := res.RowsAffected()
	if aff == 0 {
		return fmt.Errorf("%w: %s", ErrUserNotFound, username)
	}
	return nil
}

// DeleteUser removes a user login from users.
// When purge is true, it also deletes that user's playlists, stars, ratings, bookmarks,
// play statistics, and play queue inside user.db.
func (s *Store) DeleteUser(username string, purge bool) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return ErrEmptyUser
	}
	tx, err := s.UserDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`DELETE FROM users WHERE username = ?`, username)
	if err != nil {
		return err
	}
	aff, _ := res.RowsAffected()
	if aff == 0 {
		return fmt.Errorf("%w: %s", ErrUserNotFound, username)
	}

	if purge {
		// Delete playlist child rows explicitly before deleting playlists.
		for _, stmt := range []string{
			`DELETE FROM playlist_songs_v2 WHERE playlist_id IN (SELECT id FROM playlists WHERE username = ?)`,
			`DELETE FROM playlist_songs WHERE playlist_id IN (SELECT id FROM playlists WHERE username = ?)`,
			`DELETE FROM playlists WHERE username = ?`,
			`DELETE FROM bookmarks_v2 WHERE username = ?`,
			`DELETE FROM starred_v2 WHERE username = ?`,
			`DELETE FROM ratings_v2 WHERE username = ?`,
			`DELETE FROM play_stats_v2 WHERE username = ?`,
			`DELETE FROM play_queue_songs_v2 WHERE username = ?`,
			`DELETE FROM play_queue_v2 WHERE username = ?`,
			`DELETE FROM bookmarks WHERE username = ?`,
			`DELETE FROM starred WHERE username = ?`,
			`DELETE FROM ratings WHERE username = ?`,
			`DELETE FROM play_stats WHERE username = ?`,
			`DELETE FROM play_queue_songs WHERE username = ?`,
			`DELETE FROM play_queue WHERE username = ?`,
		} {
			if _, err := tx.Exec(stmt, username); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}
