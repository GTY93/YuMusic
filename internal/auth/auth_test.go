package auth

import (
	"errors"
	"path/filepath"
	"testing"

	"yumusic/internal/db"
)

func newTestAuth(t *testing.T) *Service {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "yumusic.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(d); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return New(d)
}

func TestEnsureAdminGeneratesPassword(t *testing.T) {
	a := newTestAuth(t)
	created, generated, err := a.EnsureAdmin("admin", "")
	if err != nil || !created || len(generated) < 8 {
		t.Fatalf("EnsureAdmin = (%v, %q, %v)", created, generated, err)
	}
	// Second call must not create another admin or reset the password.
	created2, generated2, err := a.EnsureAdmin("admin", "another-password")
	if err != nil || created2 || generated2 != "" {
		t.Fatalf("second EnsureAdmin = (%v, %q, %v)", created2, generated2, err)
	}
	if _, _, err := a.Authenticate("admin", generated, "127.0.0.1", "test"); err != nil {
		t.Fatalf("login with generated password failed: %v", err)
	}
}

func TestAuthenticateAndSessions(t *testing.T) {
	a := newTestAuth(t)
	if _, _, err := a.EnsureAdmin("admin", "admin-pass-123"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Authenticate("admin", "wrong-password", "127.0.0.1", "test"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password err = %v", err)
	}
	token, user, err := a.Authenticate("admin", "admin-pass-123", "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}
	if user.Role != "admin" || token == "" {
		t.Fatalf("unexpected user/token: %+v %q", user, token)
	}
	got, ok := a.UserBySession(token)
	if !ok || got.ID != user.ID {
		t.Fatalf("UserBySession = %+v, %v", got, ok)
	}
	a.Logout(token)
	if _, ok := a.UserBySession(token); ok {
		t.Fatal("session still valid after logout")
	}
}

func TestLoginRateLimit(t *testing.T) {
	a := newTestAuth(t)
	if _, _, err := a.EnsureAdmin("admin", "admin-pass-123"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxLoginFailures; i++ {
		_, _, err := a.Authenticate("admin", "bad-password", "10.0.0.9", "test")
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: err = %v", i, err)
		}
	}
	_, _, err := a.Authenticate("admin", "admin-pass-123", "10.0.0.9", "test")
	if !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("expected rate limit, got %v", err)
	}
	// The lockout is scoped to the account and the source IP, so a different
	// account from another address can still sign in.
	if _, err := a.CreateUser("bob", "bob-pass-123", "user", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Authenticate("bob", "bob-pass-123", "10.0.0.10", "test"); err != nil {
		t.Fatalf("other account blocked: %v", err)
	}
}

func TestUserLifecycle(t *testing.T) {
	a := newTestAuth(t)
	if _, _, err := a.EnsureAdmin("admin", "admin-pass-123"); err != nil {
		t.Fatal(err)
	}
	users0, _ := a.ListUsers()
	admin := users0[0]
	if _, err := a.CreateUser("x", "short", "user", ""); err == nil {
		t.Fatal("expected validation error for short username")
	}
	if _, err := a.CreateUser("alice", "123", "user", ""); err == nil {
		t.Fatal("expected validation error for short password")
	}
	alice, err := a.CreateUser("alice", "alice-pass-1", "user", "Alice")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := a.CreateUser("alice", "alice-pass-1", "user", ""); err == nil {
		t.Fatal("duplicate username must fail")
	}
	if err := a.SetUserDisabled(alice.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Authenticate("alice", "alice-pass-1", "10.0.0.1", "test"); !errors.Is(err, ErrAccountDisabled) {
		t.Fatalf("disabled login err = %v", err)
	}
	if err := a.SetUserDisabled(alice.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := a.SetUserDisabled(admin.ID, true); err == nil {
		t.Fatal("last admin must not be disabled")
	}
	if err := a.DeleteUser(admin.ID); err == nil {
		t.Fatal("last admin must not be deleted")
	}
	token, _, err := a.Authenticate("alice", "alice-pass-1", "10.0.0.2", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ChangePassword(alice.ID, "wrong", "new-password-1", token); err == nil {
		t.Fatal("change password with wrong old password must fail")
	}
	if err := a.ChangePassword(alice.ID, "alice-pass-1", "new-password-1", token); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.UserBySession(token); !ok {
		t.Fatal("current session should survive password change")
	}
	if _, _, err := a.Authenticate("alice", "new-password-1", "10.0.0.3", "test"); err != nil {
		t.Fatalf("login with new password failed: %v", err)
	}
	if _, err := a.ResetPassword(alice.ID); err != nil {
		t.Fatal(err)
	}
	users, err := a.ListUsers()
	if err != nil || len(users) != 2 {
		t.Fatalf("ListUsers = %d, %v", len(users), err)
	}
	if err := a.DeleteUser(alice.ID); err != nil {
		t.Fatal(err)
	}
}

func TestGuestSession(t *testing.T) {
	a := newTestAuth(t)
	_, _, _ = a.EnsureAdmin("admin", "admin-pass-123")
	token, u, err := a.CreateGuestSession("ua", "127.0.0.1")
	if err != nil {
		t.Fatalf("guest: %v", err)
	}
	if u.Role != "guest" || token == "" {
		t.Fatalf("unexpected guest: %+v", u)
	}
	// Guest accounts cannot log in with a password.
	if _, _, err := a.Authenticate("guest", "anything-at-all", "10.1.1.1", "ua"); err == nil {
		t.Fatal("guest password login should fail")
	}
}
