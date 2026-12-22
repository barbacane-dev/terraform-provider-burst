// Package client talks to the Burst API: JSON requests for the generic
// engine, and the generated typed client for the hand-written parts, both
// over one transport that authenticates and retries.
package client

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

	"github.com/barbacane-dev/terraform-provider-burst/internal/burstapi"
)

// Config is how to reach Burst.
type Config struct {
	URL        string // instance root, such as https://chat.example.com
	Credential string // an API key or a bearer token, sent as a bearer token
	UserAgent  string
	Timeout    time.Duration
	MaxRetries int           // retries of a request refused with 429 or 503
	MaxWait    time.Duration // longest wait before one retry
}

// Client is a configured connection to one Burst instance.
type Client struct {
	base string
	http *http.Client
	API  *burstapi.ClientWithResponses
}

// New returns a client for cfg.
func New(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("url: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return nil, fmt.Errorf("url %q: expected http(s)://host", cfg.URL)
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.MaxWait == 0 {
		cfg.MaxWait = time.Minute
	}
	base := strings.TrimRight(u.String(), "/")
	hc := &http.Client{
		Timeout: cfg.Timeout,
		Transport: &transport{
			base:       http.DefaultTransport,
			credential: cfg.Credential,
			userAgent:  cfg.UserAgent,
			maxRetries: cfg.MaxRetries,
			maxWait:    cfg.MaxWait,
		},
	}
	api, err := burstapi.NewClientWithResponses(base, burstapi.WithHTTPClient(hc))
	if err != nil {
		return nil, err
	}
	return &Client{base: base, http: hc, API: api}, nil
}

// Error is a response outside 2xx, with the problem details Burst sent.
type Error struct {
	Method string
	Path   string
	Status int
	Title  string
	Detail string
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Status, http.StatusText(e.Status))
	if e.Detail != "" {
		return msg + ": " + e.Detail
	}
	if e.Title != "" && e.Title != http.StatusText(e.Status) {
		return msg + ": " + e.Title
	}
	return msg
}

// IsNotFound reports whether err is a 404 from Burst.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// Do sends a JSON request and decodes a JSON object response. body is
// encoded when not nil. A response without content returns nil.
func (c *Client) Do(ctx context.Context, method, path string, body any) (map[string]any, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return Decode(method, path, resp)
}

// Decode turns a response into a JSON object, or an *Error outside 2xx.
func Decode(method, path string, resp *http.Response) (map[string]any, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if err := Check(method, path, resp.StatusCode, raw); err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("%s %s: response is not a JSON object: %w", method, path, err)
	}
	return out, nil
}

// Check returns an *Error for a status outside 2xx, with the problem
// details raw holds, and nil otherwise.
func Check(method, path string, status int, raw []byte) error {
	if status >= 200 && status <= 299 {
		return nil
	}
	e := &Error{Method: method, Path: path, Status: status}
	var problem struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(raw, &problem) == nil {
		e.Title, e.Detail = problem.Title, problem.Detail
	}
	return e
}

// ExpandPath fills the {name} parameters of an API path, escaping each value.
func ExpandPath(path string, params map[string]string) (string, error) {
	var b strings.Builder
	for {
		i := strings.IndexByte(path, '{')
		if i < 0 {
			b.WriteString(path)
			return b.String(), nil
		}
		j := strings.IndexByte(path[i:], '}')
		if j < 0 {
			return "", fmt.Errorf("unterminated parameter in %q", path)
		}
		name := path[i+1 : i+j]
		v, ok := params[name]
		if !ok || v == "" {
			return "", fmt.Errorf("no value for path parameter %q", name)
		}
		b.WriteString(path[:i])
		b.WriteString(url.PathEscape(v))
		path = path[i+j+1:]
	}
}

// transport authenticates every request and retries one Burst refused with
// 429 or 503, after the delay its Retry-After header asks for.
type transport struct {
	base       http.RoundTripper
	credential string
	userAgent  string
	maxRetries int
	maxWait    time.Duration
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		r := req.Clone(req.Context())
		if attempt > 0 && req.Body != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			r.Body = body
		}
		if t.credential != "" {
			r.Header.Set("Authorization", "Bearer "+t.credential)
		}
		if t.userAgent != "" {
			r.Header.Set("User-Agent", t.userAgent)
		}
		resp, err := t.base.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable
		replayable := req.Body == nil || req.GetBody != nil
		if !retryable || !replayable || attempt >= t.maxRetries {
			return resp, nil
		}
		wait := retryAfter(resp.Header.Get("Retry-After"), attempt, t.maxWait)
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		_ = resp.Body.Close()
		select {
		case <-time.After(wait):
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
}

// retryAfter reads a Retry-After value in seconds or as an HTTP date, and
// otherwise backs off exponentially from one second. The result is at most
// limit.
func retryAfter(header string, attempt int, limit time.Duration) time.Duration {
	wait := time.Second << attempt
	if s, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && s >= 0 {
		wait = time.Duration(s) * time.Second
	} else if t, err := http.ParseTime(header); err == nil {
		wait = time.Until(t)
	}
	if wait < 0 {
		wait = 0
	}
	if wait > limit {
		wait = limit
	}
	return wait
}
