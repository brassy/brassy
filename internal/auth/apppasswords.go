package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"time"
)

// KeyFile is the name of the key that encrypts app passwords, in the data directory.
const KeyFile = "secret.key"

// appPasswordAlphabet has no characters that are easily confused (0/O, 1/l/I).
const appPasswordAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// AppPasswordLen is the length of generated app passwords (about 116 bits).
const AppPasswordLen = 20

// AppPassword is a generated password for one Subsonic app. Its secret is stored encrypted,
// because the Subsonic token login needs it in plain text.
type AppPassword struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// LoadKey reads the app password key from path, creating it (32 random bytes, mode 0600) if it
// does not exist. Only the server calls it, so the CLI never creates the key as another user.
func (s *Service) LoadKey(path string) (created bool, err error) {
	key, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		key = randomBytes(32)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return false, fmt.Errorf("create %s: %w", path, err)
		}
		if _, err := f.Write(key); err != nil {
			_ = f.Close()
			return false, fmt.Errorf("write %s: %w", path, err)
		}
		if err := f.Close(); err != nil {
			return false, fmt.Errorf("write %s: %w", path, err)
		}
		created = true
	} else if err != nil {
		return false, err
	}
	if len(key) != 32 {
		return false, fmt.Errorf("%s: want 32 bytes, found %d", path, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return false, err
	}
	s.aead, err = cipher.NewGCM(block)
	return created, err
}

// appPasswordAD binds a ciphertext to its row, so it cannot be moved to another row or user.
func appPasswordAD(userID, id int64) []byte {
	return []byte("musicd app_password v1 user=" + strconv.FormatInt(userID, 10) + " id=" + strconv.FormatInt(id, 10))
}

// CreateAppPassword generates an app password for the user and returns it, to be shown once.
func (s *Service) CreateAppPassword(ctx context.Context, userID int64, name string) (string, AppPassword, error) {
	if s.aead == nil {
		return "", AppPassword{}, ErrNoKey
	}
	name, err := checkName(name)
	if err != nil {
		return "", AppPassword{}, err
	}
	secret := randomString(AppPasswordLen, appPasswordAlphabet)
	now := s.now().Unix()
	ap := AppPassword{UserID: userID, Name: name, CreatedAt: time.Unix(now, 0)}
	err = s.db.InTx(ctx, func(tx *sql.Tx) error {
		// The row ID is part of the additional data, so insert first and encrypt second.
		if err := tx.QueryRowContext(ctx, `INSERT INTO app_password(user_id, name, secret, created_at)
			VALUES (?, ?, x'', ?) RETURNING id`, userID, name, now).Scan(&ap.ID); err != nil {
			return err
		}
		nonce := randomBytes(s.aead.NonceSize())
		sealed := s.aead.Seal(nonce, nonce, []byte(secret), appPasswordAD(userID, ap.ID))
		_, err := tx.ExecContext(ctx, `UPDATE app_password SET secret = ? WHERE id = ?`, sealed, ap.ID)
		return err
	})
	if err != nil {
		return "", AppPassword{}, err
	}
	return secret, ap, nil
}

// AppPasswords lists the user's app passwords, newest first, without their secrets.
func (s *Service) AppPasswords(ctx context.Context, userID int64) ([]AppPassword, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, name, created_at, last_used_at FROM app_password
		WHERE user_id = ? ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppPassword
	for rows.Next() {
		ap := AppPassword{UserID: userID}
		var created int64
		var used sql.NullInt64
		if err := rows.Scan(&ap.ID, &ap.Name, &created, &used); err != nil {
			return nil, err
		}
		ap.CreatedAt, ap.LastUsedAt = time.Unix(created, 0), unixOrNil(used)
		out = append(out, ap)
	}
	return out, rows.Err()
}

// DeleteAppPassword revokes one of the user's app passwords.
func (s *Service) DeleteAppPassword(ctx context.Context, userID, id int64) error {
	return deleteOwned(ctx, s, "app_password", userID, id)
}

// AppPasswordSecret is a decrypted app password, for checking a Subsonic login.
type AppPasswordSecret struct {
	ID     int64
	Secret string
}

// AppPasswordSecrets returns the user and all of their app passwords in plain text. Rows that do
// not decrypt (for example after secret.key was replaced) are skipped.
func (s *Service) AppPasswordSecrets(ctx context.Context, username string) (User, []AppPasswordSecret, error) {
	if s.aead == nil {
		return User{}, nil, ErrNoKey
	}
	u, err := s.UserByName(ctx, username)
	if err != nil {
		return User{}, nil, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, secret FROM app_password WHERE user_id = ? ORDER BY id`, u.ID)
	if err != nil {
		return User{}, nil, err
	}
	defer rows.Close()
	var out []AppPasswordSecret
	for rows.Next() {
		var id int64
		var sealed []byte
		if err := rows.Scan(&id, &sealed); err != nil {
			return User{}, nil, err
		}
		ns := s.aead.NonceSize()
		if len(sealed) < ns {
			continue
		}
		plain, err := s.aead.Open(nil, sealed[:ns], sealed[ns:], appPasswordAD(u.ID, id))
		if err != nil {
			continue
		}
		out = append(out, AppPasswordSecret{ID: id, Secret: string(plain)})
	}
	return u, out, rows.Err()
}

// TouchAppPassword records that an app password was used, at most once an hour.
func (s *Service) TouchAppPassword(ctx context.Context, id int64) error {
	now := s.now().Unix()
	_, err := s.db.W.ExecContext(ctx, `UPDATE app_password SET last_used_at = ?
		WHERE id = ? AND (last_used_at IS NULL OR last_used_at <= ?)`, now, id, now-int64(touchInterval/time.Second))
	return err
}
