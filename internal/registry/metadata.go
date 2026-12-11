package registry

import (
	"context"
	"errors"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

type TagMetadata struct {
	Created   *time.Time `json:"created"`
	Platforms []string   `json:"platforms,omitempty"`
}

func annotatedTime(annotations map[string]string) *time.Time {
	t, err := time.Parse(time.RFC3339, annotations["org.opencontainers.image.created"])
	if err != nil || t.IsZero() {
		return nil
	}
	return &t
}

// Metadata reads manifest and config metadata without fetching image layers.
func (c *Client) Metadata(ctx context.Context, repo, tag string) (TagMetadata, error) {
	var result TagMetadata
	if !ValidRepo(repo) || !ValidTag(tag) {
		return result, errors.New("invalid repository or tag")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ref := c.reg.Repo(repo).Tag(tag)
	desc, err := remote.Get(ref, remote.WithContext(ctx), remote.WithAuth(c.auth), remote.WithTransport(c.transport))
	if err != nil {
		return result, err
	}
	var img v1.Image
	switch {
	case desc.MediaType.IsIndex():
		index, err := desc.ImageIndex()
		if err != nil {
			return result, err
		}
		manifest, err := index.IndexManifest()
		if err != nil {
			return result, err
		}
		result.Created = annotatedTime(manifest.Annotations)
		platforms := map[string]bool{}
		var first *v1.Descriptor
		for i := range manifest.Manifests {
			entry := &manifest.Manifests[i]
			if !entry.MediaType.IsImage() || !knownPlatform(entry.Platform) || entry.Annotations["vnd.docker.reference.type"] == "attestation-manifest" {
				continue
			}
			platform := entry.Platform.String()
			if !platforms[platform] {
				platforms[platform] = true
				result.Platforms = append(result.Platforms, platform)
			}
			if first == nil {
				first = entry
			}
		}
		if first == nil || result.Created != nil {
			return result, nil
		}
		result.Created = annotatedTime(first.Annotations)
		if result.Created != nil {
			return result, nil
		}
		img, err = index.Image(first.Digest)
		if err != nil {
			return result, err
		}
	case desc.MediaType.IsImage():
		img, err = desc.Image()
		if err != nil {
			return result, err
		}
	}
	if img == nil {
		return result, nil
	}
	manifest, err := img.Manifest()
	if err != nil {
		return result, err
	}
	result.Created = annotatedTime(manifest.Annotations)
	if result.Created != nil && len(result.Platforms) > 0 {
		return result, nil
	}
	if !manifest.Config.MediaType.IsConfig() {
		return result, nil
	}
	cfg, err := img.ConfigFile()
	if err != nil {
		return result, err
	}
	if p := cfg.Platform(); len(result.Platforms) == 0 && knownPlatform(p) {
		result.Platforms = []string{p.String()}
	}
	if result.Created == nil && !cfg.Created.IsZero() {
		result.Created = &cfg.Created.Time
	}
	return result, nil
}

func knownPlatform(p *v1.Platform) bool {
	return p != nil && p.OS != "" && p.OS != "unknown" && p.Architecture != "" && p.Architecture != "unknown"
}
