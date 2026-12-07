package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/prom"
)

// fakeProm evaluates a deterministic function of time for two series; one
// series stops existing halfway through.
type fakeProm struct {
	calls  []time.Time
	shift  float64
	stopAt int64
}

func value(t int64, shift float64) float64 { return math.Sin(float64(t)/1e6) + shift }

func (f *fakeProm) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, []string, error) {
	f.calls = append(f.calls, start)
	var a, b prom.Series
	a.Labels = prom.Labels{"node": "a"}
	b.Labels = prom.Labels{"node": "b"}
	for t := start.UnixMilli(); t <= end.UnixMilli(); t += step.Milliseconds() {
		a.Points = append(a.Points, prom.Point{T: t, V: value(t, f.shift)})
		if f.stopAt == 0 || t < f.stopAt {
			b.Points = append(b.Points, prom.Point{T: t, V: value(t, 1)})
		}
	}
	out := []prom.Series{a}
	if len(b.Points) > 0 {
		out = append(out, b)
	}
	return out, nil, nil
}

func (f *fakeProm) Query(context.Context, string, time.Time) ([]prom.Series, []string, error) {
	return nil, nil, nil
}

type canceledInstantProm struct {
	fakeProm
	started chan struct{}
	calls   int
}

func (q *canceledInstantProm) Query(ctx context.Context, _ string, at time.Time) ([]prom.Series, []string, error) {
	q.calls++
	if q.calls == 1 {
		close(q.started)
		<-ctx.Done()
		return nil, nil, fmt.Errorf("prometheus is unreachable: %w", ctx.Err())
	}
	return []prom.Series{{Labels: prom.Labels{"name": "Kitchen"}, Points: []prom.Point{{T: at.UnixMilli(), V: 1}}}}, nil, nil
}

func TestCanceledInstantDoesNotPoisonSharedLookup(t *testing.T) {
	e := New(Limits{})
	q := &canceledInstantProm{started: make(chan struct{})}
	at := time.Unix(1_700_000_000, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, _, err := e.Instant(ctx, "p", q, "device_info", at, time.Minute)
		first <- err
	}()
	<-q.started
	// Another panel requests the same enrichment while the first is running.
	type result struct {
		series []prom.Series
		err    error
	}
	second := make(chan result, 1)
	go func() {
		series, _, err := e.Instant(context.Background(), "p", q, "device_info", at, time.Minute)
		second <- result{series, err}
	}()
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first request: %v", err)
	}
	r := <-second
	if r.err != nil || len(r.series) != 1 {
		t.Fatalf("healthy panel inherited canceled query: %+v", r)
	}
	if _, _, err := e.Instant(context.Background(), "p", q, "device_info", at, time.Minute); err != nil {
		t.Fatal(err)
	}
	if q.calls != 2 {
		t.Fatalf("successful retry should be cached, got %d upstream calls", q.calls)
	}
}

func TestInstantCachesEmptySuccess(t *testing.T) {
	e := New(Limits{})
	for i := 0; i < 2; i++ {
		if _, _, err := e.Instant(context.Background(), "p", &fakeProm{}, "empty", time.Unix(100, 0), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	full, _, hits, _ := e.Stats.Snapshot()
	if full != 1 || hits != 1 {
		t.Fatalf("empty result not cached: full=%d hits=%d", full, hits)
	}
}

func TestIncrementalEqualsFull(t *testing.T) {
	step, span, window := 15*time.Second, time.Hour, 2*time.Minute
	now := time.Unix(1_700_000_000, 0)
	q := &fakeProm{}
	e := New(Limits{})
	e.Now = func() time.Time { return now }
	if _, _, err := e.Range(context.Background(), "p", q, "x", span, step, window, now); err != nil {
		t.Fatal(err)
	}
	// Five minutes later the cache refreshes incrementally.
	now = now.Add(5 * time.Minute)
	q.stopAt = now.Add(-3 * time.Minute).UnixMilli()
	got, _, err := e.Range(context.Background(), "p", q, "x", span, step, window, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.calls) != 2 {
		t.Fatalf("expected one full and one incremental query, got %d", len(q.calls))
	}
	overlap := now.Sub(q.calls[1])
	if overlap > 5*time.Minute+window+3*step || overlap < 5*time.Minute {
		t.Fatalf("incremental query should cover the new window plus overlap, covered %s", overlap)
	}
	full, _, _ := (&fakeProm{stopAt: q.stopAt}).QueryRange(context.Background(), "x", Align(Align(now, step).Add(-span), step), Align(now, step), step)
	if len(got) != len(full) {
		t.Fatalf("series count %d != %d", len(got), len(full))
	}
	for i := range full {
		if !reflect.DeepEqual(got[i].Points, full[i].Points) {
			t.Fatalf("series %v differs after splice: %d vs %d points", full[i].Labels, len(got[i].Points), len(full[i].Points))
		}
	}
	// Within the same step the cache answers without a query.
	if _, _, err := e.Range(context.Background(), "p", q, "x", span, step, window, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(q.calls) != 2 {
		t.Fatalf("expected a cache hit, got %d calls", len(q.calls))
	}
}

func TestLateSamplesAreCorrected(t *testing.T) {
	step, span, window := 15*time.Second, 30*time.Minute, time.Minute
	now := time.Unix(1_700_000_000, 0)
	q := &fakeProm{}
	e := New(Limits{})
	e.Now = func() time.Time { return now }
	_, _, _ = e.Range(context.Background(), "p", q, "x", span, step, window, now)
	// Prometheus now reports different recent values (a late scrape).
	q.shift = 10
	now = now.Add(step)
	got, _, _ := e.Range(context.Background(), "p", q, "x", span, step, window, now)
	last := got[0].Points[len(got[0].Points)-1]
	if last.V < 5 {
		t.Fatalf("recent points must be replaced by the fresh evaluation")
	}
	first := got[0].Points[0]
	if first.V > 5 {
		t.Fatalf("points before the overlap must be kept from the cache")
	}
}

func TestLimits(t *testing.T) {
	e := New(Limits{MaxSeries: 1})
	_, _, err := e.Range(context.Background(), "p", &fakeProm{}, "x", time.Hour, time.Minute, time.Minute, time.Now())
	if _, ok := err.(*LimitError); !ok {
		t.Fatalf("expected limit error, got %v", err)
	}
	e = New(Limits{MaxPoints: 10})
	_, _, err = e.Range(context.Background(), "p", &fakeProm{}, "x", time.Hour, time.Minute, time.Minute, time.Now())
	if _, ok := err.(*LimitError); !ok {
		t.Fatalf("expected point limit error, got %v", err)
	}
}

// chunkyProm refuses ranges longer than maxSpan like Prometheus does when
// a query exceeds query.max-samples.
type chunkyProm struct {
	fakeProm
	maxSpan time.Duration
	ranges  int
}

func (c *chunkyProm) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, []string, error) {
	c.ranges++
	if end.Sub(start) > c.maxSpan {
		return nil, nil, &prom.Error{ErrorType: "execution", Message: "query processing would load too many samples into memory in query execution"}
	}
	return c.fakeProm.QueryRange(ctx, expr, start, end, step)
}

func TestTooManySamplesSplitsRange(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	step, span := 15*time.Second, time.Hour
	c := &chunkyProm{maxSpan: 20 * time.Minute}
	e := New(Limits{})
	e.Now = func() time.Time { return now }
	got, _, err := e.Range(context.Background(), "p", c, "x", span, step, time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	full, _, _ := (&fakeProm{}).QueryRange(context.Background(), "x", Align(Align(now, step).Add(-span), step), Align(now, step), step)
	for i := range full {
		if !reflect.DeepEqual(got[i].Points, full[i].Points) {
			t.Fatalf("chunked result differs: %d vs %d points", len(got[i].Points), len(full[i].Points))
		}
	}
	c = &chunkyProm{maxSpan: time.Minute}
	_, _, err = New(Limits{}).Range(context.Background(), "p", c, "y", span, step, time.Minute, now)
	if _, ok := err.(*LimitError); !ok {
		t.Fatalf("expected a limit error when chunks still fail, got %v", err)
	}
}
