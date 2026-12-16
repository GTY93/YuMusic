package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// SessionTTL is how long a login session stays valid.
const SessionTTL = 30 * 24 * time.Hour

// maxLoginFailures is the number of failed attempts allowed inside
// failureWindow before an account/IP pair is temporarily locked.
const (
	maxLoginFailures = 8
	failureWindow    = 15 * time.Minute
)

// User is the public shape of an account.
type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
	CreatedAt   int64  `json:"createdAt"`
	LastLoginAt int64  `json:"lastLoginAt"`
}

// Errors returned by Authenticate.
var (
	ErrInvalidCredentials = errors.New("用户名或密码不正确")
	ErrAccountDisabled    = errors.New("账号已停用，请联系管理员")
	ErrTooManyAttempts    = errors.New("登录失败次数过多，请稍后再试")
)

// Service implements account, session and credential management on SQLite.
type Service struct {
	db *sql.DB
}

// New returns an auth service.
func New(db *sql.DB) *Service { return &Service{db: db} }

// EnsureAdmin creates the first administrator when no admin account exists.
// It returns the generated password if one had to be created from scratch.
func (s *Service) EnsureAdmin(username, password string) (created bool, generated string, err error) {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&n); err != nil {
		return false, "", err
	}
	if n > 0 {
		return false, "", nil
	}
	if strings.TrimSpace(username) == "" {
		username = "admin"
	}
	if password == "" {
		password = randomPassword()
		generated = password
	}
	if _, err := s.CreateUser(username, password, "admin", "站主"); err != nil {
		return false, "", err
	}
	return true, generated, nil
}

func randomPassword() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 16)
	if _, err := randRead(b); err != nil {
		return "ChangeMe-Now-123"
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// CreateUser hashes the password and inserts a new account.
func (s *Service) CreateUser(username, password, role, displayName string) (User, error) {
	username = strings.TrimSpace(username)
	if len(username) < 2 || len(username) > 32 {
		return User{}, errors.New("用户名长度需为 2–32 个字符")
	}
	if len(password) < 8 {
		return User{}, errors.New("密码至少 8 位")
	}
	if role != "admin" && role != "user" {
		role = "user"
	}
	if displayName == "" {
		displayName = username
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return User{}, err
	}
	now := time.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT INTO users(username, display_name, password_hash, role, created_at) VALUES(?,?,?,?,?)`, username, displayName, string(hash), role, now)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return User{}, errors.New("用户名已存在")
		}
		return User{}, err
	}
	id, _ := res.LastInsertId()
	return User{ID: id, Username: username, Name: displayName, Role: role, CreatedAt: now}, nil
}

// Authenticate verifies credentials and applies failure rate limiting.
func (s *Service) Authenticate(username, password, ip, ua string) (string, User, error) {
	username = strings.TrimSpace(username)
	now := time.Now()
	since := now.Add(-failureWindow).UnixMilli()
	var fails int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM login_attempts WHERE (username = ? OR ip = ?) AND at > ?`, strings.ToLower(username), ip, since).Scan(&fails)
	if fails >= maxLoginFailures {
		return "", User{}, ErrTooManyAttempts
	}
	u, hash, err := s.findUser(username)
	if err != nil || u.ID == 0 {
		s.recordFailure(username, ip, now)
		return "", User{}, ErrInvalidCredentials
	}
	if u.Disabled {
		return "", User{}, ErrAccountDisabled
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		s.recordFailure(username, ip, now)
		return "", User{}, ErrInvalidCredentials
	}
	token, err := s.createSession(u.ID, ua, ip, now)
	if err != nil {
		return "", User{}, err
	}
	_, _ = s.db.Exec(`UPDATE users SET last_login_at = ? WHERE id = ?`, now.UnixMilli(), u.ID)
	_, _ = s.db.Exec(`DELETE FROM login_attempts WHERE username = ? OR ip = ?`, strings.ToLower(username), ip)
	u.LastLoginAt = now.UnixMilli()
	return token, u, nil
}

func (s *Service) recordFailure(username, ip string, now time.Time) {
	_, _ = s.db.Exec(`INSERT INTO login_attempts(username, ip, at) VALUES(?,?,?)`, strings.ToLower(username), ip, now.UnixMilli())
	_, _ = s.db.Exec(`DELETE FROM login_attempts WHERE at < ?`, now.Add(-24*time.Hour).UnixMilli())
}

// CreateGuestSession creates a read-only guest session when guest access is on.
func (s *Service) CreateGuestSession(ua, ip string) (string, User, error) {
	var u User
	err := s.db.QueryRow(`SELECT id, username, display_name, role, disabled, created_at, COALESCE(last_login_at,0) FROM users WHERE username = 'guest'`).
		Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Disabled, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		hash, _ := bcrypt.GenerateFromPassword([]byte(randomPassword()+randomPassword()), bcrypt.DefaultCost)
		now := time.Now().UnixMilli()
		res, err := s.db.Exec(`INSERT INTO users(username, display_name, password_hash, role, created_at) VALUES('guest','访客',?,'guest',?)`, string(hash), now)
		if err != nil {
			return "", User{}, err
		}
		id, _ := res.LastInsertId()
		u = User{ID: id, Username: "guest", Name: "访客", Role: "guest", CreatedAt: now}
	} else if err != nil {
		return "", User{}, err
	}
	if u.Disabled {
		return "", User{}, ErrAccountDisabled
	}
	token, err := s.createSession(u.ID, ua, ip, time.Now())
	return token, u, err
}

func (s *Service) createSession(userID int64, ua, ip string, now time.Time) (string, error) {
	token := randomToken(32)
	_, err := s.db.Exec(`INSERT INTO sessions(token_hash, user_id, created_at, expires_at, user_agent, ip) VALUES(?,?,?,?,?,?)`,
		HashToken(token), userID, now.UnixMilli(), now.Add(SessionTTL).UnixMilli(), truncate(ua, 200), ip)
	if err != nil {
		return "", err
	}
	// Opportunistic cleanup of expired sessions.
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now.UnixMilli())
	return token, nil
}

// UserBySession returns the active user for a session token.
func (s *Service) UserBySession(token string) (User, bool) {
	if token == "" {
		return User{}, false
	}
	var u User
	var disabled int
	err := s.db.QueryRow(`SELECT u.id, u.username, u.display_name, u.role, u.disabled, u.created_at, COALESCE(u.last_login_at,0)
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, HashToken(token), time.Now().UnixMilli()).
		Scan(&u.ID, &u.Username, &u.Name, &u.Role, &disabled, &u.CreatedAt, &u.LastLoginAt)
	if err != nil {
		return User{}, false
	}
	u.Disabled = disabled != 0
	if u.Disabled {
		return User{}, false
	}
	return u, true
}

// Logout removes a session.
func (s *Service) Logout(token string) {
	if token == "" {
		return
	}
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, HashToken(token))
}

// ChangePassword verifies the old password and stores a new hash, then revokes
// every other session of the user.
func (s *Service) ChangePassword(userID int64, oldPassword, newPassword, keepToken string) error {
	if len(newPassword) < 8 {
		return errors.New("新密码至少 8 位")
	}
	var hash string
	if err := s.db.QueryRow(`SELECT password_hash FROM users WHERE id = ?`, userID).Scan(&hash); err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(oldPassword)) != nil {
		return errors.New("当前密码不正确")
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, string(newHash), userID); err != nil {
		return err
	}
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, userID, HashToken(keepToken))
	return nil
}

func (s *Service) findUser(username string) (User, string, error) {
	var u User
	var hash string
	var disabled int
	err := s.db.QueryRow(`SELECT id, username, display_name, role, disabled, created_at, COALESCE(last_login_at,0), password_hash FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.Name, &u.Role, &disabled, &u.CreatedAt, &u.LastLoginAt, &hash)
	u.Disabled = disabled != 0
	return u, hash, err
}

// ListUsers returns all accounts ordered by creation time.
func (s *Service) ListUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT id, username, display_name, role, disabled, created_at, COALESCE(last_login_at,0) FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		var disabled int
		if err := rows.Scan(&u.ID, &u.Username, &u.Name, &u.Role, &disabled, &u.CreatedAt, &u.LastLoginAt); err != nil {
			return nil, err
		}
		u.Disabled = disabled != 0
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetUserDisabled toggles the disabled flag. Disabled users lose their sessions.
func (s *Service) SetUserDisabled(id int64, disabled bool) error {
	var role string
	if err := s.db.QueryRow(`SELECT role FROM users WHERE id = ?`, id).Scan(&role); err != nil {
		return err
	}
	if role == "admin" && disabled {
		var admins int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&admins)
		if admins <= 1 {
			return errors.New("至少需要保留一个可用的管理员账号")
		}
	}
	if _, err := s.db.Exec(`UPDATE users SET disabled = ? WHERE id = ?`, boolInt(disabled), id); err != nil {
		return err
	}
	if disabled {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, id)
	}
	return nil
}

// UpdateUser changes role and display name.
func (s *Service) UpdateUser(id int64, displayName, role string) error {
	if role != "admin" && role != "user" && role != "guest" {
		return errors.New("无效的角色")
	}
	if displayName == "" {
		displayName = "成员"
	}
	_, err := s.db.Exec(`UPDATE users SET display_name = ?, role = ? WHERE id = ?`, displayName, role, id)
	return err
}

// DeleteUser removes an account (never the last admin, never oneself handled by caller).
func (s *Service) DeleteUser(id int64) error {
	var role string
	if err := s.db.QueryRow(`SELECT role FROM users WHERE id = ?`, id).Scan(&role); err != nil {
		return err
	}
	if role == "admin" {
		var admins int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&admins)
		if admins <= 1 {
			return errors.New("至少需要保留一个管理员账号")
		}
	}
	_, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

// ResetPassword sets a new random password and revokes all sessions.
func (s *Service) ResetPassword(id int64) (string, error) {
	pw := randomPassword()
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	if _, err := s.db.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, string(hash), id); err != nil {
		return "", err
	}
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, id)
	return pw, nil
}

// CountUsers returns the number of accounts.
func (s *Service) CountUsers() int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := randRead(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%x", b)
}
