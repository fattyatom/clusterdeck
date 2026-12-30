package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type signozPanel struct {
	metric           string
	timeAggregation  string
	spaceAggregation string
	groupBy          string
}

var signozPanels = map[string]signozPanel{
	"node_cpu":           {"k8s.node.cpu.usage", "avg", "sum", "k8s.node.name"},
	"node_memory":        {"k8s.node.memory.working_set", "avg", "sum", "k8s.node.name"},
	"namespace_cpu":      {"k8s.pod.cpu.usage", "avg", "sum", "k8s.namespace.name"},
	"namespace_memory":   {"k8s.pod.memory.working_set", "avg", "sum", "k8s.namespace.name"},
	"namespace_restarts": {"k8s.container.restarts", "max", "sum", "k8s.namespace.name"},
}

type SigNoz struct {
	URL     string
	APIKey  string
	Filter  string
	Headers map[string]string
	Client  *http.Client
}

func (s *SigNoz) Name() string { return "signoz" }

func (s *SigNoz) Query(ctx context.Context, panelID string, start, end time.Time, step time.Duration) ([]Series, error) {
	p, ok := signozPanels[panelID]
	if !ok {
		return nil, ErrUnknownPanel
	}
	return s.series(ctx, p, s.Filter, start, end, step)
}

func (s *SigNoz) series(ctx context.Context, p signozPanel, filter string, start, end time.Time, step time.Duration) ([]Series, error) {
	spec := map[string]any{
		"name":         "A",
		"signal":       "metrics",
		"stepInterval": int(step.Seconds()),
		"limit":        20,
		"order":        []any{map[string]any{"key": map[string]any{"name": "__result"}, "direction": "desc"}},
		"aggregations": []any{map[string]any{
			"metricName":       p.metric,
			"timeAggregation":  p.timeAggregation,
			"spaceAggregation": p.spaceAggregation,
		}},
		"groupBy": []any{map[string]any{"name": p.groupBy}},
	}
	if filter != "" {
		spec["filter"] = map[string]any{"expression": filter}
	}
	raw, err := s.queryRange(ctx, "time_series", start, end, spec)
	if err != nil {
		return nil, err
	}
	return parseSigNoz(raw)
}

func (s *SigNoz) queryRange(ctx context.Context, requestType string, start, end time.Time, specs ...map[string]any) ([]byte, error) {
	queries := make([]any, 0, len(specs))
	for _, spec := range specs {
		queries = append(queries, map[string]any{"type": "builder_query", "spec": spec})
	}
	body, _ := json.Marshal(map[string]any{
		"schemaVersion":  "v1",
		"start":          start.UnixMilli(),
		"end":            end.UnixMilli(),
		"requestType":    requestType,
		"compositeQuery": map[string]any{"queries": queries},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.URL, "/")+"/api/v5/query_range", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range s.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("SIGNOZ-API-KEY", s.APIKey)
	client := s.Client
	if client == nil {
		client = httpClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("signoz: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("signoz: HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return raw, nil
}

type signozSeries struct {
	Results []struct {
		QueryName    string `json:"queryName"`
		Aggregations []struct {
			Series []struct {
				Labels []struct {
					Key struct {
						Name string `json:"name"`
					} `json:"key"`
					Value any `json:"value"`
				} `json:"labels"`
				Values []struct {
					Timestamp int64   `json:"timestamp"`
					Value     float64 `json:"value"`
				} `json:"values"`
			} `json:"series"`
		} `json:"aggregations"`
	} `json:"results"`
}

// signozData reads the data of an answer, unless that says it failed.
func signozData(raw []byte, into any) error {
	var r struct {
		Status string `json:"status"`
		Data   struct {
			Data json.RawMessage `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("signoz: decode: %w", err)
	}
	if r.Status != "success" {
		return fmt.Errorf("signoz: status %q: %s", r.Status, truncate(string(raw), 300))
	}
	if err := json.Unmarshal(r.Data.Data, into); err != nil {
		return fmt.Errorf("signoz: decode: %w", err)
	}
	return nil
}

func parseSigNoz(raw []byte) ([]Series, error) {
	var r signozSeries
	if err := signozData(raw, &r); err != nil {
		return nil, err
	}
	out := []Series{}
	for _, res := range r.Results {
		for _, agg := range res.Aggregations {
			for _, s := range agg.Series {
				var parts []string
				for _, l := range s.Labels {
					parts = append(parts, fmt.Sprint(l.Value))
				}
				series := Series{Label: strings.Join(parts, " "), Points: []Point{}}
				if series.Label == "" {
					series.Label = "total"
				}
				for _, v := range s.Values {
					series.Points = append(series.Points, Point{T: v.Timestamp, V: v.Value})
				}
				out = append(out, series)
			}
		}
	}
	return sortSeries(out), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
