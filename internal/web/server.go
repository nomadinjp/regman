package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"regman/internal/registry"
)

//go:embed static
var assets embed.FS

const cookieName = "regman_session"
const sessionLifetime = 8 * time.Hour

type localLogin struct {
	client   *registry.Client
	host     string
	terminal io.Writer
	token    string // guarded by server.mu after startup
}

func (l *localLogin) issueLink() {
	l.token = id()
	fmt.Fprintf(l.terminal, "One-time sign-in link: http://%s/#login=%s\n", l.host, l.token)
}

type server struct {
	local    *localLogin
	endpoint registry.Endpoint
	ctx      context.Context
	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	client  *registry.Client
	ctx     context.Context
	cancel  context.CancelFunc
	expires time.Time
	mu      sync.Mutex
	preview *batch
	job     *batch
	stopJob context.CancelFunc
}

func NewLocal(ctx context.Context, client *registry.Client, host string, terminal io.Writer) http.Handler {
	local := &localLogin{client: client, host: host, terminal: terminal}
	local.issueLink()
	return newServer(ctx, client.Endpoint, local)
}

func New(ctx context.Context, endpoint registry.Endpoint) http.Handler {
	return newServer(ctx, endpoint, nil)
}

func newServer(ctx context.Context, endpoint registry.Endpoint, local *localLogin) http.Handler {
	s := &server{ctx: ctx, endpoint: endpoint, local: local, sessions: make(map[string]*session)}
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /", http.FileServerFS(static))
	mux.HandleFunc("GET /api/session", s.status)
	if local != nil {
		mux.HandleFunc("POST /api/local-login", s.exchangeLink)
	} else {
		mux.HandleFunc("POST /api/login", s.login)
	}
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/list", s.auth(s.list))
	mux.HandleFunc("GET /api/metadata", s.auth(s.metadata))
	mux.HandleFunc("GET /api/digest", s.auth(s.digest))
	mux.HandleFunc("POST /api/preview", s.auth(s.preview))
	mux.HandleFunc("POST /api/delete", s.auth(s.start))
	mux.HandleFunc("GET /api/job", s.auth(s.job))
	mux.HandleFunc("POST /api/cancel", s.auth(s.cancelJob))
	go s.reap()
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if local != nil && r.Host != local.host {
			fail(w, http.StatusForbidden, "请使用终端输出的本机地址")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if r.Method == http.MethodPost && r.Header.Get("X-Regman-Request") != "1" {
			fail(w, 403, "请求来源无效")
			return
		}
		protected.ServeHTTP(w, r)
	})
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	respond(w, status, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "请求内容无效")
		return false
	}
	return true
}

func id() string { var b [32]byte; rand.Read(b[:]); return base64.RawURLEncoding.EncodeToString(b[:]) }
func upstreamMessage(err error) string {
	switch registry.Status(err) {
	case 401:
		return "Registry 认证失败，请检查用户名和密码"
	case 403:
		return "Registry 拒绝了当前账户的操作"
	case 404:
		return "Registry 中找不到该目标"
	case 405:
		return "Registry 未启用或不支持此操作"
	case 429:
		return "Registry 请求过于频繁，请稍后重试"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Registry 请求超时"
	}
	return "Registry 请求失败，请检查上游连接或配置"
}

func (s *server) expire(now time.Time) {
	for k, v := range s.sessions {
		if !now.Before(v.expires) {
			v.cancel()
			delete(s.sessions, k)
		}
	}
}

func (s *server) reap() {
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-timer.C:
			s.mu.Lock()
			s.expire(now)
			s.mu.Unlock()
		}
	}
}

func (s *server) current(r *http.Request) *session {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(time.Now())
	return s.sessions[cookie.Value]
}

func (s *server) auth(next func(http.ResponseWriter, *http.Request, *session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := s.current(r)
		if v == nil {
			fail(w, 401, "请重新登录")
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		stop := context.AfterFunc(v.ctx, cancel)
		defer cancel()
		defer stop()
		next(w, r.WithContext(ctx), v)
	}
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	respond(w, 200, map[string]any{"registry": s.endpoint.String(), "authenticated": s.current(r) != nil, "local": s.local != nil})
}

func (s *server) forget(r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if v := s.sessions[c.Value]; v != nil {
			v.cancel()
			delete(s.sessions, c.Value)
		}
	}
}

func sessionCookie(r *http.Request, value string, age int) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || strings.HasPrefix(r.Header.Get("Origin"), "https://"), MaxAge: age}
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if !decode(w, r, &in) {
		return
	}
	if in.Username == "" || in.Password == "" {
		fail(w, 400, "请输入用户名和密码")
		return
	}
	c := s.endpoint.Login(in.Username, in.Password)
	if _, err := c.List(r.Context(), "", ""); err != nil {
		status := http.StatusBadGateway
		if code := registry.Status(err); code == http.StatusUnauthorized || code == http.StatusForbidden {
			status = code
		}
		fail(w, status, upstreamMessage(err))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startSession(w, r, c)
}

func (s *server) exchangeLink(w http.ResponseWriter, r *http.Request) {
	var in struct{ Token string }
	if !decode(w, r, &in) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if subtle.ConstantTimeCompare([]byte(in.Token), []byte(s.local.token)) != 1 {
		fail(w, http.StatusForbidden, "链接无效或已使用，请打开终端中的最新链接")
		return
	}
	if s.startSession(w, r, s.local.client) {
		s.local.issueLink()
	}
}

// Caller holds s.mu so exchanging a link and rotating it is atomic.
func (s *server) startSession(w http.ResponseWriter, r *http.Request, c *registry.Client) bool {
	now := time.Now()
	s.expire(now)
	s.forget(r)
	if len(s.sessions) >= 64 {
		fail(w, 503, "会话已满，请稍后重试")
		return false
	}
	ctx, cancel := context.WithCancel(s.ctx)
	key := id()
	s.sessions[key] = &session{client: c, ctx: ctx, cancel: cancel, expires: now.Add(sessionLifetime)}
	http.SetCookie(w, sessionCookie(r, key, int(sessionLifetime.Seconds())))
	respond(w, 200, true)
	return true
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.forget(r)
	s.mu.Unlock()
	http.SetCookie(w, sessionCookie(r, "", -1))
	respond(w, 200, true)
}

func (s *server) list(w http.ResponseWriter, r *http.Request, v *session) {
	q := r.URL.Query()
	if repo := q.Get("repo"); repo != "" && !registry.ValidRepo(repo) {
		fail(w, 400, "仓库名无效")
		return
	}
	page, err := v.client.List(r.Context(), q.Get("repo"), q.Get("last"))
	if err != nil {
		fail(w, 502, upstreamMessage(err))
		return
	}
	respond(w, 200, page)
}

func (s *server) digest(w http.ResponseWriter, r *http.Request, v *session) {
	q := r.URL.Query()
	if !registry.ValidRepo(q.Get("repo")) || !registry.ValidTag(q.Get("tag")) {
		fail(w, 400, "标签无效")
		return
	}
	d, err := v.client.Digest(r.Context(), q.Get("repo"), q.Get("tag"))
	if err != nil {
		fail(w, 502, upstreamMessage(err))
		return
	}
	respond(w, 200, d)
}
func (s *server) metadata(w http.ResponseWriter, r *http.Request, v *session) {
	q := r.URL.Query()
	if !registry.ValidRepo(q.Get("repo")) || !registry.ValidTag(q.Get("tag")) {
		fail(w, 400, "标签无效")
		return
	}
	d, err := v.client.Metadata(r.Context(), q.Get("repo"), q.Get("tag"))
	if err != nil {
		fail(w, 502, upstreamMessage(err))
		return
	}
	respond(w, 200, d)
}
