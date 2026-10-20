// Package dss is a client for the Dataiku DSS public API.
//
// Authentication is HTTP Basic with the API key as the username and an empty
// password, which is the documented scheme for DSS 12.
//
// Two deliberate choices worth knowing about:
//
// DSS documents neither rate limits nor pagination, and its list endpoints
// return complete arrays. Since building a project mirror means one request per
// recipe, this client imposes its own concurrency ceiling rather than trusting
// an undocumented absence of limits.
//
// Some endpoints this tool needs (the flow graph, flow zones, project settings)
// are called by Dataiku's own supported Python client but are absent from the
// published REST reference, so they carry no stability contract. They are
// marked as such at each call site; treat a shape change there as expected
// across DSS upgrades rather than as a bug.
package dss

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"dku/internal/config"
)

// DefaultConcurrency caps in-flight requests to one instance. Eight is high
// enough to make mirroring a large project quick and low enough not to look
// like an attack to an instance that is also serving its web UI.
const DefaultConcurrency = 8

// Client talks to one DSS instance.
type Client struct {
	instance config.Instance
	apiKey   string
	base     string // instance URL plus /public/api, no trailing slash
	http     *http.Client

	// sem is the concurrency limiter. A buffered channel is enough here and
	// avoids pulling in a dependency for a semaphore.
	sem chan struct{}

	// bg is the part of sem that background reads may hold. It is smaller than
	// sem, and that difference is what keeps a click answering in one round
	// trip while the inspector's prefetch reads a thousand datasets: without
	// it, the click queues behind every one of them. See Background.
	bg chan struct{}

	// listings is the shared dataset listing of each project; see listing.go.
	listings listings

	// recipes is what column trails have read of recipes; see recipememo.go.
	recipes recipeMemo

	// MaxRetries is how many times a request is retried after a transport
	// error or a 5xx. Only idempotent verbs are retried; see shouldRetry.
	MaxRetries int

	// direct says which connection's queries go straight to their database
	// rather than through DSS's query API; see SetDirect.
	direct func(QueryTarget) DirectRunner
}

// Option customises a Client.
type Option func(*Client)

// WithHTTPClient replaces the underlying HTTP client, which is how tests point
// the client at a local server.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) { c.http = h }
}

// WithConcurrency sets the in-flight request ceiling.
func WithConcurrency(n int) Option {
	return func(c *Client) {
		if n < 1 {
			n = 1
		}
		c.sem = make(chan struct{}, n)
		c.bg = make(chan struct{}, backgroundShare(n))
	}
}

// backgroundShare is how many of n slots background reads may hold: all but
// two, so that there is always room for what someone is waiting on, and at
// least one, so that a client limited to a single request still reads.
func backgroundShare(n int) int {
	return max(1, n-2)
}

type backgroundKey struct{}

// Background marks a context as serving a read nobody is waiting on yet — a
// prefetch, an index being filled. Its requests share a smaller ceiling than
// the client's, so that they never hold every slot and a request made for a
// click is served next instead of after all of them.
func Background(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

func isBackground(ctx context.Context) bool {
	bg, _ := ctx.Value(backgroundKey{}).(bool)
	return bg
}

// WithTimeout sets the per-request timeout.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) { c.http.Timeout = d }
}

// New builds a client for an instance, resolving its API key from the
// environment or the config file.
func New(inst config.Instance, opts ...Option) (*Client, error) {
	key, _, err := inst.ResolvedAPIKey()
	if err != nil {
		return nil, err
	}
	return NewWithKey(inst, key, opts...)
}

// NewWithKey builds a client with an already-resolved API key, for callers that
// hold a secret store and have applied their own precedence rules.
func NewWithKey(inst config.Instance, apiKey string, opts ...Option) (*Client, error) {
	key := apiKey
	if key == "" {
		return nil, fmt.Errorf("instance %q: empty API key", inst.Name)
	}
	if inst.URL == "" {
		return nil, fmt.Errorf("instance %q has no URL", inst.Name)
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	if inst.InsecureSkipVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	// DSS keeps connections alive well; raising the per-host cap keeps the
	// concurrency ceiling from being throttled by the transport instead.
	transport.MaxIdleConnsPerHost = DefaultConcurrency * 2

	c := &Client{
		instance:   inst,
		apiKey:     key,
		base:       strings.TrimSuffix(inst.URL, "/") + "/public/api",
		http:       &http.Client{Timeout: 60 * time.Second, Transport: transport},
		sem:        make(chan struct{}, DefaultConcurrency),
		bg:         make(chan struct{}, backgroundShare(DefaultConcurrency)),
		MaxRetries: 3,
	}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// Instance returns the instance this client is bound to.
func (c *Client) Instance() config.Instance { return c.instance }

// APIError is a non-2xx response from DSS.
type APIError struct {
	Status int
	Method string
	Path   string

	// Message is DSS's own error message when the body parsed as its error
	// envelope, otherwise the truncated raw body.
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("dss: %s %s: %d %s", e.Method, e.Path, e.Status, e.Message)
}

// NotFound reports whether the error is a 404, which callers use to tell "this
// project has no such object" from "the request failed".
func (e *APIError) NotFound() bool { return e.Status == http.StatusNotFound }

// IsNotFound reports whether err is a 404 from DSS.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.NotFound()
}

// Forbidden reports whether the error is a 401 or 403. Distinguishing this
// matters for the sandbox workflow: a 403 on duplicate means the user lacks
// project ADMIN, which is a permission to request rather than a bug to fix.
func (e *APIError) Forbidden() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// IsForbidden reports whether err is an authorization failure from DSS.
func IsForbidden(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Forbidden()
}

// get performs a GET and decodes the JSON body into out.
func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.do(ctx, http.MethodGet, path, query, nil, out)
}

// post performs a POST with an optional JSON body.
func (c *Client) post(ctx context.Context, path string, query url.Values, body, out any) error {
	return c.do(ctx, http.MethodPost, path, query, body, out)
}

// put performs a PUT with a JSON body.
func (c *Client) put(ctx context.Context, path string, query url.Values, body, out any) error {
	return c.do(ctx, http.MethodPut, path, query, body, out)
}

// del performs a DELETE. It carries no body: DSS takes what is to be deleted in
// the path and its options in the query string.
func (c *Client) del(ctx context.Context, path string, query url.Values) error {
	return c.do(ctx, http.MethodDelete, path, query, nil, nil)
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	var encoded []byte
	if body != nil {
		var err error
		encoded, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("dss: encoding body for %s %s: %w", method, path, err)
		}
	}

	// Acquire a slot for the whole retry sequence rather than per attempt, so
	// that retries cannot push past the concurrency ceiling. A background read
	// takes its own lane's slot first: the waiters on sem are then at most that
	// lane's width, so a foreground request never queues behind a prefetch.
	if isBackground(ctx) {
		select {
		case c.bg <- struct{}{}:
			defer func() { <-c.bg }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}

	// A write forgets the listing of its project on both sides: before, so
	// that no reader starting meanwhile is handed the old one as current, and
	// after, so that a read that started meanwhile — and may have been
	// answered before the write landed — is not kept either.
	c.forgetListing(method, path)
	defer c.forgetListing(method, path)

	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	var lastErr error
	for attempt := 0; attempt <= c.MaxRetries; attempt++ {
		if attempt > 0 {
			delay := backoff(attempt)
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		var reader io.Reader
		if encoded != nil {
			reader = bytes.NewReader(encoded)
		}
		req, err := http.NewRequestWithContext(ctx, method, target, reader)
		if err != nil {
			return fmt.Errorf("dss: building request %s %s: %w", method, path, err)
		}
		// API key as username, empty password.
		req.SetBasicAuth(c.apiKey, "")
		req.Header.Set("Accept", "application/json")
		if encoded != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("dss: %s %s: %w", method, path, err)
			if isRetryableTransport(err) && idempotent(method) {
				continue
			}
			return lastErr
		}

		// Cap the body read: a misconfigured URL can land on something that
		// streams indefinitely, and an unbounded read would exhaust memory
		// rather than fail.
		const maxBody = 256 << 20
		payload, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("dss: reading %s %s: %w", method, path, readErr)
			if idempotent(method) {
				continue
			}
			return lastErr
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if out == nil || len(payload) == 0 {
				return nil
			}
			// A few endpoints answer in plain text — a job's log — and are
			// asked for as bytes rather than decoded.
			if raw, ok := out.(*[]byte); ok {
				*raw = payload
				return nil
			}
			if err := json.Unmarshal(payload, out); err != nil {
				return fmt.Errorf("dss: decoding %s %s: %w", method, path, err)
			}
			return nil
		}

		apiErr := &APIError{
			Status:  resp.StatusCode,
			Method:  method,
			Path:    path,
			Message: errorMessage(payload),
		}
		lastErr = apiErr
		if shouldRetry(resp.StatusCode) && idempotent(method) {
			continue
		}
		return apiErr
	}
	return lastErr
}

// backoff grows exponentially with a ceiling, keeping a retry storm from
// hammering an instance that is already struggling.
func backoff(attempt int) time.Duration {
	d := time.Duration(math.Pow(2, float64(attempt-1))) * 250 * time.Millisecond
	if d > 4*time.Second {
		d = 4 * time.Second
	}
	return d
}

// idempotent reports whether a verb is safe to retry. POST is excluded: DSS
// uses it for actions such as commit and duplicate, where a retry after an
// ambiguous failure could apply the action twice.
func idempotent(method string) bool {
	return method == http.MethodGet || method == http.MethodPut || method == http.MethodHead
}

func shouldRetry(status int) bool {
	// 429 is not documented for DSS but costs nothing to honour if a reverse
	// proxy in front of it starts sending them.
	return status == http.StatusTooManyRequests || (status >= 500 && status <= 599)
}

func isRetryableTransport(err error) bool {
	// Context cancellation is the caller's decision, never something to retry.
	return !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

// errorMessage pulls DSS's error text out of a failure body, falling back to a
// truncated copy of whatever came back — an HTML error page from a proxy in
// front of DSS is a common and confusing case, and showing its first line is
// more useful than reporting an empty message.
func errorMessage(payload []byte) string {
	if len(payload) == 0 {
		return "(empty response)"
	}
	var envelope struct {
		Message   string `json:"message"`
		ErrorType string `json:"errorType"`
		Detail    string `json:"detailedMessage"`
	}
	if err := json.Unmarshal(payload, &envelope); err == nil {
		switch {
		case envelope.Message != "":
			return envelope.Message
		case envelope.Detail != "":
			return envelope.Detail
		case envelope.ErrorType != "":
			return envelope.ErrorType
		}
	}
	text := strings.TrimSpace(string(payload))
	if i := strings.IndexAny(text, "\r\n"); i > 0 {
		text = text[:i]
	}
	const limit = 300
	if len(text) > limit {
		text = text[:limit] + "…"
	}
	return text
}

// escape encodes one path segment. Project keys and object names are
// constrained by DSS, but recipe and dataset names have carried characters that
// need escaping, and building paths by concatenation invites subtle breakage.
func escape(segment string) string { return url.PathEscape(segment) }
