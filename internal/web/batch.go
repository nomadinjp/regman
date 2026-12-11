package web

import (
	"context"
	"net/http"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"

	"regman/internal/registry"
)

type item struct {
	Tag     string `json:"tag"`
	Digest  string `json:"digest,omitempty"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}
type batch struct {
	ID      string `json:"id"`
	Repo    string `json:"repo"`
	Items   []item `json:"items"`
	Done    bool   `json:"done"`
	expires time.Time
}

func (s *server) preview(w http.ResponseWriter, r *http.Request, v *session) {
	var in struct {
		Repo string
		Tags []string
	}
	if !decode(w, r, &in) {
		return
	}
	if !registry.ValidRepo(in.Repo) || len(in.Tags) == 0 || len(in.Tags) > 500 {
		fail(w, 400, "每批请选择同一仓库内的 1 至 500 个标签")
		return
	}
	seen := map[string]bool{}
	b := &batch{ID: id(), Repo: in.Repo}
	for _, tag := range in.Tags {
		if !registry.ValidTag(tag) || seen[tag] {
			fail(w, 400, "标签无效或重复")
			return
		}
		seen[tag] = true
		b.Items = append(b.Items, item{Tag: tag})
	}
	var g errgroup.Group
	g.SetLimit(4)
	for i := range b.Items {
		if r.Context().Err() != nil {
			break
		}
		g.Go(func() error {
			it := &b.Items[i]
			d, err := v.client.Digest(r.Context(), b.Repo, it.Tag)
			switch {
			case err == nil:
				it.State = "ready"
				it.Digest = d
			case registry.Status(err) == 404:
				it.State = "absent"
			default:
				it.State = "failed"
				it.Message = upstreamMessage(err)
			}
			return nil
		})
	}
	g.Wait()
	if r.Context().Err() != nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.job != nil && !v.job.Done {
		fail(w, 409, "请等待当前删除任务完成")
		return
	}
	b.expires = time.Now().Add(5 * time.Minute)
	v.preview = b
	respond(w, 200, b)
}

func (s *server) start(w http.ResponseWriter, r *http.Request, v *session) {
	var in struct{ ID string }
	if !decode(w, r, &in) {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.job != nil && v.job.ID == in.ID {
		respond(w, 200, v.job)
		return
	}
	b := v.preview
	if b == nil || b.ID != in.ID || time.Now().After(b.expires) {
		fail(w, 409, "预览已失效，请重新预览")
		return
	}
	ctx, stop := context.WithCancel(v.ctx)
	v.stopJob = stop
	v.job = b
	v.preview = nil
	go v.run(ctx, b)
	respond(w, 202, b)
}

func (v *session) run(ctx context.Context, b *batch) {
	// Use one writer per session so cancelling a batch stops all remaining requests.
	defer func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		b.Done = true
		v.stopJob()
		v.stopJob = nil
	}()
	for i := range b.Items {
		v.mu.Lock()
		it := b.Items[i]
		v.mu.Unlock()
		if it.State != "ready" {
			continue
		}
		if ctx.Err() != nil {
			it.State = "cancelled"
		} else {
			it.State, it.Message = removeChecked(ctx, v.client, b.Repo, it)
		}
		v.mu.Lock()
		b.Items[i] = it
		v.mu.Unlock()
	}
}

func removeChecked(ctx context.Context, c *registry.Client, repo string, it item) (string, string) {
	digest, err := c.Digest(ctx, repo, it.Tag)
	if ctx.Err() != nil {
		return "cancelled", ""
	}
	if registry.Status(err) == 404 {
		return "absent", ""
	}
	if err != nil {
		return "failed", upstreamMessage(err)
	}
	if digest != it.Digest {
		return "changed", "标签已指向新的镜像，请重新预览"
	}
	removed, err := c.RemoveTag(ctx, repo, it.Tag)
	if err == nil {
		if removed {
			return "deleted", ""
		}
		return "absent", ""
	}
	if code := registry.Status(err); code >= 400 && code < 500 {
		return "failed", upstreamMessage(err)
	}
	// A lost response can follow a successful write. Reconcile without replaying DELETE.
	if _, check := c.Digest(ctx, repo, it.Tag); registry.Status(check) == 404 {
		return "absent", "删除请求后已确认标签不存在"
	}
	return "unknown", "未能确认删除结果，请刷新后重新预览"
}

func (s *server) job(w http.ResponseWriter, r *http.Request, v *session) {
	v.mu.Lock()
	if v.job == nil {
		v.mu.Unlock()
		respond(w, 200, nil)
		return
	}
	b := *v.job
	b.Items = slices.Clone(b.Items)
	v.mu.Unlock()
	respond(w, 200, b)
}

func (s *server) cancelJob(w http.ResponseWriter, r *http.Request, v *session) {
	var in struct{ ID string }
	if !decode(w, r, &in) {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.job == nil || v.job.ID != in.ID {
		fail(w, 409, "任务已变更")
		return
	}
	if v.stopJob != nil {
		v.stopJob()
	}
	respond(w, 200, true)
}
