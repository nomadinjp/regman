package registry

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPaginationAndIdempotentDelete(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/":
			fmt.Fprint(w, "{}")
		case "/v2/a/b/tags/list":
			if r.URL.Query().Get("last") == "" {
				w.Header().Set("Link", `</v2/a/b/tags/list?n=1&last=a>; rel="next"`)
				fmt.Fprint(w, `{"tags":["a"]}`)
			} else {
				fmt.Fprint(w, `{"tags":["b"]}`)
			}
		case "/v2/a/b/manifests/gone":
			w.WriteHeader(404)
			fmt.Fprint(w, `{"errors":[{"code":"MANIFEST_UNKNOWN"}]}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer up.Close()
	e, err := Parse(up.URL+"/", false)
	if err != nil {
		t.Fatal(err)
	}
	c := e.Login("x", "y")
	ctx := t.Context()
	first, err := c.List(ctx, "a/b", "")
	if err != nil || first.Next != "a" {
		t.Fatal(first, err)
	}
	second, err := c.List(ctx, "a/b", first.Next)
	if err != nil || second.Next != "" || second.Items[0] != "b" {
		t.Fatal(second, err)
	}
	if changed, err := c.RemoveTag(ctx, "a/b", "gone"); changed || err != nil {
		t.Fatal(changed, err)
	}
	for _, tag := range []string{"", ".", "..", "sha256:" + strings.Repeat("a", 64), "x/y", "tag?foo"} {
		if _, err := c.RemoveTag(ctx, "a/b", tag); err == nil {
			t.Errorf("accepted %q", tag)
		}
	}
}
