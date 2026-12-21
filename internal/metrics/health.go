package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

var ErrNoAnswer = errors.New("no answer from the metrics backend")

type MonitorStatus int

const (
	MonitorDown        MonitorStatus = 0
	MonitorUp          MonitorStatus = 1
	MonitorPending     MonitorStatus = 2
	MonitorMaintenance MonitorStatus = 3
)

type MonitorStep struct {
	Start  time.Time
	End    time.Time
	Status MonitorStatus
}

type Health interface {
	CountLogs(ctx context.Context, filter string, start, end time.Time) (int64, error)
	CountLogsByPod(ctx context.Context, filter string, start, end time.Time) (map[string]int64, error)
	MonitorSteps(ctx context.Context, monitor string, start, end time.Time) ([]MonitorStep, error)
}

var _ Health = (*SigNoz)(nil)

func Quote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func (s *SigNoz) CountLogs(ctx context.Context, filter string, start, end time.Time) (int64, error) {
	rows, err := s.scalar(ctx, logCount(filter), start, end)
	if err != nil {
		return 0, err
	}
	if len(rows) != 1 || len(rows[0]) != 1 {
		return 0, fmt.Errorf("%w: signoz: a count came back as %d rows", ErrNoAnswer, len(rows))
	}
	return count(rows[0][0])
}

func (s *SigNoz) CountLogsByPod(ctx context.Context, filter string, start, end time.Time) (map[string]int64, error) {
	spec := logCount(filter)
	spec["groupBy"] = []any{map[string]any{"name": "k8s.pod.uid"}}
	rows, err := s.scalar(ctx, spec, start, end)
	if err != nil {
		return nil, err
	}
	pods := map[string]int64{}
	for _, row := range rows {
		if len(row) != 2 {
			return nil, fmt.Errorf("%w: signoz: a pod count has %d cells", ErrNoAnswer, len(row))
		}
		pod, _ := row[0].(string)
		if pod == "" {
			continue
		}
		n, err := count(row[1])
		if err != nil {
			return nil, err
		}
		pods[pod] += n
	}
	return pods, nil
}

func (s *SigNoz) MonitorSteps(ctx context.Context, monitor string, start, end time.Time) ([]MonitorStep, error) {
	raw, err := s.queryRange(ctx, "time_series", start, end, monitorStatus("A", "min", monitor), monitorStatus("B", "max", monitor))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoAnswer, err)
	}
	var r healthResponse
	if err := r.decode(raw); err != nil {
		return nil, err
	}
	var width time.Duration
	for _, seconds := range r.Data.Meta.StepIntervals {
		width = max(width, time.Duration(seconds)*time.Second)
	}
	seen := map[int64][]MonitorStatus{}
	for _, res := range r.Data.Data.Results {
		for _, agg := range res.Aggregations {
			for _, series := range agg.Series {
				for _, v := range series.Values {
					seen[v.Timestamp] = append(seen[v.Timestamp], monitorStatusOf(v.Value))
				}
			}
		}
	}
	if len(seen) == 0 || width <= 0 {
		return nil, fmt.Errorf("%w: signoz: no monitor_status samples for %s", ErrNoAnswer, monitor)
	}
	steps := make([]MonitorStep, 0, len(seen))
	for ts, statuses := range seen {
		from := time.UnixMilli(ts).UTC()
		steps = append(steps, MonitorStep{Start: from, End: from.Add(width), Status: worst(statuses)})
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].Start.Before(steps[j].Start) })
	return steps, nil
}

func logCount(filter string) map[string]any {
	return map[string]any{
		"name": "A", "signal": "logs", "stepInterval": 60,
		"aggregations": []any{map[string]any{"expression": "count()"}},
		"filter":       map[string]any{"expression": filter},
	}
}

func monitorStatus(name, aggregation, monitor string) map[string]any {
	return map[string]any{
		"name": name, "signal": "metrics", "stepInterval": 60,
		"aggregations": []any{map[string]any{
			"metricName": "monitor_status", "timeAggregation": aggregation, "spaceAggregation": aggregation,
		}},
		"filter": map[string]any{"expression": "monitor_name = " + Quote(monitor)},
	}
}

func monitorStatusOf(v float64) MonitorStatus {
	switch v {
	case 1, 2, 3:
		return MonitorStatus(v)
	}
	return MonitorDown
}

func worst(statuses []MonitorStatus) MonitorStatus {
	for _, s := range []MonitorStatus{MonitorDown, MonitorPending, MonitorMaintenance} {
		if slices.Contains(statuses, s) {
			return s
		}
	}
	return MonitorUp
}

type healthResponse struct {
	Status string `json:"status"`
	Data   struct {
		Meta struct {
			StepIntervals map[string]int64 `json:"stepIntervals"`
		} `json:"meta"`
		Data struct {
			Results []struct {
				Data         [][]any `json:"data"`
				Aggregations []struct {
					Series []struct {
						Values []struct {
							Timestamp int64   `json:"timestamp"`
							Value     float64 `json:"value"`
						} `json:"values"`
					} `json:"series"`
				} `json:"aggregations"`
			} `json:"results"`
		} `json:"data"`
	} `json:"data"`
}

func (r *healthResponse) decode(raw []byte) error {
	if err := json.Unmarshal(raw, r); err != nil {
		return fmt.Errorf("%w: signoz: decode: %w", ErrNoAnswer, err)
	}
	if r.Status != "success" {
		return fmt.Errorf("%w: signoz: status %q: %s", ErrNoAnswer, r.Status, truncate(string(raw), 300))
	}
	return nil
}

func (s *SigNoz) scalar(ctx context.Context, spec map[string]any, start, end time.Time) ([][]any, error) {
	raw, err := s.queryRange(ctx, "scalar", start, end, spec)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoAnswer, err)
	}
	var r healthResponse
	if err := r.decode(raw); err != nil {
		return nil, err
	}
	if len(r.Data.Data.Results) != 1 {
		return nil, fmt.Errorf("%w: signoz: %d results for one query", ErrNoAnswer, len(r.Data.Data.Results))
	}
	return r.Data.Data.Results[0].Data, nil
}

func count(cell any) (int64, error) {
	n, ok := cell.(float64)
	if !ok {
		return 0, fmt.Errorf("%w: signoz: a count is %v", ErrNoAnswer, cell)
	}
	return int64(n), nil
}
