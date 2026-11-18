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
	"path/filepath"
	"strconv"
	"syscall"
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
//
// The key is written to a temporary file and then hard-linked into place, which fails if path
// already exists. So when two processes start at once, one creates the key, the other reads it,
// and neither can see a half-written file. On filesystems without hard links (FAT, exFAT, some
// network mounts) it falls back to an exclusive create, and a process that finds the key still
// being written waits briefly for it. A new key while app passwords exist is logged, because
// those passwords no longer work.
func (s *Service) LoadKey(ctx context.Context, path string) (created bool, err error) {
	var key []byte
	for attempt := 0; ; attempt++ {
		key, err = os.ReadFile(path)
		switch {
		case errors.Is(err, fs.ErrNotExist) && attempt < keyAttempts:
			// No key yet, or another process created one and removed it again after failing to
			// write it: create it ourselves.
			c, err := createKey(path)
			if err != nil {
				return false, err
			}
			created = created || c
			continue
		case err != nil:
			return false, err
		case len(key) < 32 && !created && attempt < keyAttempts:
			// Another process created the file and is still writing it.
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		break
	}
	if len(key) != 32 {
		return false, fmt.Errorf("%s: want 32 bytes, found %d", path, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return false, err
	}
	if s.aead, err = cipher.NewGCM(block); err != nil {
		return false, err
	}
	if created {
		var n int
		if err := s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM app_password`).Scan(&n); err == nil && n > 0 {
			s.log.Warn().Str("path", path).Int("app_passwords", n).
				Msg("created a new secret.key, so existing app passwords no longer work; users must create new ones")
		}
	}
	return created, nil
}

// createKey writes a new key to path unless one appeared meanwhile; created reports which.
func createKey(path string) (created bool, err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".secret.key-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if _, err := tmp.Write(randomBytes(32)); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	switch err := linkFile(tmp.Name(), path); {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrExist):
		return false, nil // another process won
	case linksUnsupported(err):
		// No hard links here: create the file exclusively and write it in place.
		return createKeyInPlace(path)
	default:
		return false, fmt.Errorf("create %s: %w", path, err)
	}
}

// keyAttempts bounds LoadKey's retries: about a second of waiting for another process.
const keyAttempts = 20

// linksUnsupported reports whether a link error means the filesystem has no hard links:
// ENOTSUP, EOPNOTSUPP and ENOSYS (errors.ErrUnsupported), or EPERM, which Linux returns for
// FAT and exFAT. Other errors (no space, no permission, no directory) are real failures.
func linksUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EPERM)
}

// linkFile is os.Link, replaceable in tests.
var linkFile = os.Link

func createKeyInPlace(path string) (created bool, err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil // another process won
	}
	if err != nil {
		return false, fmt.Errorf("create %s: %w", path, err)
	}
	_, err = f.Write(randomBytes(32))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return false, fmt.Errorf("write %s: %w", path, err)
	}
	return true, nil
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
// not decrypt (for example after secret.key was replaced) are skipped. Each such row is logged
// once per run, by ID, since Subsonic apps send their credentials with every request.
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
		var plain []byte
		err := errors.New("too short")
		if len(sealed) >= ns {
			plain, err = s.aead.Open(nil, sealed[:ns], sealed[ns:], appPasswordAD(u.ID, id))
		}
		if err != nil {
			if _, seen := s.undecryptable.LoadOrStore(id, true); !seen {
				s.log.Warn().Int64("app_password", id).Int64("user_id", u.ID).
					Msg("app password does not decrypt; secret.key may have been replaced. Delete it and create a new one")
			}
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
