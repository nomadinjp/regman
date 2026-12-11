// Package registry provides the Registry operations shared by regman serve and the CLI.
package registry

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
)

var repoPattern = regexp.MustCompile("^[a-z0-9]+(([._]|__|-+)[a-z0-9]+)*(/[a-z0-9]+(([._]|__|-+)[a-z0-9]+)*)*$")
var tagPattern = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$")

func ValidRepo(repo string) bool { return len(repo) <= 255 && repoPattern.MatchString(repo) }
func ValidTag(tag string) bool   { return tagPattern.MatchString(tag) }

type Endpoint struct {
	reg       name.Registry
	scheme    string
	transport http.RoundTripper
}

func (e Endpoint) String() string { return e.scheme + "://" + e.reg.RegistryStr() }

func Parse(address string, insecure bool) (Endpoint, error) {
	var e Endpoint
	if address == "" {
		return e, errors.New("registry address required (--registry)")
	}
	explicit := strings.Contains(address, "://")
	if !explicit {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && u.Scheme != "http") {
		return e, errors.New("expected a registry hostname or HTTP(S) origin")
	}
	opts := []name.Option{name.StrictValidation}
	if u.Scheme == "http" || insecure {
		opts = append(opts, name.Insecure)
	}
	e.reg, err = name.NewRegistry(u.Host, opts...)
	if err != nil {
		return e, err
	}
	e.scheme = u.Scheme
	if !explicit {
		e.scheme = e.reg.Scheme()
	}
	base := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		base.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	requiredScheme := ""
	if explicit {
		requiredScheme = e.scheme
	}
	e.transport = schemeTransport{base, e.reg.RegistryStr(), requiredScheme}
	return e, nil
}

// Keep the configured scheme during the library's HTTPS/HTTP challenge negotiation.
type schemeTransport struct {
	base         http.RoundTripper
	host, scheme string
}

func (t schemeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if (r.URL.Host == t.host && t.scheme != "" && r.URL.Scheme != t.scheme) ||
		(r.URL.Host != t.host && r.URL.Scheme != "https") {
		return nil, errors.New("unexpected registry transport scheme")
	}
	return t.base.RoundTrip(r)
}

type Client struct {
	Endpoint
	auth authn.Authenticator
}

func (e Endpoint) Login(user, pass string) *Client {
	return &Client{e, &authn.Basic{Username: user, Password: pass}}
}

func (e Endpoint) CLI(user, pass string) (*Client, error) {
	if user != "" || pass != "" {
		return e.Login(user, pass), nil
	}
	a, err := authn.DefaultKeychain.Resolve(e.reg)
	return &Client{e, a}, err
}

const manifestTypes = "application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json"

func (c *Client) request(ctx context.Context, method, path, scope string) (*http.Response, error) {
	rt, err := transport.NewWithContext(ctx, c.reg, c.auth, c.transport, []string{scope})
	if err != nil {
		return nil, err
	}
	client := http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, method, c.String()+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", manifestTypes+", application/json")
	return client.Do(req)
}

type Page struct {
	Items []string `json:"items"`
	Next  string   `json:"next"`
}

// List returns one page. Only the last cursor is carried forward from Link.
func (c *Client) List(ctx context.Context, repo, last string) (Page, error) {
	var page Page
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	path := "/v2/_catalog"
	scope := "registry:catalog:*"
	if repo != "" {
		if !ValidRepo(repo) {
			return page, errors.New("invalid repository name")
		}
		path = "/v2/" + repo + "/tags/list"
		scope = c.reg.Repo(repo).Scope("pull")
	}
	q := url.Values{"n": {"100"}}
	if last != "" {
		q.Set("last", last)
	}
	resp, err := c.request(ctx, http.MethodGet, path+"?"+q.Encode(), scope)
	if err != nil {
		return page, err
	}
	defer resp.Body.Close()
	if err := transport.CheckError(resp, http.StatusOK); err != nil {
		return page, err
	}
	var data struct{ Repositories, Tags []string }
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return page, err
	}
	page.Items = data.Repositories
	if repo != "" {
		page.Items = data.Tags
	}
	if page.Items == nil {
		page.Items = []string{}
	}
	if link := resp.Header.Get("Link"); link != "" {
		target, _, ok := strings.Cut(link, ">")
		u, err := url.Parse(strings.TrimPrefix(target, "<"))
		if !ok || err != nil {
			return page, errors.New("invalid registry pagination link")
		}
		page.Next = u.Query().Get("last")
		if page.Next == "" || page.Next <= last {
			return page, errors.New("invalid registry pagination cursor")
		}
	}
	return page, nil
}

func (c *Client) manifest(ctx context.Context, method, repo, tag string) (*http.Response, error) {
	if !ValidRepo(repo) || !ValidTag(tag) {
		return nil, errors.New("expected a repository and explicit tag name")
	}
	action := "pull"
	if method == http.MethodDelete {
		action = "pull,push,delete"
	}
	return c.request(ctx, method, "/v2/"+repo+"/manifests/"+tag, c.reg.Repo(repo).Scope(action))
}

func (c *Client) Digest(ctx context.Context, repo, tag string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := c.manifest(ctx, http.MethodHead, repo, tag)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := transport.CheckError(resp, http.StatusOK); err != nil {
		return "", err
	}
	digest := resp.Header.Get("Docker-Content-Digest")
	if _, err := v1.NewHash(digest); err != nil {
		return "", fmt.Errorf("invalid registry digest: %w", err)
	}
	return digest, nil
}

func Status(err error) int {
	var e *transport.Error
	if errors.As(err, &e) {
		return e.StatusCode
	}
	return 0
}

// RemoveTag returns false when the registry reports that the tag is already absent.
func (c *Client) RemoveTag(ctx context.Context, repo, tag string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := c.manifest(ctx, http.MethodDelete, repo, tag)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	err = transport.CheckError(resp, http.StatusAccepted, http.StatusOK)
	var e *transport.Error
	if errors.As(err, &e) && e.StatusCode == http.StatusNotFound {
		for _, d := range e.Errors {
			if d.Code == "MANIFEST_UNKNOWN" || d.Code == "NAME_UNKNOWN" {
				return false, nil
			}
		}
	}
	return err == nil, err
}
