package server

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/codemowers/anafarg/internal/catalog"
)

type valuesEntry struct {
	values []string
	at     time.Time
}

var numericLabel = regexp.MustCompile(`^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?$`)

// Sort entirely numeric label domains numerically, before any choice limit.
func sortLabelValues(values []string) {
	numbers := make(map[string]float64, len(values))
	for _, value := range values {
		n, err := strconv.ParseFloat(value, 64)
		if !numericLabel.MatchString(value) || err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			sort.Strings(values)
			return
		}
		numbers[value] = n
	}
	sort.SliceStable(values, func(i, j int) bool {
		if numbers[values[i]] == numbers[values[j]] {
			return values[i] < values[j]
		}
		return numbers[values[i]] < numbers[values[j]]
	})
}

// Selectors already contain viewer scope. Authorization is performed by the
// caller before this short cache, including on every repeated-panel request.
func (s *Server) discoveredValues(ctx context.Context, src *catalog.Source, label string, selectors []string, p evalParams) ([]string, error) {
	end := p.Now
	if !p.Fixed {
		end = end.Truncate(15 * time.Second)
	}
	data, _ := json.Marshal([]any{src.Ref, label, selectors, p.Range, end})
	key := string(data)
	cached := func() ([]string, bool) {
		s.valuesMu.Lock()
		defer s.valuesMu.Unlock()
		v, ok := s.values[key]
		return v.values, ok && time.Since(v.at) < 15*time.Second
	}
	if values, ok := cached(); ok {
		return values, nil
	}
	result, err, _ := s.valuesFlight.Do(key, func() (any, error) {
		if values, ok := cached(); ok {
			return values, nil
		}
		values, err := src.Client.LabelValues(ctx, label, selectors, end.Add(-p.Range), end)
		if err != nil {
			return nil, err
		}
		s.valuesMu.Lock()
		if s.values == nil || len(s.values) >= 512 {
			s.values = map[string]valuesEntry{}
		}
		s.values[key] = valuesEntry{values: values, at: time.Now()}
		s.valuesMu.Unlock()
		return values, nil
	})
	if err != nil {
		return nil, err
	}
	return result.([]string), nil
}
