package metrics

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Usage is the CPU, in cores, and the memory, in bytes, of each pod or container over time.
type Usage struct {
	CPU    []Series `json:"cpu"`
	Memory []Series `json:"memory"`
}

// Usages is optional: a backend that knows the usage of single containers.
type Usages interface {
	Usage(ctx context.Context, sources []LogSource, start, end time.Time) (*Usage, error)
}

var (
	_ Usages = (*SigNoz)(nil)
	_ Usages = (*Prometheus)(nil)
)

var (
	podCPU       = signozPanel{"k8s.pod.cpu.usage", "avg", "sum", "k8s.pod.name"}
	podMemory    = signozPanel{"k8s.pod.memory.working_set", "avg", "sum", "k8s.pod.name"}
	dockerCPU    = signozPanel{"container.cpu.utilization", "avg", "sum", "container.name"}
	dockerMemory = signozPanel{"container.memory.usage.total", "avg", "sum", "container.name"}
)

func (s *SigNoz) Usage(ctx context.Context, sources []LogSource, start, end time.Time) (*Usage, error) {
	var pods, containers []string
	for _, l := range sources {
		if l.Service == "" {
			pods = append(pods, l.filter())
		}
		for _, c := range l.Containers {
			containers = append(containers, Quote(c))
		}
	}
	out := &Usage{CPU: []Series{}, Memory: []Series{}}
	add := func(to *[]Series, p signozPanel, filter string, scale float64) error {
		series, err := s.series(ctx, p, filter, start, end, StepFor(end.Sub(start)))
		for _, one := range series {
			for i := range one.Points {
				one.Points[i].V *= scale
			}
		}
		*to = sortSeries(append(*to, series...))
		return err
	}
	if len(pods) > 0 {
		filter := "(" + strings.Join(pods, " OR ") + ")"
		if s.Filter != "" {
			filter = "(" + s.Filter + ") AND " + filter
		}
		if err := add(&out.CPU, podCPU, filter, 1); err != nil {
			return nil, err
		}
		if err := add(&out.Memory, podMemory, filter, 1); err != nil {
			return nil, err
		}
	}
	if len(containers) > 0 {
		// SIGNOZ_FILTER picks the cluster, so it is left out. 100 percent is one core.
		filter := "container.name IN (" + strings.Join(containers, ", ") + ")"
		if err := add(&out.CPU, dockerCPU, filter, 0.01); err != nil {
			return nil, err
		}
		if err := add(&out.Memory, dockerMemory, filter, 1); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Usage has nothing for Docker, whose containers cAdvisor names in several ways.
func (p *Prometheus) Usage(ctx context.Context, sources []LogSource, start, end time.Time) (*Usage, error) {
	var cpu, memory []string
	for _, l := range sources {
		if l.Service != "" {
			continue
		}
		of := `{container!="",namespace=` + strconv.Quote(l.Namespace)
		switch {
		case l.Pod != "":
			of += ",pod=" + strconv.Quote(l.Pod)
		case len(l.Workloads) > 0:
			of += ",pod=~" + strconv.Quote(l.workloads()+".*")
		}
		cpu = append(cpu, "rate(container_cpu_usage_seconds_total"+of+"}[5m])")
		memory = append(memory, "container_memory_working_set_bytes"+of+"}")
	}
	out := &Usage{CPU: []Series{}, Memory: []Series{}}
	if len(cpu) == 0 {
		return out, nil
	}
	byPod := func(parts []string) string { return "topk(20, sum by (pod) (" + strings.Join(parts, " or ") + "))" }
	step := StepFor(end.Sub(start))
	var err error
	if out.CPU, err = p.series(ctx, byPod(cpu), start, end, step); err != nil {
		return nil, err
	}
	out.Memory, err = p.series(ctx, byPod(memory), start, end, step)
	return out, err
}

// workloads is a pattern for the start of the names of their pods.
func (l LogSource) workloads() string {
	names := make([]string, len(l.Workloads))
	for i, w := range l.Workloads {
		names[i] = regexp.QuoteMeta(w)
	}
	return "(?:" + strings.Join(names, "|") + ")-"
}
