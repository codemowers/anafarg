// Package prom is a small Prometheus HTTP API client. It decodes float
// samples and classic histograms; native histogram samples are reported as
// unsupported rather than silently dropped.
package prom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/promql/parser"
	"sigs.k8s.io/yaml"
)

// Labels is one series identity.
type Labels map[string]string

// Key is a stable identity string.
func (l Labels) Key() string {
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(strconv.Quote(l[k]))
		b.WriteByte(',')
	}
	return b.String()
}

func (l Labels) Clone() Labels {
	out := make(Labels, len(l))
	for k, v := range l {
		out[k] = v
	}
	return out
}

// Point is one sample: T in milliseconds since the epoch.
type Point struct {
	T int64   `json:"t"`
	V float64 `json:"v"`
}

type Series struct {
	Labels     Labels      `json:"labels"`
	Points     []Point     `json:"points"`
	Histograms []HistPoint `json:"histograms,omitempty"`
}

// Clone transfers ownership out of caches, including nested histogram buckets.
func (s Series) Clone() Series {
	s.Labels = s.Labels.Clone()
	s.Points = append([]Point(nil), s.Points...)
	s.Histograms = append([]HistPoint(nil), s.Histograms...)
	for i := range s.Histograms {
		s.Histograms[i].Buckets = append([]Bucket(nil), s.Histograms[i].Buckets...)
	}
	return s
}

// Bucket is one native histogram bucket. Boundary follows the Prometheus
// API: 0 open left, 1 open right, 2 open both, 3 closed both.
type Bucket struct {
	Boundary int     `json:"boundary"`
	Lower    float64 `json:"lower"`
	Upper    float64 `json:"upper"`
	Count    float64 `json:"count"`
}

// HistPoint is one native histogram sample; T is milliseconds.
type HistPoint struct {
	T       int64    `json:"t"`
	Count   float64  `json:"count"`
	Sum     float64  `json:"sum"`
	Buckets []Bucket `json:"buckets"`
}

// Error is a Prometheus API failure.
type Error struct {
	Status    int
	ErrorType string
	Message   string
}

func (e *Error) Error() string {
	if e.ErrorType != "" {
		return fmt.Sprintf("prometheus %s: %s", e.ErrorType, e.Message)
	}
	return fmt.Sprintf("prometheus returned HTTP %d: %s", e.Status, e.Message)
}

type Client struct {
	Params url.Values
	Base   *url.URL
	HTTP   *http.Client
	// Header adds request headers, e.g. a bearer token.
	Header http.Header
}

func New(base string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid Prometheus URL %q", base)
	}
	return &Client{Base: u, HTTP: &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("prometheus redirects are not followed")
		},
	}}, nil
}

type envelope struct {
	Status    string          `json:"status"`
	Data      json.RawMessage `json:"data"`
	ErrorType string          `json:"errorType"`
	Error     string          `json:"error"`
	Warnings  []string        `json:"warnings"`
}

func (c *Client) get(ctx context.Context, path string, params url.Values, into any) ([]string, error) {
	if params == nil {
		params = url.Values{}
	}
	for key, values := range c.Params {
		if !params.Has(key) {
			params[key] = values
		}
	}
	u := *c.Base
	u.Path = strings.TrimRight(u.Path, "/") + path
	var req *http.Request
	var err error
	// Label-values and several metadata routes are GET-only, including in
	// Thanos. Only use form POST on endpoints that explicitly support it.
	postable := path == "/api/v1/query" || path == "/api/v1/query_range" || path == "/api/v1/series" || path == "/api/v1/labels"
	if postable && len(params.Encode()) > 2000 {
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(params.Encode()))
		if req != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	} else {
		u.RawQuery = params.Encode()
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	}
	if err != nil {
		return nil, err
	}
	for k, vs := range c.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("prometheus is unreachable: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return nil, err
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, &Error{Status: resp.StatusCode, Message: msg}
	}
	if env.Status != "success" {
		return nil, &Error{Status: resp.StatusCode, ErrorType: env.ErrorType, Message: env.Error}
	}
	if into != nil {
		if err := json.Unmarshal(env.Data, into); err != nil {
			return nil, fmt.Errorf("decode prometheus %s: %w", path, err)
		}
	}
	return env.Warnings, nil
}

type rawSeries struct {
	Metric     Labels          `json:"metric"`
	Value      []any           `json:"value"`
	Values     [][]any         `json:"values"`
	Histogram  json.RawMessage `json:"histogram"`
	Histograms json.RawMessage `json:"histograms"`
}

type rawResult struct {
	ResultType string          `json:"resultType"`
	Result     json.RawMessage `json:"result"`
}

func decodePoint(v []any) (Point, error) {
	if len(v) != 2 {
		return Point{}, fmt.Errorf("malformed sample")
	}
	ts, ok := v[0].(float64)
	if !ok {
		return Point{}, fmt.Errorf("malformed sample time")
	}
	s, ok := v[1].(string)
	if !ok {
		return Point{}, fmt.Errorf("malformed sample value")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return Point{}, err
	}
	return Point{T: int64(math.Round(ts * 1000)), V: f}, nil
}

// decodeHist parses [ts, {"count","sum","buckets":[[rule,lo,hi,n],...]}].
func decodeHist(raw json.RawMessage) (HistPoint, error) {
	var pair []json.RawMessage
	if err := json.Unmarshal(raw, &pair); err != nil || len(pair) != 2 {
		return HistPoint{}, fmt.Errorf("malformed histogram sample")
	}
	var ts float64
	if err := json.Unmarshal(pair[0], &ts); err != nil {
		return HistPoint{}, fmt.Errorf("malformed histogram time")
	}
	var body struct {
		Count   string  `json:"count"`
		Sum     string  `json:"sum"`
		Buckets [][]any `json:"buckets"`
	}
	if err := json.Unmarshal(pair[1], &body); err != nil {
		return HistPoint{}, fmt.Errorf("malformed histogram: %w", err)
	}
	h := HistPoint{T: int64(math.Round(ts * 1000))}
	h.Count, _ = strconv.ParseFloat(body.Count, 64)
	h.Sum, _ = strconv.ParseFloat(body.Sum, 64)
	for _, b := range body.Buckets {
		if len(b) != 4 {
			return HistPoint{}, fmt.Errorf("malformed histogram bucket")
		}
		rule, _ := b[0].(float64)
		var vals [3]float64
		for i := 0; i < 3; i++ {
			str, _ := b[i+1].(string)
			v, err := strconv.ParseFloat(str, 64)
			if err != nil {
				return HistPoint{}, fmt.Errorf("malformed histogram bucket value")
			}
			vals[i] = v
		}
		h.Buckets = append(h.Buckets, Bucket{Boundary: int(rule), Lower: vals[0], Upper: vals[1], Count: vals[2]})
	}
	return h, nil
}

func decodeResult(r rawResult) ([]Series, error) {
	switch r.ResultType {
	case "matrix", "vector":
	case "scalar":
		var v []any
		if err := json.Unmarshal(r.Result, &v); err != nil {
			return nil, err
		}
		p, err := decodePoint(v)
		if err != nil {
			return nil, err
		}
		return []Series{{Labels: Labels{}, Points: []Point{p}}}, nil
	default:
		return nil, fmt.Errorf("unsupported result type %q", r.ResultType)
	}
	var raw []rawSeries
	if err := json.Unmarshal(r.Result, &raw); err != nil {
		return nil, err
	}
	out := make([]Series, 0, len(raw))
	for _, s := range raw {
		series := Series{Labels: s.Metric}
		if len(s.Histogram) > 0 {
			h, err := decodeHist(s.Histogram)
			if err != nil {
				return nil, err
			}
			series.Histograms = []HistPoint{h}
		}
		if len(s.Histograms) > 0 {
			var raw []json.RawMessage
			if err := json.Unmarshal(s.Histograms, &raw); err != nil {
				return nil, err
			}
			for _, r := range raw {
				h, err := decodeHist(r)
				if err != nil {
					return nil, err
				}
				series.Histograms = append(series.Histograms, h)
			}
		}
		if series.Labels == nil {
			series.Labels = Labels{}
		}
		if s.Value != nil {
			p, err := decodePoint(s.Value)
			if err != nil {
				return nil, err
			}
			series.Points = []Point{p}
		}
		for _, v := range s.Values {
			p, err := decodePoint(v)
			if err != nil {
				return nil, err
			}
			series.Points = append(series.Points, p)
		}
		out = append(out, series)
	}
	return out, nil
}

func formatTime(t time.Time) string {
	return strconv.FormatFloat(float64(t.UnixMilli())/1000, 'f', 3, 64)
}

// Query evaluates an instant query.
func (c *Client) Query(ctx context.Context, expr string, at time.Time) ([]Series, []string, error) {
	var r rawResult
	warnings, err := c.get(ctx, "/api/v1/query", url.Values{"query": {expr}, "time": {formatTime(at)}}, &r)
	if err != nil {
		return nil, warnings, err
	}
	s, err := decodeResult(r)
	return s, warnings, err
}

// QueryRange evaluates a range query.
func (c *Client) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]Series, []string, error) {
	var r rawResult
	warnings, err := c.get(ctx, "/api/v1/query_range", url.Values{
		"query": {expr},
		"start": {formatTime(start)},
		"end":   {formatTime(end)},
		"step":  {strconv.FormatFloat(step.Seconds(), 'f', -1, 64)},
	}, &r)
	if err != nil {
		return nil, warnings, err
	}
	s, err := decodeResult(r)
	return s, warnings, err
}

// Metadata is per-metric type, help and unit.
type Metadata struct {
	Type string `json:"type"`
	Help string `json:"help"`
	Unit string `json:"unit"`
}

func (c *Client) Metadata(ctx context.Context) (map[string][]Metadata, error) {
	var out map[string][]Metadata
	_, err := c.get(ctx, "/api/v1/metadata", url.Values{}, &out)
	return out, err
}

// TargetMetadata resolves a name in one exact scrape job. The global metadata
// endpoint merges exporters, which can use the same name with different types.
func (c *Client) TargetMetadata(ctx context.Context, job, metric string) ([]Metadata, error) {
	var rows []Metadata
	_, err := c.get(ctx, "/api/v1/targets/metadata", url.Values{"match_target": {"{job=" + strconv.Quote(job) + "}"}, "metric": {metric}}, &rows)
	seen := map[Metadata]bool{}
	var out []Metadata
	for _, row := range rows {
		if !seen[row] {
			out = append(out, row)
			seen[row] = true
		}
	}
	return out, err
}

// Target is one active scrape target.
type Target struct {
	DiscoveredLabels map[string]string `json:"discoveredLabels"`
	Labels           map[string]string `json:"labels"`
	ScrapePool       string            `json:"scrapePool"`
	ScrapeURL        string            `json:"scrapeUrl"`
	Health           string            `json:"health"`
	ScrapeInterval   string            `json:"scrapeInterval"`
	LastError        string            `json:"lastError"`
}

func (c *Client) Targets(ctx context.Context) ([]Target, error) {
	var out struct {
		Active []Target `json:"activeTargets"`
	}
	_, err := c.get(ctx, "/api/v1/targets", url.Values{"state": {"active"}}, &out)
	return out.Active, err
}

// LabelValues lists values of one label among series matching selectors.
func (c *Client) LabelValues(ctx context.Context, label string, selectors []string, start, end time.Time) ([]string, error) {
	selectors, err := selectorUnion(selectors)
	if err != nil {
		return nil, err
	}
	var out []string
	warnings, err := c.get(ctx, "/api/v1/label/"+url.PathEscape(label)+"/values", url.Values{
		"match[]": selectors,
		"start":   {formatTime(start)},
		"end":     {formatTime(end)},
	}, &out)
	if err == nil && len(warnings) > 0 {
		err = fmt.Errorf("incomplete label discovery: %s", strings.Join(warnings, "; "))
	}
	return out, err
}

// ExternalLabels reads the global external labels from the running config.
func (c *Client) ExternalLabels(ctx context.Context) (map[string]string, error) {
	var out struct {
		YAML string `json:"yaml"`
	}
	if _, err := c.get(ctx, "/api/v1/status/config", url.Values{}, &out); err != nil {
		return nil, err
	}
	var cfg struct {
		Global struct {
			ExternalLabels map[string]string `json:"external_labels"`
		} `json:"global"`
	}
	if err := yaml.Unmarshal([]byte(out.YAML), &cfg); err != nil {
		return nil, fmt.Errorf("decode prometheus config: %w", err)
	}
	if cfg.Global.ExternalLabels == nil {
		cfg.Global.ExternalLabels = map[string]string{}
	}
	return cfg.Global.ExternalLabels, nil
}

// Ready checks the readiness endpoint.
func (c *Client) Ready(ctx context.Context) error {
	u := *c.Base
	u.Path = strings.TrimRight(u.Path, "/") + "/-/ready"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("prometheus not ready: HTTP %d", resp.StatusCode)
	}
	return nil
}

// LabelNames lists label names among series matching selectors.
func (c *Client) LabelNames(ctx context.Context, selectors []string, start, end time.Time) ([]string, error) {
	selectors, err := selectorUnion(selectors)
	if err != nil {
		return nil, err
	}
	var out []string
	warnings, err := c.get(ctx, "/api/v1/labels", url.Values{
		"match[]": selectors,
		"start":   {formatTime(start)},
		"end":     {formatTime(end)},
	}, &out)
	if err == nil && len(warnings) > 0 {
		err = fmt.Errorf("incomplete label discovery: %s", strings.Join(warnings, "; "))
	}
	return out, err
}

// Prometheus label APIs take repeated match[] selectors, not PromQL unions.
// Only selector/parenthesis/or expressions are equivalent to this flattening.
func selectorUnion(expressions []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	var add func(parser.Expr) error
	add = func(expr parser.Expr) error {
		switch e := expr.(type) {
		case *parser.VectorSelector:
			selector := e.String()
			if !seen[selector] {
				out = append(out, selector)
				seen[selector] = true
			}
		case *parser.ParenExpr:
			return add(e.Expr)
		case *parser.BinaryExpr:
			if e.Op != parser.LOR || e.VectorMatching != nil && (e.VectorMatching.On || len(e.VectorMatching.MatchingLabels) > 0) {
				return fmt.Errorf("label discovery requires a selector union")
			}
			if err := add(e.LHS); err != nil {
				return err
			}
			return add(e.RHS)
		default:
			return fmt.Errorf("label discovery requires selectors")
		}
		return nil
	}
	for _, expression := range expressions {
		expr, err := parser.NewParser(parser.Options{}).ParseExpr(expression)
		if err != nil {
			return nil, err
		}
		if err := add(expr); err != nil {
			return nil, err
		}
	}
	return out, nil
}
