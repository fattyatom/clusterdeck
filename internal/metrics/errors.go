package metrics

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// ErrorCount is how many errors one pod, or one Docker app, logged.
type ErrorCount struct {
	Namespace string
	Pod       string
	Service   string
	Env       string
	Count     int64
	Last      time.Time
}

// Has says that the lines counted are of this source, as SearchLogs finds them.
func (l LogSource) Has(c ErrorCount) bool {
	if l.Service != "" {
		return l.Service == c.Service && l.Env == c.Env
	}
	if l.Namespace != c.Namespace {
		return false
	}
	if len(l.Workloads) == 0 {
		return true
	}
	for _, w := range l.Workloads {
		if strings.HasPrefix(c.Pod, w+"-") {
			return true
		}
	}
	return false
}

// CountErrors counts the errors of everything that logs, by where they came from.
func (s *SigNoz) CountErrors(ctx context.Context, start, end time.Time) ([]ErrorCount, error) {
	spec := logCount(levelFilter["error"])
	spec["limit"] = 10000
	spec["aggregations"] = []any{map[string]any{"expression": "count()"}, map[string]any{"expression": "max(timestamp)"}}
	var by []any
	for _, name := range []string{"k8s.namespace.name", "k8s.pod.name", "service.name", "deployment.environment"} {
		by = append(by, map[string]any{"name": name})
	}
	spec["groupBy"] = by
	rows, err := s.scalar(ctx, spec, start, end)
	if err != nil {
		return nil, err
	}
	out := make([]ErrorCount, 0, len(rows))
	for _, row := range rows {
		if len(row) != 6 {
			return nil, fmt.Errorf("%w: signoz: an error count has %d cells", ErrNoAnswer, len(row))
		}
		n, err := count(row[4])
		if err != nil {
			return nil, err
		}
		last, err := count(row[5])
		if err != nil {
			return nil, err
		}
		c := ErrorCount{Count: n, Last: time.Unix(0, last).UTC()}
		for i, field := range []*string{&c.Namespace, &c.Pod, &c.Service, &c.Env} {
			*field, _ = row[i].(string)
		}
		out = append(out, c)
	}
	return out, nil
}
