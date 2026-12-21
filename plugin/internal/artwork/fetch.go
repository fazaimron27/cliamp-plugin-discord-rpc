package artwork

// This file is the HTTP seam for the Wasm plugin. A Wasm guest reaches the
// network through Cliamp's http host service, so the catalog clients ask a
// Fetcher for one request at a time and never open a socket themselves.

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

const (
	// UserAgent identifies the plugin in requests to public catalog and
	// provider services.
	UserAgent = "cliamp-discord-rpc/3.0.0"
	// MaxResponseSize caps how much of any catalog response is retained.
	MaxResponseSize = 1 << 20
	// FailureRetry is how long a missing answer stands before it is asked
	// about again.
	FailureRetry = 30 * time.Second
	// CacheTTL bounds how long a resolved URL is reused.
	CacheTTL = time.Hour
)

const (
	statusOK                  = 200
	statusMovedPermanently    = 301
	statusFound               = 302
	statusSeeOther            = 303
	statusUnauthorized        = 401
	statusPaymentRequired     = 402
	statusForbidden           = 403
	statusNotFound            = 404
	statusTemporaryRedirect   = 307
	statusPermanentRedirect   = 308
	statusTooManyRequests     = 429
	statusInternalServerError = 500
)

// FetchRequest is one HTTP request handed to the host service.
type FetchRequest struct {
	Method  string
	URL     string
	Headers map[string]string
}

// FetchResponse is the bounded answer the host service returns.
type FetchResponse struct {
	Status int
	Body   []byte
	Header map[string][]string
}

// Fetcher performs one HTTP request through Cliamp's plugin service.
type Fetcher interface {
	Fetch(ctx context.Context, request FetchRequest) (FetchResponse, error)
}

// statusText renders a status line for error messages without pulling
// net/http into the Wasm binary.
func statusText(status int) string {
	switch status {
	case statusOK:
		return "OK"
	case statusMovedPermanently:
		return "Moved Permanently"
	case statusFound:
		return "Found"
	case statusSeeOther:
		return "See Other"
	case statusUnauthorized:
		return "Unauthorized"
	case statusPaymentRequired:
		return "Payment Required"
	case statusForbidden:
		return "Forbidden"
	case statusNotFound:
		return "Not Found"
	case statusTemporaryRedirect:
		return "Temporary Redirect"
	case statusPermanentRedirect:
		return "Permanent Redirect"
	case statusTooManyRequests:
		return "Too Many Requests"
	case statusInternalServerError:
		return "Internal Server Error"
	default:
		return fmt.Sprintf("status %s", strconv.Itoa(status))
	}
}
