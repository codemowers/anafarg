package prom

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// RuleGroup identifies the evaluator and configuration file of a loaded rule.
type RuleGroup struct {
	Name  string `json:"name"`
	File  string `json:"file"`
	Rules []Rule `json:"rules"`
}

type Rule struct {
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	Query          string            `json:"query"`
	State          string            `json:"state"`
	Health         string            `json:"health"`
	LastError      string            `json:"lastError,omitempty"`
	Labels         map[string]string `json:"labels"`
	Annotations    map[string]string `json:"annotations"`
	Duration       float64           `json:"duration"`
	LastEvaluation time.Time         `json:"lastEvaluation"`
	Alerts         []RuleAlert       `json:"alerts"`
}

type RuleAlert struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	State       string            `json:"state"`
	ActiveAt    time.Time         `json:"activeAt"`
	Value       string            `json:"value"`
}

func (c *Client) Rules(ctx context.Context) ([]RuleGroup, error) {
	var out struct {
		Groups []RuleGroup `json:"groups"`
	}
	warnings, err := c.get(ctx, "/api/v1/rules", url.Values{}, &out)
	if err == nil && len(warnings) > 0 {
		err = fmt.Errorf("incomplete rule inventory: %s", strings.Join(warnings, "; "))
	}
	return out.Groups, err
}
