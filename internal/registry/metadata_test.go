package registry

import (
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	upstream "github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

func TestTagMetadata(t *testing.T) {
	s := httptest.NewServer(upstream.New())
	defer s.Close()
	e, err := Parse(s.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	repo := e.reg.Repo("team/app")
	stamp := time.Date(2026, 9, 13, 15, 30, 12, 0, time.UTC)
	image, err := mutate.CreatedAt(empty.Image, v1.Time{Time: stamp})
	if err != nil {
		t.Fatal(err)
	}
	config, err := image.ConfigFile()
	if err != nil {
		t.Fatal(err)
	}
	config.OS = "linux"
	config.Architecture = "amd64"
	image, err = mutate.ConfigFile(image, config)
	if err != nil {
		t.Fatal(err)
	}
	index := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{Add: image, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: "amd64"}}})
	index = mutate.AppendManifests(index, mutate.IndexAddendum{Add: empty.Image, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: "arm", Variant: "v7"}}}, mutate.IndexAddendum{Add: empty.Image, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "unknown", Architecture: "unknown"}}})
	annotated := stamp.Add(time.Hour)
	indexWithDate := mutate.Annotations(index, map[string]string{"org.opencontainers.image.created": annotated.Format(time.RFC3339)}).(v1.ImageIndex)
	for _, tc := range []struct {
		tag       string
		artifact  remote.Taggable
		want      time.Time
		platforms []string
	}{
		{"single", image, stamp, []string{"linux/amd64"}},
		{"multi", index, stamp, []string{"linux/amd64", "linux/arm/v7"}},
		{"dated-index", indexWithDate, annotated, []string{"linux/amd64", "linux/arm/v7"}},
		{"undated", empty.Image, time.Time{}, nil},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			if err := remote.Push(repo.Tag(tc.tag), tc.artifact); err != nil {
				t.Fatal(err)
			}
			got, err := e.Login("user", "password").Metadata(t.Context(), "team/app", tc.tag)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Platforms, tc.platforms) {
				t.Fatalf("platforms: %v, want %v", got.Platforms, tc.platforms)
			}
			if tc.want.IsZero() {
				if got.Created != nil {
					t.Fatalf("expected unknown, got %v", got.Created)
				}
			} else if got.Created == nil || !got.Created.Equal(tc.want) {
				t.Fatalf("got %v, want %v", got.Created, tc.want)
			}
		})
	}
}
