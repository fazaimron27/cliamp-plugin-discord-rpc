package providerartwork

// This file adapts the test suite's net/http servers to the artwork Fetcher
// seam. Production code sees only artwork.Fetcher; tests use a real client so
// request shape, headers, and status handling stay the same.

import (
	"context"
	"io"
	"net/http"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/artwork"
)

type testFetcher struct {
	client *http.Client
}

func (f testFetcher) Fetch(ctx context.Context, request artwork.FetchRequest) (artwork.FetchResponse, error) {
	req, err := http.NewRequestWithContext(ctx, request.Method, request.URL, nil)
	if err != nil {
		return artwork.FetchResponse{}, err
	}
	for key, value := range request.Headers {
		req.Header.Set(key, value)
	}
	client := f.client
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(req)
	if err != nil {
		return artwork.FetchResponse{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return artwork.FetchResponse{}, err
	}
	return artwork.FetchResponse{Status: response.StatusCode, Body: body, Header: response.Header}, nil
}

func fetcherFor(client *http.Client) artwork.Fetcher {
	return testFetcher{client: client}
}
