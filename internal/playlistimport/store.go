package playlistimport

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var errCredentialsNotFound = errors.New("playlist import credentials not found")

// spotifyCredentials is always serialized inside the encrypted database
// envelope. Keep it private so the HTTP layer cannot accidentally marshal it.
type spotifyCredentials struct {
	ClientID              string    `json:"client_id"`
	ClientSecret          string    `json:"client_secret"`
	RedirectURI           string    `json:"redirect_uri"`
	AccessToken           string    `json:"access_token,omitempty"`
	RefreshToken          string    `json:"refresh_token,omitempty"`
	AccessTokenExpiresAt  time.Time `json:"access_token_expires_at,omitempty"`
	RefreshTokenExpiresAt time.Time `json:"refresh_token_expires_at,omitempty"`
	NeedsReauthorization  bool      `json:"needs_reauthorization,omitempty"`
}

// EncryptedStore stores provider credentials using AES-256-GCM. The key must
// come from an external high-entropy secret, never from the same database.
type EncryptedStore struct {
	db  *sql.DB
	key []byte
	pg  bool
}

// NewEncryptedStore initializes credential storage using the supplied master secret.
func NewEncryptedStore(db *sql.DB, engine, masterSecret string) (*EncryptedStore, error) {
	secret := strings.TrimSpace(masterSecret)
	if len([]byte(secret)) < 32 {
		return nil, errors.New("playlist import credential encryption requires auth.session_secret to contain at least 32 bytes")
	}
	if db == nil {
		return nil, errors.New("playlist import credential storage is unavailable")
	}
	isPostgres := strings.EqualFold(engine, "postgres")
	if !isPostgres && !strings.EqualFold(engine, "sqlite") {
		return nil, errors.New("playlist import credential storage engine is unsupported")
	}
	// auth.session_secret is required to be random and high entropy. A
	// purpose-separated HMAC prevents using the session-signing key directly.
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("loom/playlist-import/credentials/aes-256-gcm/v1"))
	return &EncryptedStore{db: db, key: mac.Sum(nil), pg: isPostgres}, nil
}

func (s *EncryptedStore) seal(value spotifyCredentials) (string, error) {
	plain, err := json.Marshal(value) // #nosec G117 -- serialized credentials are encrypted before storage
	if err != nil {
		return "", errors.New("could not encode playlist provider credentials")
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", errors.New("could not initialize credential encryption")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", errors.New("could not initialize credential encryption")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", errors.New("could not generate credential encryption nonce")
	}
	sealed := aead.Seal(nonce, nonce, plain, []byte("spotify"))
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func (s *EncryptedStore) open(ciphertext string) (spotifyCredentials, error) {
	var value spotifyCredentials
	data, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return value, errors.New("stored playlist provider credentials could not be decrypted")
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return value, errors.New("could not initialize credential decryption")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return value, errors.New("could not initialize credential decryption")
	}
	if len(data) < aead.NonceSize()+aead.Overhead() {
		return value, errors.New("stored playlist provider credentials could not be decrypted")
	}
	nonce, sealed := data[:aead.NonceSize()], data[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, sealed, []byte("spotify"))
	if err != nil {
		return value, errors.New("stored playlist provider credentials could not be decrypted")
	}
	if err := json.Unmarshal(plain, &value); err != nil {
		return value, errors.New("stored playlist provider credentials are invalid")
	}
	return value, nil
}

// Get loads and decrypts the stored Spotify credentials.
func (s *EncryptedStore) Get() (spotifyCredentials, error) {
	var value spotifyCredentials
	var ciphertext string
	query := `SELECT ciphertext FROM playlist_import_credentials WHERE provider = 'spotify'`
	if err := s.db.QueryRow(query).Scan(&ciphertext); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return value, errCredentialsNotFound
		}
		return value, errors.New("could not load playlist provider credentials")
	}
	return s.open(ciphertext)
}

// Save encrypts and stores the Spotify credentials.
func (s *EncryptedStore) Save(value spotifyCredentials) error {
	ciphertext, err := s.seal(value)
	if err != nil {
		return err
	}
	var query string
	if s.pg {
		query = `INSERT INTO playlist_import_credentials(provider, ciphertext, updated_at)
			VALUES ('spotify', $1, $2)
			ON CONFLICT(provider) DO UPDATE SET ciphertext = EXCLUDED.ciphertext, updated_at = EXCLUDED.updated_at`
	} else {
		query = `INSERT INTO playlist_import_credentials(provider, ciphertext, updated_at)
			VALUES ('spotify', ?, ?)
			ON CONFLICT(provider) DO UPDATE SET ciphertext = excluded.ciphertext, updated_at = excluded.updated_at`
	}
	if _, err := s.db.Exec(query, ciphertext, time.Now().UTC()); err != nil {
		return errors.New("could not save encrypted playlist provider credentials")
	}
	return nil
}

// Delete removes the stored Spotify credentials.
func (s *EncryptedStore) Delete() error {
	if _, err := s.db.Exec(`DELETE FROM playlist_import_credentials WHERE provider = 'spotify'`); err != nil {
		return fmt.Errorf("could not disconnect playlist provider")
	}
	return nil
}
