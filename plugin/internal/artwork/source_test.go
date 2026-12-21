package artwork

// This file holds the fake provider-specific sources used by the generic
// artwork tests and the guards on their contract: placement selection, the
// cover-host gate on returned images, and optional pacing.

import (
	"context"
	"testing"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/provider"
)

const providerArtworkImage = "https://resources.tidal.com/images/provider-track.jpg"

type fakeProviderSource struct {
	placement Placement
	handles   func(provider.Target) bool
	resolve   func(context.Context, Request, provider.Target) (ProviderResult, error)
	calls     int
}

func (s *fakeProviderSource) Placement() Placement {
	if s.placement == "" {
		return PlacementTrackArtwork
	}
	return s.placement
}

func (s *fakeProviderSource) Handles(target provider.Target) bool {
	if s.handles != nil {
		return s.handles(target)
	}
	return true
}

func (s *fakeProviderSource) Resolve(ctx context.Context, request Request, target provider.Target) (ProviderResult, error) {
	s.calls++
	if s.resolve != nil {
		return s.resolve(ctx, request, target)
	}
	return ProviderResult{}, nil
}

type fakePacedSource struct {
	*fakeProviderSource
	wait time.Duration
}

func (s *fakePacedSource) PaceWait() time.Duration {
	return s.wait
}

func TestResolverIgnoresProviderSourcesWithUnknownPlacement(t *testing.T) {
	source := &fakeProviderSource{
		placement: Placement("not-a-placement"),
		resolve: func(context.Context, Request, provider.Target) (ProviderResult, error) {
			return ProviderResult{Image: providerArtworkImage}, nil
		},
	}
	resolver := Resolver{
		LastFM:          NewLastFM(""),
		ProviderSources: []ProviderSource{source},
	}
	info, err := finalAnswer(context.Background(), resolver, Request{
		Path: "/music/song.flac", Artist: "A", Title: "T",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image != "" {
		t.Errorf("Image = %q; want an unknown placement to contribute nothing", info.Image)
	}
	if source.calls != 0 {
		t.Errorf("source calls = %d; want 0 for an unknown placement", source.calls)
	}
}

func TestResolverGatesProviderArtworkThroughCoverHosts(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"allowlisted host", providerArtworkImage, providerArtworkImage},
		{"unlisted host", "https://evil.example/cover.jpg", ""},
		{"lookalike host", "https://resources.tidal.com.evil.example/cover.jpg", ""},
		{"http is refused", "http://resources.tidal.com/images/cover.jpg", ""},
		{"derived-only host is refused", "https://i.ytimg.com/vi/dQw4w9WgXcQ/mqdefault.jpg", ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			source := &fakeProviderSource{
				resolve: func(context.Context, Request, provider.Target) (ProviderResult, error) {
					return ProviderResult{Image: testCase.raw}, nil
				},
			}
			resolver := Resolver{
				LastFM:          NewLastFM(""),
				ProviderSources: []ProviderSource{source},
			}
			info, err := finalAnswer(context.Background(), resolver, Request{
				Path: "/music/song.flac", Artist: "A", Title: "T",
			})
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if info.Image != testCase.want {
				t.Errorf("Image = %q; want %q", info.Image, testCase.want)
			}
			if source.calls != 1 {
				t.Errorf("source calls = %d; want 1", source.calls)
			}
		})
	}
}

func TestResolverTriesProviderSourcesInOrder(t *testing.T) {
	first := &fakeProviderSource{}
	second := &fakeProviderSource{
		resolve: func(context.Context, Request, provider.Target) (ProviderResult, error) {
			return ProviderResult{Image: providerArtworkImage}, nil
		},
	}
	third := &fakeProviderSource{
		resolve: func(context.Context, Request, provider.Target) (ProviderResult, error) {
			return ProviderResult{Image: "https://i.scdn.co/image/third.jpg"}, nil
		},
	}
	resolver := Resolver{
		LastFM:          NewLastFM(""),
		ProviderSources: []ProviderSource{first, second, third},
	}
	info, err := finalAnswer(context.Background(), resolver, Request{
		Path: "/music/song.flac", Artist: "A", Title: "T",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image != providerArtworkImage {
		t.Errorf("Image = %q; want the first source with a cover %q", info.Image, providerArtworkImage)
	}
	if first.calls != 1 || second.calls != 1 {
		t.Errorf("calls = (%d, %d); want both tried before a cover was found", first.calls, second.calls)
	}
	if third.calls != 0 {
		t.Errorf("third source calls = %d; want 0 after a cover was found", third.calls)
	}
}

func TestResolverCoveredSkipsProviderSources(t *testing.T) {
	const cover = "https://resources.tidal.com/images/covered.jpg"
	source := &fakeProviderSource{
		resolve: func(context.Context, Request, provider.Target) (ProviderResult, error) {
			return ProviderResult{Image: providerArtworkImage}, nil
		},
	}
	resolver := Resolver{
		LastFM:          NewLastFM("key"),
		ProviderSources: []ProviderSource{source},
	}
	info, err := finalAnswer(context.Background(), resolver, Request{
		Path: "/music/song.flac", Artist: "A", Title: "T", AlbumArtURL: cover, Covered: true,
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image != cover {
		t.Errorf("Image = %q; want the covered cover %q", info.Image, cover)
	}
	if source.calls != 0 {
		t.Errorf("source calls = %d; want 0 for a covered track", source.calls)
	}
}

func TestResolverSkipsProviderSourceThatDoesNotHandleTarget(t *testing.T) {
	source := &fakeProviderSource{
		handles: func(provider.Target) bool { return false },
		resolve: func(context.Context, Request, provider.Target) (ProviderResult, error) {
			return ProviderResult{Image: providerArtworkImage}, nil
		},
	}
	resolver := Resolver{
		LastFM:          NewLastFM(""),
		ProviderSources: []ProviderSource{source},
	}
	info, err := finalAnswer(context.Background(), resolver, Request{
		Path: "/music/song.flac", Artist: "A", Title: "T",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if info.Image != "" {
		t.Errorf("Image = %q; want no image from a source that does not handle the target", info.Image)
	}
	if source.calls != 0 {
		t.Errorf("source calls = %d; want 0 when Handles is false", source.calls)
	}
}

func TestLookupWaitsForProviderSourcePacing(t *testing.T) {
	source := &fakePacedSource{
		fakeProviderSource: &fakeProviderSource{
			resolve: func(context.Context, Request, provider.Target) (ProviderResult, error) {
				return ProviderResult{Image: providerArtworkImage}, nil
			},
		},
		wait: time.Second,
	}
	resolver := Resolver{
		LastFM:          NewLastFM(""),
		ProviderSources: []ProviderSource{source},
	}
	lookup, _ := resolver.Begin(Request{Path: "/music/song.flac", Artist: "A", Title: "T"})
	step := lookup.Step()
	if step.Wait != time.Second {
		t.Fatalf("first Step Wait = %v; want 1s from the source", step.Wait)
	}
	if source.calls != 0 {
		t.Fatalf("source calls = %d; want 0 while pacing", source.calls)
	}
	source.wait = 0
	reports, err, _ := runIncremental(t, lookup, nil)
	if err != nil {
		t.Fatalf("lookup error = %v", err)
	}
	if len(reports) != 1 || reports[0].Image != providerArtworkImage {
		t.Fatalf("reports = %+v; want provider artwork", reports)
	}
	if source.calls != 1 {
		t.Errorf("source calls = %d; want 1 after the pacing wait", source.calls)
	}
}
