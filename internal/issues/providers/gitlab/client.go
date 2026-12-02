// Package gitlab implements the bounded GitLab API surface used by Gomlin.
// Tokens are sent only in headers, redirects are refused, and mutations are
// never retried automatically because their outcome may already be committed.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gomnium/gomlin/internal/issues"
)

const (
	maxResponseBytes = 8 << 20
	maxPages         = 100
	getAttempts      = 3
)

type Client struct {
	baseURL    string
	token      string
	credential func() (string, error)
	http       *http.Client
}

// HTTPError deliberately omits response bodies and URLs. A proxy or API error
// can echo credentials, so callers may safely log this error's message.
type HTTPError struct {
	StatusCode int
}

func (e *HTTPError) AuthenticationRequired() bool { return e.StatusCode == http.StatusUnauthorized }
func (e *HTTPError) Is(err error) bool {
	return err == issues.ErrNotFound && e.StatusCode == http.StatusNotFound
}
func (e *HTTPError) Error() string {
	return fmt.Sprintf("GitLab API returned HTTP %d", e.StatusCode)
}

func IsNotFound(err error) bool {
	var apiErr *HTTPError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

// New accepts a GitLab instance URL, optionally including its installation
// subpath. HTTP is rejected unless the caller deliberately opts in.
func New(baseURL, token string, allowHTTP bool) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u == nil || u.Host == "" || u.Hostname() == "" || u.Opaque != "" {
		return nil, errors.New("GitLab URL must be an absolute HTTPS instance URL")
	}
	if u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
		return nil, errors.New("GitLab URL must use HTTPS (HTTP requires explicit opt-in)")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(baseURL, "\r\n\t") {
		return nil, errors.New("GitLab URL must not include credentials, query parameters, or a fragment")
	}
	if strings.TrimSpace(token) == "" || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("a nonempty GitLab token without line breaks is required")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	return &Client{
		baseURL: strings.TrimRight(u.String(), "/") + "/api/v4",
		token:   token,
		http: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// transportError preserves context/network error inspection without exposing
// URLs or arbitrary server-provided text in logs.
type transportError struct{ cause error }

func (e *transportError) Error() string { return "GitLab request failed" }
func (e *transportError) Unwrap() error { return e.cause }

func transientStatus(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// IsTransient reports transport failures and HTTP responses eligible for retry.
func IsTransient(err error) bool {
	var apiErr *HTTPError
	var transport *transportError
	return errors.As(err, &transport) || errors.As(err, &apiErr) && transientStatus(apiErr.StatusCode)
}

func retryDelay(header http.Header, attempt int) (time.Duration, bool) {
	delay := time.Duration(100*(1<<attempt)) * time.Millisecond
	value := header.Get("Retry-After")
	if value == "" {
		return delay, true
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds < 0 || seconds > 2 {
			return 0, false
		}
		return time.Duration(seconds) * time.Second, true
	}
	if at, err := http.ParseTime(value); err == nil {
		delay = time.Until(at)
		if delay < 0 {
			delay = 0
		}
		return delay, delay <= 2*time.Second
	}
	return delay, true
}

func waitRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values, input, output any) (http.Header, error) {
	return c.requestBounded(ctx, method, path, query, input, output, maxResponseBytes)
}

func (c *Client) requestBounded(ctx context.Context, method, path string, query url.Values, input, output any, limit int64) (http.Header, error) {
	var payload []byte
	if input != nil {
		var err error
		payload, err = json.Marshal(input)
		if err != nil {
			return nil, errors.New("cannot encode GitLab request")
		}
	}
	target := c.baseURL + path
	if len(query) != 0 {
		target += "?" + query.Encode()
	}
	attempts := 1
	if method == http.MethodGet {
		attempts = getAttempts
	}
	for attempt := 0; attempt < attempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
		if err != nil {
			return nil, errors.New("cannot construct GitLab request")
		}
		token := c.token
		if c.credential != nil {
			token, err = c.credential()
			if err != nil {
				return nil, err
			}
		}
		req.Header.Set("PRIVATE-TOKEN", token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "gomlin-gitlab-agent/0.1")
		if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		response, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if attempt+1 < attempts {
				if err := waitRetry(ctx, time.Duration(100*(1<<attempt))*time.Millisecond); err != nil {
					return nil, err
				}
				continue
			}
			return nil, &transportError{cause: err}
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, limit+1))
		response.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if response.StatusCode >= 400 && !transientStatus(response.StatusCode) {
				return response.Header, &HTTPError{StatusCode: response.StatusCode}
			}
			return nil, &transportError{cause: readErr}
		}
		if int64(len(body)) > limit {
			return nil, errors.New("GitLab response exceeds size limit")
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			apiErr := &HTTPError{StatusCode: response.StatusCode}
			if attempt+1 < attempts && transientStatus(response.StatusCode) {
				if delay, ok := retryDelay(response.Header, attempt); ok {
					if err := waitRetry(ctx, delay); err != nil {
						return nil, err
					}
					continue
				}
			}
			return response.Header, apiErr
		}
		if output != nil {
			if err := json.Unmarshal(body, output); err != nil {
				return response.Header, errors.New("GitLab response is not valid expected JSON")
			}
		}
		return response.Header, nil
	}
	return nil, errors.New("GitLab request exhausted its attempt limit")
}

func collection[T any](ctx context.Context, c *Client, path string, filters url.Values) ([]T, error) {
	query := make(url.Values, len(filters)+2)
	for key, values := range filters {
		query[key] = append([]string(nil), values...)
	}
	query.Set("per_page", "100")
	var all []T
	page := 1
	for count := 0; count < maxPages; count++ {
		query.Set("page", strconv.Itoa(page))
		var batch []T
		header, err := c.request(ctx, http.MethodGet, path, query, nil, &batch)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		next, err := nextPage(header, page, len(batch))
		if err != nil {
			return nil, err
		}
		if next == 0 {
			return all, nil
		}
		page = next
	}
	return nil, errors.New("GitLab collection exceeds 100 page limit")
}

func nextPage(header http.Header, current, items int) (int, error) {
	value, present := header[http.CanonicalHeaderKey("X-Next-Page")]
	raw := ""
	if present {
		if len(value) > 0 {
			raw = value[0]
		}
		if raw == "" {
			return 0, nil
		}
	} else {
		// Only consume the page number from Link. Never follow a supplied URL,
		// which might name another host or expose the token to a redirect.
		for _, link := range strings.Split(header.Get("Link"), ",") {
			parts := strings.Split(link, ";")
			isNext := false
			for _, part := range parts[1:] {
				if strings.TrimSpace(part) == `rel="next"` || strings.TrimSpace(part) == "rel=next" {
					isNext = true
				}
			}
			if !isNext {
				continue
			}
			u, err := url.Parse(strings.Trim(strings.TrimSpace(parts[0]), "<>"))
			if err != nil {
				return 0, errors.New("invalid GitLab pagination link")
			}
			raw = u.Query().Get("page")
			if raw == "" {
				return 0, errors.New("GitLab next-page link lacks a page number")
			}
			break
		}
		if raw == "" {
			if items < 100 {
				return 0, nil
			}
			return current + 1, nil
		}
	}
	next, err := strconv.Atoi(raw)
	if err != nil || next <= current || next > maxPages {
		return 0, errors.New("invalid or excessive GitLab next-page number")
	}
	return next, nil
}
