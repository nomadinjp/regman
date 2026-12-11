package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"regman/internal/registry"
)

// Exercise browser endpoints against a Basic-auth registry with moving tags,
// a shared manifest, a denied tag and a DELETE whose response is lost.
func TestBatchRemovesOnlyConfirmedTags(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	var mu sync.Mutex
	tags := map[string]string{"stable": digest, "old": digest, "moving": digest, "denied": digest, "lost": digest}
	var deletes []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		if user != "operator" || pass != "secret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="registry"`)
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v2/":
			fmt.Fprint(w, "{}")
			return
		case "/v2/_catalog":
			fmt.Fprint(w, `{"repositories":["team/app"]}`)
			return
		}
		tag, ok := strings.CutPrefix(r.URL.Path, "/v2/team/app/manifests/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		d, ok := tags[tag]
		if !ok {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"errors":[{"code":"MANIFEST_UNKNOWN"}]}`)
			return
		}
		if r.Method == "HEAD" {
			w.Header().Set("Docker-Content-Digest", d)
			return
		}
		if r.Method != "DELETE" {
			t.Errorf("unexpected method %s", r.Method)
			return
		}
		deletes = append(deletes, tag)
		if tag == "denied" {
			w.WriteHeader(403)
			return
		}
		delete(tags, tag)
		if tag == "lost" {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(202)
	}))
	defer upstream.Close()
	e, err := registry.Parse(upstream.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	h := New(t.Context(), e)
	call := func(path, body string, cookie *http.Cookie, header bool, code int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if header {
			r.Header.Set("X-Regman-Request", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: got %d, wanted %d: %s", path, w.Code, code, w.Body)
		}
		return w
	}
	login := func() *http.Cookie {
		w := call("/api/login", `{"username":"operator","password":"secret"}`, nil, true, 200)
		c := w.Result().Cookies()[0]
		if !c.HttpOnly || c.MaxAge != 8*60*60 || strings.Contains(c.Value, "secret") {
			t.Fatal("invalid session cookie")
		}
		return c
	}
	call("/api/job", "", nil, false, 401)
	call("/api/login", `{"username":"operator","password":"wrong"}`, nil, true, 401)
	c := login()
	call("/api/preview", `{}`, c, false, 403)
	call("/api/preview", `{"repo":"team/app","tags":["sha256:abc"]}`, c, true, 400)
	w := call("/api/preview", `{"repo":"team/app","tags":["old","moving","denied","lost","gone"]}`, c, true, 200)
	var b batch
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if len(b.Items) != 5 || b.Items[0].Digest != digest || b.Items[4].State != "absent" {
		t.Fatalf("preview: %+v", b)
	}
	body := fmt.Sprintf(`{"id":%q}`, b.ID)
	other := login()
	call("/api/delete", body, other, true, 409)
	mu.Lock()
	tags["moving"] = "sha256:" + strings.Repeat("b", 64)
	mu.Unlock()
	call("/api/delete", body, c, true, 202)
	call("/api/delete", body, c, true, 200)
	deadline := time.Now().Add(10 * time.Second)
	for !b.Done {
		w = call("/api/job", "", c, false, 200)
		if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	var states []string
	for _, it := range b.Items {
		states = append(states, it.State)
	}
	if !reflect.DeepEqual(states, []string{"deleted", "changed", "failed", "absent", "absent"}) {
		t.Fatal(states)
	}
	mu.Lock()
	if !reflect.DeepEqual(deletes, []string{"old", "denied", "lost"}) || tags["stable"] != digest {
		t.Fatal(deletes, tags)
	}
	mu.Unlock()
	logout := call("/api/logout", "{}", c, true, 200)
	cleared := logout.Result().Cookies()
	if len(cleared) != 1 || cleared[0].Name != c.Name || cleared[0].Path != c.Path || cleared[0].MaxAge >= 0 || cleared[0].Value != "" {
		t.Fatal("logout did not clear the persistent session cookie")
	}
	call("/api/job", "", c, false, 401)
}

func TestSessionExpiryCancelsPendingWork(t *testing.T) {
	login := time.Now()
	ctx, cancel := context.WithCancel(t.Context())
	v := &session{ctx: ctx, cancel: cancel, expires: login.Add(sessionLifetime)}
	s := server{sessions: map[string]*session{"id": v}}
	s.expire(login.Add(8*time.Hour - time.Second))
	if s.sessions["id"] != v || ctx.Err() != nil {
		t.Fatal("idle session expired early")
	}
	s.expire(login.Add(8 * time.Hour))
	if len(s.sessions) != 0 || ctx.Err() == nil {
		t.Fatal("expired session retained")
	}
}

func TestCancelStopsRemainingItems(t *testing.T) {
	checking := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/":
			fmt.Fprint(w, "{}")
		case r.Method == "HEAD" && strings.HasSuffix(r.URL.Path, "/first"):
			close(checking)
			<-r.Context().Done()
		default:
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer upstream.Close()
	endpoint, err := registry.Parse(upstream.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &batch{ID: "job", Repo: "app", Items: []item{{Tag: "first", State: "ready"}, {Tag: "second", State: "ready"}}}
	v := session{client: endpoint.Login("test", "test"), job: b, stopJob: cancel}
	done := make(chan struct{})
	go func() { v.run(ctx, b); close(done) }()
	select {
	case <-checking:
	case <-time.After(5 * time.Second):
		t.Fatal("recheck never started")
	}
	req := httptest.NewRequest("POST", "/api/cancel", strings.NewReader(`{"id":"job"}`))
	w := httptest.NewRecorder()
	(&server{}).cancelJob(w, req, &v)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("job did not stop")
	}
	if w.Code != 200 || !b.Done || b.Items[0].State != "cancelled" || b.Items[1].State != "cancelled" {
		t.Fatalf("cancel response %d, job %+v", w.Code, b)
	}
}

func TestLocalLinkSingleUse(t *testing.T) {
	e, err := registry.Parse("registry.example", false)
	if err != nil {
		t.Fatal(err)
	}
	const host = "127.0.0.1:8080"
	var terminal strings.Builder
	h := NewLocal(t.Context(), e.Login("user", "pass"), host, &terminal)
	extract := func(line string) string {
		_, token, ok := strings.Cut(strings.TrimSpace(line), "#login=")
		if !ok || token == "" {
			t.Fatal("missing terminal link")
		}
		return token
	}
	token := extract(terminal.String())
	terminal.Reset()
	call := func(host, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/local-login", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)))
		req.Header.Set("X-Regman-Request", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if call("example.com", token).Code != 403 || call(host, "").Code != 403 {
		t.Fatal("invalid exchange accepted")
	}
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- call(host, token) }()
	}
	var accepted, denied int
	for range 2 {
		w := <-results
		switch w.Code {
		case 200:
			accepted++
			if len(w.Result().Cookies()) != 1 || !w.Result().Cookies()[0].HttpOnly {
				t.Fatal("missing session cookie")
			}
		case 403:
			denied++
		default:
			t.Fatalf("unexpected status %d", w.Code)
		}
	}
	if accepted != 1 || denied != 1 {
		t.Fatal("link must succeed exactly once")
	}
	next := extract(terminal.String())
	if next == token || call(host, next).Code != 200 {
		t.Fatal("replacement link did not work")
	}
}
