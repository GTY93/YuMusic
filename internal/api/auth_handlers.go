package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"yumusic/internal/auth"
	"yumusic/internal/version"
)

func (s *Server) routeAuth(c *reqCtx, segs []string) {
	if len(segs) == 0 {
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	switch segs[0] {
	case "login":
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		s.handleLogin(c)
	case "guest":
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		s.handleGuest(c)
	case "logout":
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		s.auth.Logout(c.token)
		s.setSessionCookie(c, "", -1)
		c.ok(map[string]any{"ok": true})
	case "me":
		if c.user == nil {
			c.fail(http.StatusUnauthorized, "unauthorized", "请先登录")
			return
		}
		c.ok(map[string]any{"user": c.user, "version": version.Version})
	case "password":
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		s.requireUser(c, func() { s.handleChangePassword(c) })
	default:
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
	}
}

func (s *Server) routePublic(c *reqCtx, segs []string) {
	if len(segs) > 0 && segs[0] == "site" {
		c.ok(map[string]any{
			"settings": s.settings.Public(),
			"version":  version.Version,
		})
		return
	}
	c.fail(http.StatusNotFound, "not_found", "接口不存在")
}

func (s *Server) handleLogin(c *reqCtx) {
	if !c.requireWrite() {
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(c.r, &body); err != nil {
		c.fail(http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if body.Username == "" || body.Password == "" {
		c.fail(http.StatusBadRequest, "bad_request", "请输入用户名和密码")
		return
	}
	token, user, err := s.auth.Authenticate(body.Username, body.Password, clientIP(c.r), c.r.UserAgent())
	if err != nil {
		status := http.StatusUnauthorized
		code := "invalid_credentials"
		switch {
		case errors.Is(err, auth.ErrTooManyAttempts):
			status = http.StatusTooManyRequests
			code = "too_many_attempts"
		case errors.Is(err, auth.ErrAccountDisabled):
			status = http.StatusForbidden
			code = "account_disabled"
		}
		s.logs.Write("warn", "auth", "登录失败："+body.Username+" ("+clientIP(c.r)+")")
		c.fail(status, code, err.Error())
		return
	}
	s.setSessionCookie(c, token, int(auth.SessionTTL/time.Second))
	s.logs.Write("info", "auth", "用户登录："+user.Username)
	c.ok(map[string]any{"user": user})
}

func (s *Server) handleGuest(c *reqCtx) {
	if !s.settings.Get().GuestAccess {
		c.fail(http.StatusForbidden, "guest_disabled", "访客访问未开启")
		return
	}
	token, user, err := s.auth.CreateGuestSession(c.r.UserAgent(), clientIP(c.r))
	if err != nil {
		c.fail(http.StatusForbidden, "guest_failed", err.Error())
		return
	}
	s.setSessionCookie(c, token, int(auth.SessionTTL/time.Second))
	c.ok(map[string]any{"user": user})
}

func (s *Server) handleChangePassword(c *reqCtx) {
	if !c.requireWrite() {
		return
	}
	var body struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if err := decodeJSON(c.r, &body); err != nil {
		c.fail(http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.auth.ChangePassword(c.user.ID, body.OldPassword, body.NewPassword, c.token); err != nil {
		c.fail(http.StatusBadRequest, "password_change_failed", err.Error())
		return
	}
	s.logs.Write("info", "auth", "用户修改密码："+c.user.Username)
	c.ok(map[string]any{"ok": true})
}

func (s *Server) setSessionCookie(c *reqCtx, value string, maxAge int) {
	http.SetCookie(c.w, &http.Cookie{
		Name:     "ym_session",
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(c.r),
		MaxAge:   maxAge,
		Expires:  time.Now().Add(time.Duration(maxAge) * time.Second),
	})
}
