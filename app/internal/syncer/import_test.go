package syncer_test

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"klip/internal/model"
	"klip/internal/nastest"
	"klip/internal/syncclient"
	"klip/internal/syncer"
)

// The move from the old server: a user of it is imported into the new one
// as they were (their id, password hash, refresh token, subscription, the
// blobs and the current snapshot with its version and time), and a device
// that synced with the old server finds nothing to do on the new one.

// aspNetHash is the password hash of the old server (and of this one):
// 0x01 | prf | iterations | salt length | salt | subkey, base64.
func aspNetHash(t *testing.T, password string) string {
	salt := bytes.Repeat([]byte{7}, 16)
	key, err := pbkdf2.Key(sha512.New, password, salt, 100_000, 32)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	b.WriteByte(1)
	for _, v := range []uint32{2, 100_000, 16} {
		binary.Write(&b, binary.BigEndian, v)
	}
	b.Write(salt)
	b.Write(key)
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func hexSHA(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func importPut(t *testing.T, srv *nastest.Server, path string, body []byte, headers map[string]string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPut, srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+nastest.AdminKey)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp.StatusCode, m
}

func TestImportFromTheOldServer(t *testing.T) {
	srv := nastest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := syncclient.New(srv.URL)

	const userID = "3f2b0c1e-0000-4000-8000-000000000001"
	refresh := "old-server-refresh-token"
	future := time.Now().Add(20 * 24 * time.Hour).UTC().Format("2006-01-02T15:04:05.000000+00:00") // Python's isoformat
	past := "2026-01-02T03:04:05.123456+00:00"
	res := srv.Admin("/admin/import/accounts", map[string]any{
		"users": []map[string]any{
			{"id": userID, "email": "Old@Example.com", "password_hash": aspNetHash(t, "password1"), "tier": "Mini", "created_at": past, "updated_at": past},
			{"id": "bad", "email": "", "password_hash": "x", "created_at": past, "updated_at": past},
		},
		"refreshTokens": []map[string]any{{"token_hash": hexSHA([]byte(refresh)), "user_id": userID, "expires_at": future, "created_at": past, "revoked_at": nil}},
		"cards":         []map[string]any{{"code": "OLD-CARD-1", "duration_days": 30, "created_at": past, "used_at": nil, "used_by": nil}},
		"subscriptions": []map[string]any{{"user_id": userID, "expires_at": future, "created_at": past, "updated_at": past}},
	})
	users := res["users"].(map[string]any)
	if users["inserted"].(float64) != 1 || users["invalid"].(float64) != 1 {
		t.Fatalf("users: %v", res)
	}
	// Again: nothing changes.
	if again := srv.Admin("/admin/import/accounts", map[string]any{"subscriptions": []map[string]any{{"user_id": userID, "expires_at": past, "created_at": past, "updated_at": past}}}); again["subscriptions"].(map[string]any)["skipped"].(float64) != 1 {
		t.Fatalf("a second import changed a row: %v", again)
	}

	// The same password, the same refresh token.
	tok, err := c.Login(ctx, "old@example.com", "password1")
	if err != nil {
		t.Fatalf("the old password: %v", err)
	}
	if _, err := c.Refresh(ctx, refresh); err != nil {
		t.Fatalf("the old refresh token: %v", err)
	}
	if st, err := c.SubscriptionStatus(ctx, tok.AccessToken); err != nil || !st.Subscribed {
		t.Fatalf("subscription: %+v %v", st, err)
	}

	// A blob, then the snapshot with its old version.
	blob := []byte("a picture of the old server")
	who := "/admin/import/users/" + url.PathEscape(userID)
	if code, m := importPut(t, srv, who+"/blobs/"+hexSHA(blob), blob, nil); code != 200 {
		t.Fatalf("blob: %d %v", code, m)
	}
	if code, _ := importPut(t, srv, "/admin/import/users/nobody/blobs/"+hexSHA(blob), blob, nil); code != 404 {
		t.Fatalf("a user not imported: %d", code)
	}
	snap := []byte("SQLite format 3\x00 the history of the old server")
	const version = "1780000000001"
	const updatedAt = "2026-11-20T08:00:00.000Z"
	headers := map[string]string{"x-klip-import-version": version, "x-klip-import-updated-at": updatedAt, "x-klip-import-sha256": hexSHA(snap)}
	if code, m := importPut(t, srv, who+"/snapshot", snap, headers); code != 200 || m["version"] != version {
		t.Fatalf("snapshot: %d %v", code, m)
	}
	if code, m := importPut(t, srv, who+"/snapshot", snap, headers); code != 200 || m["existing"] != true {
		t.Fatalf("again: %d %v", code, m)
	}
	older := map[string]string{"x-klip-import-version": "1770000000000", "x-klip-import-updated-at": updatedAt, "x-klip-import-sha256": hexSHA(snap)}
	if code, _ := importPut(t, srv, who+"/snapshot", snap, older); code != 409 {
		t.Fatalf("an older snapshot over a newer one: %d", code)
	}
	wrong := map[string]string{"x-klip-import-version": "1790000000000", "x-klip-import-updated-at": updatedAt, "x-klip-import-sha256": hexSHA([]byte("other"))}
	if code, _ := importPut(t, srv, who+"/snapshot", snap, wrong); code != 400 {
		t.Fatalf("a checksum that does not match: %d", code)
	}

	// What the device remembered from the old server is what it finds here.
	text, err := c.GetManifestJSON(ctx, tok.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	m, err := syncer.ParseManifestStrict(text)
	if err != nil || m.Version != version || m.SnapshotSHA256 != hexSHA(snap) || m.UpdatedAt == nil || !m.UpdatedAt.Equal(time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("manifest %+v %v", m, err)
	}
	items := []model.Item{{ID: "1", Kind: model.KindText, Text: model.Ptr("from the old server"), CapturedAt: model.Time{Time: time.Now()}}}
	fp := syncer.Fingerprint(items)
	st := model.DefaultSettings()
	st.SyncLastLocalFingerprint, st.SyncLastRemoteVersion = &fp, model.Ptr(version)
	st.SyncLastRemoteSha256, st.SyncLastRemoteUpdatedAt = model.Ptr(hexSHA(snap)), model.Ptr(updatedAt)
	if d := syncer.Decide(m, fp, len(items), &items[0].CapturedAt.Time, st); d.Direction != syncer.None || d.Reason != "state_matched" {
		t.Fatalf("decision %v %s", d.Direction, d.Reason)
	}
	path := filepath.Join(t.TempDir(), "snapshot.sqlite")
	if err := c.DownloadSnapshot(ctx, tok.AccessToken, path); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, snap) {
		t.Fatal("the snapshot came back different")
	}

	// The next upload of the device gets a version after the imported one.
	up := filepath.Join(t.TempDir(), "next.sqlite")
	os.WriteFile(up, []byte("SQLite format 3\x00 the next one"), 0o644)
	r, err := c.UploadSnapshot(ctx, tok.AccessToken, up, "none")
	if err != nil {
		t.Fatal(err)
	}
	if next, _ := strconv.ParseInt(r.Version, 10, 64); next <= 1780000000001 {
		t.Fatalf("the next version %q is not after %q", r.Version, version)
	}
}

// The blobs of a move are imported before the snapshot that needs them, and
// a move may stop for a while (days, for many blobs) before it goes on. Blob
// collection must not take them in the meantime, nor after the snapshot is
// imported: the server collects nothing while the user has no current
// snapshot, nor while a snapshot of unknown references (an imported one) is
// kept. With the grace period at zero, collection runs on every commit.
func TestImportedBlobsAreKept(t *testing.T) {
	srv := nastest.Start(t, nastest.FastBlobGC())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := syncclient.New(srv.URL)

	const userID = "3f2b0c1e-0000-4000-8000-000000000002"
	past := "2026-01-02T03:04:05.123456+00:00"
	future := time.Now().Add(20 * 24 * time.Hour).UTC().Format(time.RFC3339)
	srv.Admin("/admin/import/accounts", map[string]any{
		"users":         []map[string]any{{"id": userID, "email": "kept@example.com", "password_hash": aspNetHash(t, "password1"), "tier": "Mini", "created_at": past, "updated_at": past}},
		"subscriptions": []map[string]any{{"user_id": userID, "expires_at": future, "created_at": past, "updated_at": past}},
	})
	tok, err := c.Login(ctx, "kept@example.com", "password1")
	if err != nil {
		t.Fatal(err)
	}
	who := "/admin/import/users/" + url.PathEscape(userID)
	put := func(content string) string {
		b := []byte(content)
		if code, m := importPut(t, srv, who+"/blobs/"+hexSHA(b), b, nil); code != 200 {
			t.Fatalf("blob: %d %v", code, m)
		}
		return hexSHA(b)
	}
	have := func(when string, hashes ...string) {
		t.Helper()
		for _, h := range hashes {
			path := filepath.Join(t.TempDir(), h)
			if err := c.DownloadBlob(ctx, tok.AccessToken, h, path); err != nil {
				t.Fatalf("%s: blob %s: %v", when, h[:8], err)
			}
		}
	}

	// The move stops after the first blob and goes on later: more commits
	// (each one would collect) pass before the snapshot.
	first := put("the first picture of the move")
	time.Sleep(1500 * time.Millisecond)
	second := put("the second picture of the move")
	time.Sleep(1500 * time.Millisecond)
	have("before the snapshot", first, second)

	snap := []byte("SQLite format 3\x00 a snapshot that needs both")
	headers := map[string]string{"x-klip-import-version": "1780000000001", "x-klip-import-updated-at": "2026-11-20T08:00:00.000Z", "x-klip-import-sha256": hexSHA(snap)}
	if code, m := importPut(t, srv, who+"/snapshot", snap, headers); code != 200 {
		t.Fatalf("snapshot: %d %v", code, m)
	}
	third := put("a picture after the snapshot")
	time.Sleep(1500 * time.Millisecond)
	put("and one more commit")
	have("after the snapshot", first, second, third)
}
