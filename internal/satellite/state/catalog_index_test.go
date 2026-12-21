package state

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/stretchr/testify/require"
)

// imageBlobSize is the config plus layer size of img, the size the report
// uses for a single-platform image.
func imageBlobSize(t *testing.T, img v1.Image) int64 {
	t.Helper()
	m, err := img.Manifest()
	require.NoError(t, err)
	total := m.Config.Size
	for _, l := range m.Layers {
		total += l.Size
	}
	return total
}

func TestCollectCachedImagesIncludesMultiArchIndex(t *testing.T) {
	server := httptest.NewServer(registry.New())
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")

	single, err := random.Image(256, 1)
	require.NoError(t, err)
	singleTag, err := name.NewTag(host+"/library/single:1", name.Insecure)
	require.NoError(t, err)
	require.NoError(t, remote.Write(singleTag, single))

	amd64, err := random.Image(512, 2)
	require.NoError(t, err)
	arm64, err := random.Image(1024, 1)
	require.NoError(t, err)
	// Both platforms share one layer, which the registry stores once.
	shared, err := random.Layer(128, "application/vnd.oci.image.layer.v1.tar")
	require.NoError(t, err)
	amd64, err = mutate.AppendLayers(amd64, shared)
	require.NoError(t, err)
	arm64, err = mutate.AppendLayers(arm64, shared)
	require.NoError(t, err)

	idx := mutate.AppendManifests(empty.Index,
		mutate.IndexAddendum{Add: amd64, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: "amd64"}}},
		mutate.IndexAddendum{Add: arm64, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: "arm64"}}},
	)
	multiTag, err := name.NewTag(host+"/library/multi:1", name.Insecure)
	require.NoError(t, err)
	require.NoError(t, remote.WriteIndex(multiTag, idx))

	images, err := collectCachedImages(testContext(), host, true)
	require.NoError(t, err)

	byRepo := map[string]CachedImage{}
	for _, img := range images {
		ref, _, _ := strings.Cut(img.Reference, "@")
		byRepo[ref] = img
	}
	require.Len(t, byRepo, 2, "both the single-platform image and the multi-arch index must be reported")

	singleDigest, err := single.Digest()
	require.NoError(t, err)
	require.Equal(t, host+"/library/single:1@"+singleDigest.String(), byRepo[host+"/library/single:1"].Reference)
	require.Equal(t, imageBlobSize(t, single), byRepo[host+"/library/single:1"].SizeBytes)

	idxDigest, err := idx.Digest()
	require.NoError(t, err)
	multi := byRepo[host+"/library/multi:1"]
	require.Equal(t, host+"/library/multi:1@"+idxDigest.String(), multi.Reference)
	sharedSize, err := shared.Size()
	require.NoError(t, err)
	wantSize := imageBlobSize(t, amd64) + imageBlobSize(t, arm64) - sharedSize
	require.Equal(t, wantSize, multi.SizeBytes, "the size counts every platform, with a shared layer counted once")
}
