// Package engine evaluates compiled queries with a shared, incremental cache.
//
// Range queries are aligned to their step, so earlier evaluations stay
// identical and a refresh only queries the recent window: the last cached
// evaluation minus an overlap of the rate window plus two steps, which lets
// late scrapes correct recent points. The fresh window is spliced into the
// cached series. Periodic full evaluations bound any drift.
//
// The cache key is the exact expression, which already contains the viewer's
// tenant scope, so only viewers with the same scope share entries. Callers
// authorize before every call; cached data is never evidence of a grant.
package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/codemowers/anafarg/internal/prom"
)

// Limits bound one evaluation.
type Limits struct {
	MaxSeries int
	MaxPoints int
}

// LimitError reports an evaluation beyond the configured limits.
type LimitError struct{ Msg string }

func (e *LimitError) Error() string { return e.Msg }

type Engine struct {
	Limits    Limits
	FullEvery time.Duration
	Now       func() time.Time
	mu        sync.Mutex
	entries   map[string]*entry
	instants  map[string]*instant
	Stats     Stats
}

// Stats count upstream work, for metrics and tests.
type Stats struct {
	mu                      sync.Mutex
	Full, Incremental, Hits int
	PointsFetched           int
}

func (s *Stats) add(full, incr, hit, points int) {
	s.mu.Lock()
	s.Full += full
	s.Incremental += incr
	s.Hits += hit
	s.PointsFetched += points
	s.mu.Unlock()
}

// Snapshot returns a copy of the counters.
func (s *Stats) Snapshot() (full, incremental, hits, points int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Full, s.Incremental, s.Hits, s.PointsFetched
}

type entry struct {
	mu       sync.Mutex
	series   map[string]*prom.Series
	from, to int64
	lastFull time.Time
	used     time.Time
	warnings []string
}

type instant struct {
	mu       sync.Mutex
	valid    bool
	at       int64
	series   []prom.Series
	warnings []string
	used     time.Time
}

func New(limits Limits) *Engine {
	return &Engine{
		Limits:    limits,
		FullEvery: 10 * time.Minute,
		Now:       time.Now,
		entries:   map[string]*entry{},
		instants:  map[string]*instant{},
	}
}

// Querier is the upstream used for one Prometheus.
type Querier interface {
	Query(ctx context.Context, expr string, at time.Time) ([]prom.Series, []string, error)
	QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, []string, error)
}

// Align rounds t down to a multiple of step.
func Align(t time.Time, step time.Duration) time.Time {
	ms := step.Milliseconds()
	return time.UnixMilli(t.UnixMilli() / ms * ms)
}

// Range evaluates expr over [end-span, end] at step. source names the
// Prometheus for the cache key; window is the largest rate window in expr.
func (e *Engine) Range(ctx context.Context, source string, q Querier, expr string, span, step, window time.Duration, end time.Time) ([]prom.Series, []string, error) {
	if step <= 0 {
		return nil, nil, fmt.Errorf("invalid step")
	}
	if e.Limits.MaxPoints > 0 && int(span/step) > e.Limits.MaxPoints {
		return nil, nil, &LimitError{Msg: fmt.Sprintf("range needs %d points per series, above the limit of %d", span/step, e.Limits.MaxPoints)}
	}
	endA := Align(end, step)
	startA := Align(endA.Add(-span), step)
	key := fmt.Sprintf("%s\x00%s\x00%d\x00%d", source, expr, step.Milliseconds(), span.Milliseconds())

	e.mu.Lock()
	en, ok := e.entries[key]
	if !ok {
		en = &entry{}
		e.entries[key] = en
	}
	e.mu.Unlock()

	en.mu.Lock()
	defer en.mu.Unlock()
	now := e.Now()
	en.used = now
	start, end2 := startA.UnixMilli(), endA.UnixMilli()

	switch {
	case en.series != nil && en.to >= end2 && en.from <= start:
		e.Stats.add(0, 0, 1, 0)
	case en.series != nil && en.from <= start && en.to >= start && now.Sub(en.lastFull) < e.FullEvery:
		overlap := window + 2*step
		fetchFrom := Align(time.UnixMilli(en.to).Add(-overlap), step)
		if fetchFrom.Before(startA) {
			fetchFrom = startA
		}
		fresh, warnings, err := queryRange(ctx, q, expr, fetchFrom, endA, step)
		if err != nil {
			return nil, warnings, err
		}
		if err := e.checkSeries(len(fresh)); err != nil {
			return nil, warnings, err
		}
		splice(en.series, fresh, fetchFrom.UnixMilli())
		en.to, en.warnings = end2, warnings
		e.Stats.add(0, 1, 0, countPoints(fresh))
	default:
		fresh, warnings, err := queryRange(ctx, q, expr, startA, endA, step)
		if err != nil {
			return nil, warnings, err
		}
		if err := e.checkSeries(len(fresh)); err != nil {
			return nil, warnings, err
		}
		en.series = map[string]*prom.Series{}
		for i := range fresh {
			s := fresh[i]
			en.series[s.Labels.Key()] = &s
		}
		en.from, en.to, en.lastFull, en.warnings = start, end2, now, warnings
		e.Stats.add(1, 0, 0, countPoints(fresh))
	}
	trim(en.series, start)
	en.from = start
	return copySeries(en.series), en.warnings, nil
}

// tooManySamples reports Prometheus refusing a query over its
// --query.max-samples limit.
func tooManySamples(err error) bool {
	var pe *prom.Error
	return errors.As(err, &pe) && strings.Contains(pe.Message, "too many samples")
}

// queryRange evaluates a range query. When Prometheus refuses it for
// loading too many samples, the range is split into step-aligned chunks
// (4, then 16) evaluated one after another; because evaluation times are
// multiples of the step, the merged result equals the single query.
func queryRange(ctx context.Context, q Querier, expr string, start, end time.Time, step time.Duration) ([]prom.Series, []string, error) {
	series, warnings, err := q.QueryRange(ctx, expr, start, end, step)
	if err == nil || !tooManySamples(err) {
		return series, warnings, err
	}
	steps := int64(end.Sub(start) / step)
	for _, chunks := range []int64{4, 16} {
		if steps < chunks {
			break
		}
		merged := map[string]*prom.Series{}
		var order []string
		var all []string
		per := (steps + chunks) / chunks
		var failed error
		for from := start; !from.After(end); from = from.Add(time.Duration(per) * step) {
			to := from.Add(time.Duration(per-1) * step)
			if to.After(end) {
				to = end
			}
			part, w, err := q.QueryRange(ctx, expr, from, to, step)
			if err != nil {
				failed = err
				break
			}
			all = append(all, w...)
			for _, s := range part {
				k := s.Labels.Key()
				if m, ok := merged[k]; ok {
					m.Points = append(m.Points, s.Points...)
					m.Histograms = append(m.Histograms, s.Histograms...)
				} else {
					s := s
					merged[k] = &s
					order = append(order, k)
				}
			}
		}
		if failed == nil {
			out := make([]prom.Series, 0, len(order))
			for _, k := range order {
				out = append(out, *merged[k])
			}
			return out, all, nil
		}
		if !tooManySamples(failed) {
			return nil, all, failed
		}
	}
	return nil, warnings, &LimitError{Msg: "Prometheus refuses this query because it loads too many samples (query.max-samples). Filter by a label, aggregate, or shorten the range."}
}

func (e *Engine) checkSeries(n int) error {
	if e.Limits.MaxSeries > 0 && n > e.Limits.MaxSeries {
		return &LimitError{Msg: fmt.Sprintf("query returned %d series, above the limit of %d; narrow it with match, a variable or aggregate", n, e.Limits.MaxSeries)}
	}
	return nil
}

// Instant evaluates expr at end aligned to resolution, cached per resolution.
func (e *Engine) Instant(ctx context.Context, source string, q Querier, expr string, at time.Time, resolution time.Duration) ([]prom.Series, []string, error) {
	if resolution < time.Second {
		resolution = time.Second
	}
	atA := Align(at, resolution)
	key := source + "\x00" + expr
	e.mu.Lock()
	in, ok := e.instants[key]
	if !ok {
		in = &instant{}
		e.instants[key] = in
	}
	e.mu.Unlock()
	in.mu.Lock()
	defer in.mu.Unlock()
	in.used = e.Now()
	if in.valid && in.at == atA.UnixMilli() {
		e.Stats.add(0, 0, 1, 0)
		return copyList(in.series), in.warnings, nil
	}
	series, warnings, err := q.Query(ctx, expr, atA)
	if err == nil {
		err = e.checkSeries(len(series))
	}
	e.Stats.add(1, 0, 0, len(series))
	// A canceled caller must not poison shared lookups for other panels.
	// Failed evaluations are retried; successful empty results are cached.
	if err != nil {
		return nil, warnings, err
	}
	in.at, in.series, in.warnings, in.valid = atA.UnixMilli(), series, warnings, true
	return copyList(series), warnings, err
}

// Sweep drops entries unused for longer than idle.
func (e *Engine) Sweep(idle time.Duration) {
	now := e.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	for k, en := range e.entries {
		if en.mu.TryLock() {
			if now.Sub(en.used) > idle {
				delete(e.entries, k)
			}
			en.mu.Unlock()
		}
	}
	for k, in := range e.instants {
		if in.mu.TryLock() {
			if now.Sub(in.used) > idle {
				delete(e.instants, k)
			}
			in.mu.Unlock()
		}
	}
}

// splice replaces every cached sample at or after from with the fresh result.
// Series absent from the fresh window keep their older samples.
func splice(cached map[string]*prom.Series, fresh []prom.Series, from int64) {
	for _, s := range cached {
		s.Points = s.Points[:sort.Search(len(s.Points), func(i int) bool { return s.Points[i].T >= from })]
		s.Histograms = s.Histograms[:sort.Search(len(s.Histograms), func(i int) bool { return s.Histograms[i].T >= from })]
	}
	for _, f := range fresh {
		key := f.Labels.Key()
		if s, ok := cached[key]; ok {
			s.Points = append(s.Points, f.Points...)
			s.Histograms = append(s.Histograms, f.Histograms...)
		} else {
			f := f
			cached[key] = &f
		}
	}
}

func trim(cached map[string]*prom.Series, start int64) {
	for k, s := range cached {
		i := sort.Search(len(s.Points), func(i int) bool { return s.Points[i].T >= start })
		j := sort.Search(len(s.Histograms), func(i int) bool { return s.Histograms[i].T >= start })
		if i == len(s.Points) && j == len(s.Histograms) {
			delete(cached, k)
			continue
		}
		if i > 0 {
			s.Points = append(s.Points[:0:0], s.Points[i:]...)
		}
		if j > 0 {
			s.Histograms = append(s.Histograms[:0:0], s.Histograms[j:]...)
		}
	}
}

func countPoints(series []prom.Series) int {
	n := 0
	for _, s := range series {
		n += len(s.Points)
		for _, h := range s.Histograms {
			n += len(h.Buckets)
		}
	}
	return n
}

func copySeries(m map[string]*prom.Series) []prom.Series {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]prom.Series, 0, len(keys))
	for _, k := range keys {
		s := m[k]
		out = append(out, s.Clone())
	}
	return out
}

func copyList(list []prom.Series) []prom.Series {
	out := make([]prom.Series, len(list))
	for i, s := range list {
		out[i] = s.Clone()
	}
	return out
}
