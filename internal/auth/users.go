package auth

import (
	"context"
	"database/sql"
	"errors"
)

// CreateUser adds an account. The username and password must pass NormalizeUsername and CheckPassword.
func (s *Service) CreateUser(ctx context.Context, username, password string, admin bool) (User, error) {
	return s.createUser(ctx, username, password, admin, false)
}

// CreateFirstAdmin adds an admin account, but only while there are no accounts at all.
// Otherwise it returns ErrSetupDone.
func (s *Service) CreateFirstAdmin(ctx context.Context, username, password string) (User, error) {
	return s.createUser(ctx, username, password, true, true)
}

func (s *Service) createUser(ctx context.Context, username, password string, admin, first bool) (User, error) {
	name, err := NormalizeUsername(username)
	if err != nil {
		return User{}, err
	}
	if err := CheckPassword(name, password); err != nil {
		return User{}, err
	}
	hash, err := s.hasher.Hash(ctx, NormalizePassword(password))
	if err != nil {
		return User{}, err
	}
	now := s.now().Unix()
	var u User
	err = s.db.InTx(ctx, func(tx *sql.Tx) error {
		if first {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM user`).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return ErrSetupDone
			}
		}
		row := tx.QueryRowContext(ctx, `INSERT INTO user(username, username_key, password_hash, is_admin, created_at, password_changed_at)
			VALUES (?, ?, ?, ?, ?, ?) RETURNING `+userCols, name, usernameKey(name), hash, admin, now, now)
		var err error
		u, err = scanUser(row)
		if isUniqueViolation(err) {
			return ErrUsernameTaken
		}
		return err
	})
	return u, err
}

// UserCount returns the number of accounts.
func (s *Service) UserCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM user`).Scan(&n)
	return n, err
}

// User returns the account with id.
func (s *Service) User(ctx context.Context, id int64) (User, error) {
	return scanUser(s.db.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM user WHERE id = ?`, id))
}

// UserByName returns the account with username, compared case-insensitively.
func (s *Service) UserByName(ctx context.Context, username string) (User, error) {
	return scanUser(s.db.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM user WHERE username_key = ?`,
		usernameKey(username)))
}

// Users returns all accounts, ordered by username.
func (s *Service) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+userCols+` FROM user ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// Authenticate checks a username and password and returns the account. A wrong password and an
// unknown username both return ErrInvalidCredentials after the same amount of work. A password
// stored with older hash parameters is re-hashed.
func (s *Service) Authenticate(ctx context.Context, username, password string) (User, error) {
	password = NormalizePassword(password)
	var hash string
	u, err := scanUser(s.db.R.QueryRowContext(ctx,
		`SELECT `+userCols+`, password_hash FROM user WHERE username_key = ?`, usernameKey(username)), &hash)
	if errors.Is(err, ErrNotFound) {
		if err := s.hasher.VerifyDummy(ctx, password); err != nil {
			return User{}, err
		}
		return User{}, ErrUnknownUser
	}
	if err != nil {
		return User{}, err
	}
	ok, rehash, err := s.hasher.Verify(ctx, password, hash)
	if err != nil {
		return User{}, err
	}
	if !ok {
		return User{}, ErrInvalidCredentials
	}
	if rehash {
		if newHash, err := s.hasher.Hash(ctx, password); err == nil {
			// Only replace the hash that was checked, in case the password changed meanwhile.
			_, _ = s.db.W.ExecContext(ctx, `UPDATE user SET password_hash = ? WHERE id = ? AND password_hash = ?`,
				newHash, u.ID, hash)
		}
	}
	return u, nil
}

// ChangePassword sets a new password after checking the current one, and signs out every
// session of the account except keepSession (a session ID, as from CurrentSessionID; pass
// "" to sign out all of them, for example when there is no current session).
func (s *Service) ChangePassword(ctx context.Context, id int64, current, password, keepSession string) error {
	u, err := s.User(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.Authenticate(ctx, u.Username, current); err != nil {
		return err
	}
	return s.SetPassword(ctx, id, password, keepSession)
}

// SetPassword sets a new password without checking the current one (for admins and the CLI),
// and signs out every session of the account except keepSession ("" signs out all of them).
// password_changed_at records this; a re-hash of the same password on login does not.
func (s *Service) SetPassword(ctx context.Context, id int64, password, keepSession string) error {
	u, err := s.User(ctx, id)
	if err != nil {
		return err
	}
	if err := CheckPassword(u.Username, password); err != nil {
		return err
	}
	hash, err := s.hasher.Hash(ctx, NormalizePassword(password))
	if err != nil {
		return err
	}
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE user SET password_hash = ?, password_changed_at = ? WHERE id = ?`,
			hash, s.now().Unix(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return s.endSessions(ctx, tx, id, keepSession)
	})
}

// RenameUser changes the username of an account.
func (s *Service) RenameUser(ctx context.Context, id int64, username string) error {
	name, err := NormalizeUsername(username)
	if err != nil {
		return err
	}
	res, err := s.db.W.ExecContext(ctx, `UPDATE user SET username = ?, username_key = ? WHERE id = ?`,
		name, usernameKey(name), id)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrUsernameTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAdmin gives or takes away the admin role. The last admin cannot lose it (ErrLastAdmin).
func (s *Service) SetAdmin(ctx context.Context, id int64, admin bool) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		if !admin {
			if err := checkNotLastAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE user SET is_admin = ? WHERE id = ?`, admin, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// DeleteUser removes an account with its sessions, tokens and app passwords. The last admin
// cannot be deleted (ErrLastAdmin).
func (s *Service) DeleteUser(ctx context.Context, id int64) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		if err := checkNotLastAdmin(ctx, tx, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM user WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// UserUpdate is a change to an account; nil fields stay as they are.
type UserUpdate struct {
	Username *string
	Password *string
	Admin    *bool
}

// UpdateUser applies every field of up in one transaction, so it changes all of them or none.
// A new password signs out every session of the account except keepSession (a session ID; ""
// keeps none). The last admin cannot lose the role (ErrLastAdmin).
func (s *Service) UpdateUser(ctx context.Context, id int64, up UserUpdate, keepSession string) (User, error) {
	u, err := s.User(ctx, id)
	if err != nil {
		return User{}, err
	}
	name := u.Username
	if up.Username != nil {
		if name, err = NormalizeUsername(*up.Username); err != nil {
			return User{}, err
		}
	}
	var hash string
	if up.Password != nil {
		if err := CheckPassword(name, *up.Password); err != nil {
			return User{}, err
		}
		// Hash outside the transaction, which holds the only writer connection.
		if hash, err = s.hasher.Hash(ctx, NormalizePassword(*up.Password)); err != nil {
			return User{}, err
		}
	}
	err = s.db.InTx(ctx, func(tx *sql.Tx) error {
		if up.Username != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE user SET username = ?, username_key = ? WHERE id = ?`,
				name, usernameKey(name), id); err != nil {
				if isUniqueViolation(err) {
					return ErrUsernameTaken
				}
				return err
			}
		}
		if up.Password != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE user SET password_hash = ?, password_changed_at = ? WHERE id = ?`,
				hash, s.now().Unix(), id); err != nil {
				return err
			}
			if err := s.endSessions(ctx, tx, id, keepSession); err != nil {
				return err
			}
		}
		if up.Admin != nil {
			if !*up.Admin {
				if err := checkNotLastAdmin(ctx, tx, id); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE user SET is_admin = ? WHERE id = ?`, *up.Admin, id); err != nil {
				return err
			}
		}
		var err error
		u, err = scanUser(tx.QueryRowContext(ctx, `SELECT `+userCols+` FROM user WHERE id = ?`, id))
		return err
	})
	if err != nil {
		return User{}, err
	}
	return u, nil
}

// checkNotLastAdmin returns ErrLastAdmin if id is an admin and no other admin exists.
func checkNotLastAdmin(ctx context.Context, tx *sql.Tx, id int64) error {
	var isAdmin bool
	var others int
	err := tx.QueryRowContext(ctx, `SELECT is_admin, (SELECT count(*) FROM user WHERE is_admin AND id != ?)
		FROM user WHERE id = ?`, id, id).Scan(&isAdmin, &others)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if isAdmin && others == 0 {
		return ErrLastAdmin
	}
	return nil
}

// endSessions ends every session of the user except keepSession ("" keeps none).
func (s *Service) endSessions(ctx context.Context, tx *sql.Tx, id int64, keepSession string) error {
	if keepSession == "" {
		_, err := tx.ExecContext(ctx, `DELETE FROM login_session WHERE user_id = ?`, id)
		return err
	}
	return deleteOtherSessions(ctx, tx, id, keepSession)
}
