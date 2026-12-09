package playlistimport

import (
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func testCredentialDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE playlist_import_credentials (
		provider TEXT PRIMARY KEY, ciphertext TEXT NOT NULL, updated_at DATETIME NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestEncryptedStoreEncryptsAndAuthenticatesCredentials(t *testing.T) {
	db := testCredentialDB(t)
	key := strings.Repeat("x", 32)
	store, err := NewEncryptedStore(db, "sqlite", key)
	if err != nil {
		t.Fatal(err)
	}
	want := spotifyCredentials{
		ClientID: "synthetic-client-id", ClientSecret: "synthetic-client-secret",
		RedirectURI: "https://example.test/music/import", AccessToken: "synthetic-access-token",
		RefreshToken: "synthetic-refresh-token",
	}
	if err := store.Save(want); err != nil {
		t.Fatal(err)
	}
	var ciphertext string
	if err := db.QueryRow(`SELECT ciphertext FROM playlist_import_credentials WHERE provider='spotify'`).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	for _, plaintext := range []string{want.ClientSecret, want.AccessToken, want.RefreshToken} {
		if strings.Contains(ciphertext, plaintext) {
			t.Fatalf("stored credential contains plaintext %q", plaintext)
		}
	}
	got, err := store.Get()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("decrypted credentials differ: got %#v want %#v", got, want)
	}
	wrongKey, err := NewEncryptedStore(db, "sqlite", strings.Repeat("y", 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrongKey.Get(); err == nil {
		t.Fatal("wrong encryption key decrypted credentials")
	}
	if err := wrongKey.Delete(); err != nil {
		t.Fatalf("disconnect should delete ciphertext even with a rotated key: %v", err)
	}
}

func TestEncryptedStoreRequiresExternalHighEntropyKey(t *testing.T) {
	db := testCredentialDB(t)
	for _, key := range []string{"", "short"} {
		if _, err := NewEncryptedStore(db, "sqlite", key); err == nil {
			t.Fatalf("accepted weak/missing key %q", key)
		}
	}
}
