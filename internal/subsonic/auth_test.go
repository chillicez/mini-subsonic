package subsonic

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"mini-subsonic/internal/config"
	"mini-subsonic/internal/db"
)

func seedTestUsers(t *testing.T, store *db.Store, usernames ...string) {
	t.Helper()
	for _, u := range usernames {
		_ = store.CreateUser(u, "")
	}
}

func TestUserDBAuthZeroUsersAndLiveUpdates(t *testing.T) {
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := config.Default()
	cfg.MediaRoot = tmp
	cfg.CoverCacheDir = filepath.Join(tmp, "covers")
	cfg.TranscodeCacheDir = filepath.Join(tmp, "transcode")
	cfg.LyricsCacheDir = filepath.Join(tmp, "lyrics")

	srv, err := NewServer(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	callPing := func(query string) int {
		req := httptest.NewRequest(http.MethodGet, "/rest/ping.view?f=json&"+query, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var env struct {
			Response struct {
				Status string `json:"status"`
				Error  *struct {
					Code int `json:"code"`
				} `json:"error"`
			} `json:"subsonic-response"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
		}
		if env.Response.Status == "ok" {
			return 0
		}
		if env.Response.Error != nil {
			return env.Response.Error.Code
		}
		return -1
	}

	// 1. Zero users: server rejects all Subsonic requests with error 40.
	if code := callPing("u=alice&v=1.16.1&c=test"); code != 40 {
		t.Fatalf("zero users should return code 40, got %d", code)
	}

	// 2. Add passwordless user: takes effect immediately with no reload.
	if err := store.CreateUser("alice", ""); err != nil {
		t.Fatal(err)
	}
	if code := callPing("u=alice&v=1.16.1&c=test"); code != 0 {
		t.Fatalf("passwordless user alice should succeed immediately, got code %d", code)
	}
	if code := callPing("u=stranger&v=1.16.1&c=test"); code != 40 {
		t.Fatalf("unknown user should be rejected with 40, got %d", code)
	}

	// 3. Set password on alice: immediately enforced via Subsonic token (t+s) and plaintext (p).
	if err := store.SetUserPassword("alice", "s3cr3t"); err != nil {
		t.Fatal(err)
	}
	if code := callPing("u=alice&v=1.16.1&c=test"); code != 40 {
		t.Fatalf("passworded alice without credentials should return 40, got %d", code)
	}
	salt := "abc123"
	sum := md5.Sum([]byte("s3cr3t" + salt))
	tok := hex.EncodeToString(sum[:])
	if code := callPing("u=alice&v=1.16.1&c=test&s=" + salt + "&t=" + tok); code != 0 {
		t.Fatalf("passworded alice with valid token should succeed, got %d", code)
	}

	// 4. Delete user (preserve history) -> immediately rejected; re-add -> immediately works.
	if err := store.DeleteUser("alice", false); err != nil {
		t.Fatal(err)
	}
	if code := callPing("u=alice&v=1.16.1&c=test&p=s3cr3t"); code != 40 {
		t.Fatalf("deleted user should return 40, got %d", code)
	}
	if err := store.CreateUser("alice", ""); err != nil {
		t.Fatal(err)
	}
	if code := callPing("u=alice&v=1.16.1&c=test"); code != 0 {
		t.Fatalf("re-added passwordless alice should succeed, got %d", code)
	}
	if err := store.DeleteUser("alice", true); err != nil {
		t.Fatal(err)
	}
}
