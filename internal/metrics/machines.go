package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

// Machine is what runs outside the cluster or below it: a host, a hypervisor or
// a virtual machine. What its metrics do not tell is null.
type Machine struct {
	Name           string          `json:"name"`
	Kind           string          `json:"kind"`
	On             string          `json:"on,omitempty"`
	Status         platform.Status `json:"status"`
	CPUUsageMilli  *int64          `json:"cpuUsageMilli"`
	CPUTotalMilli  *int64          `json:"cpuTotalMilli"`
	MemUsageBytes  *int64          `json:"memUsageBytes"`
	MemTotalBytes  *int64          `json:"memTotalBytes"`
	DiskUsageBytes *int64          `json:"diskUsageBytes"`
	DiskTotalBytes *int64          `json:"diskTotalBytes"`
	Started        *time.Time      `json:"started"`
}

// Machines is optional: only a backend that has their metrics offers it.
type Machines interface {
	Machines(ctx context.Context, now time.Time) ([]Machine, error)
}

var _ Machines = (*SigNoz)(nil)

const (
	// machineWindow is how long a machine that went silent stays on the list.
	machineWindow = time.Hour
	silentAfter   = 5 * time.Minute
)

type machineQuery struct {
	name, metric, time, space string
	by                        []string
	filter                    string
}

var byHost, byHostState, byID = []string{"host.name"}, []string{"host.name", "state"}, []string{"id"}

// machineQueries read the hostmetrics and docker_stats receivers of OpenTelemetry,
// and prometheus-pve-exporter.
var machineQueries = []machineQuery{
	{"host_cpu", "system.cpu.time", "rate", "sum", byHostState, ""},
	{"host_cores", "system.cpu.logical.count", "avg", "sum", byHost, ""},
	{"host_memory", "system.memory.usage", "avg", "sum", byHostState, ""},
	{"host_disk", "system.filesystem.usage", "avg", "sum", byHostState, "mountpoint = '/'"},
	{"docker", "container.cpu.utilization", "avg", "sum", byHost, ""},
	{"nodes", "k8s.node.cpu.usage", "avg", "sum", []string{"k8s.node.name"}, ""},
	{"guests", "pve_guest_info", "avg", "max", []string{"id", "name", "node", "template"}, ""},
	{"up", "pve_up", "avg", "max", byID, ""},
	{"cpu", "pve_cpu_usage_ratio", "avg", "max", byID, ""},
	{"cores", "pve_cpu_usage_limit", "avg", "max", byID, ""},
	{"memory", "pve_memory_usage_bytes", "avg", "max", byID, ""},
	{"memory_size", "pve_memory_size_bytes", "avg", "max", byID, ""},
	{"uptime", "pve_uptime_seconds", "avg", "max", byID, ""},
}

// reading is the newest value of a series.
type reading struct {
	labels []string
	value  float64
	at     time.Time
}

// Machines lists the hosts that are no node of the cluster, the hypervisors and
// their guests. SIGNOZ_FILTER picks the cluster, so it is left out here.
func (s *SigNoz) Machines(ctx context.Context, now time.Time) ([]Machine, error) {
	got, err := s.readings(ctx, now)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoAnswer, err)
	}
	out := guests(got, now)
	nodes := map[string]bool{}
	for _, r := range got["nodes"] {
		nodes[r.labels[0]] = true
	}
	for _, h := range hosts(got, now) {
		if i := slices.IndexFunc(out, func(m Machine) bool { return m.Name == h.Name }); i >= 0 {
			out[i].DiskUsageBytes, out[i].DiskTotalBytes = h.DiskUsageBytes, h.DiskTotalBytes
			if h.Kind == dockerHost {
				out[i].Kind = dockerHost
			}
		} else if !nodes[h.Name] {
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b Machine) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

const dockerHost = "Docker host"

func hosts(got map[string][]reading, now time.Time) []Machine {
	out := []Machine{}
	for _, r := range got["host_cores"] {
		name := r.labels[0]
		if name == "" {
			continue
		}
		m := Machine{Name: name, Kind: "Host", Status: status(true, r.at, now, platform.Bad), CPUTotalMilli: whole(r.value * 1000)}
		if slices.ContainsFunc(got["docker"], func(d reading) bool { return d.labels[0] == name }) {
			m.Kind = dockerHost
		}
		m.CPUUsageMilli = sum(got["host_cpu"], name, 1000, "user", "system", "nice", "softirq", "interrupt", "steal")
		m.MemUsageBytes = sum(got["host_memory"], name, 1, "used")
		// The slab states are parts of the others.
		m.MemTotalBytes = sum(got["host_memory"], name, 1, "used", "free", "cached", "buffered")
		m.DiskUsageBytes = sum(got["host_disk"], name, 1, "used")
		m.DiskTotalBytes = sum(got["host_disk"], name, 1, "used", "free", "reserved")
		out = append(out, m)
	}
	return out
}

func guests(got map[string][]reading, now time.Time) []Machine {
	out := []Machine{}
	for _, up := range got["up"] {
		id := up.labels[0]
		m := Machine{Kind: "VM"}
		down := platform.Muted
		if name, ok := strings.CutPrefix(id, "node/"); ok {
			m.Name, m.Kind, down = name, "Hypervisor", platform.Bad
		} else if info := find(got["guests"], id); info != nil && info.labels[3] != "1" {
			m.Name, m.On = info.labels[1], info.labels[2]
		} else {
			continue
		}
		m.Status = status(up.value > 0, up.at, now, down)
		if cores := find(got["cores"], id); cores != nil {
			m.CPUTotalMilli = whole(cores.value * 1000)
			if cpu := find(got["cpu"], id); cpu != nil {
				m.CPUUsageMilli = whole(cpu.value * cores.value * 1000)
			}
		}
		if memory := find(got["memory"], id); memory != nil {
			m.MemUsageBytes = whole(memory.value)
		}
		if size := find(got["memory_size"], id); size != nil {
			m.MemTotalBytes = whole(size.value)
		}
		if uptime := find(got["uptime"], id); uptime != nil && uptime.value > 0 {
			at := uptime.at.Add(-time.Duration(uptime.value) * time.Second)
			m.Started = &at
		}
		out = append(out, m)
	}
	return out
}

// status is that of a machine whose last reading is from at. A guest may be
// stopped on purpose, a hypervisor not: down says how serious that is.
func status(up bool, at, now time.Time, down platform.Tone) platform.Status {
	switch {
	case now.Sub(at) > silentAfter:
		return platform.Status{Text: "not reporting", Tone: platform.Bad}
	case up:
		return platform.Status{Text: "running", Tone: platform.Good}
	}
	return platform.Status{Text: "stopped", Tone: down}
}

func whole(v float64) *int64 {
	n := int64(v)
	return &n
}

func find(list []reading, id string) *reading {
	if i := slices.IndexFunc(list, func(r reading) bool { return r.labels[0] == id }); i >= 0 {
		return &list[i]
	}
	return nil
}

// sum adds up some states of a host, or is nil when it reports none of them.
func sum(list []reading, host string, scale float64, states ...string) *int64 {
	total, any := 0.0, false
	for _, r := range list {
		if r.labels[0] == host && slices.Contains(states, r.labels[1]) {
			total, any = total+r.value, true
		}
	}
	if !any {
		return nil
	}
	return whole(total * scale)
}

func (s *SigNoz) readings(ctx context.Context, now time.Time) (map[string][]reading, error) {
	specs := make([]map[string]any, 0, len(machineQueries))
	for _, q := range machineQueries {
		by := make([]any, 0, len(q.by))
		for _, name := range q.by {
			by = append(by, map[string]any{"name": name})
		}
		spec := map[string]any{
			"name": q.name, "signal": "metrics", "stepInterval": 60, "groupBy": by,
			"aggregations": []any{map[string]any{"metricName": q.metric, "timeAggregation": q.time, "spaceAggregation": q.space}},
		}
		if q.filter != "" {
			spec["filter"] = map[string]any{"expression": q.filter}
		}
		specs = append(specs, spec)
	}
	raw, err := s.queryRange(ctx, "time_series", now.Add(-machineWindow), now, specs...)
	if err != nil {
		return nil, err
	}
	var r signozResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("signoz: decode: %w", err)
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("signoz: status %q: %s", r.Status, truncate(string(raw), 300))
	}
	out := map[string][]reading{}
	for _, res := range r.Data.Data.Results {
		i := slices.IndexFunc(machineQueries, func(q machineQuery) bool { return q.name == res.QueryName })
		if i < 0 {
			continue
		}
		for _, agg := range res.Aggregations {
			for _, series := range agg.Series {
				last := reading{labels: make([]string, len(machineQueries[i].by))}
				for _, l := range series.Labels {
					if at := slices.Index(machineQueries[i].by, l.Key.Name); at >= 0 {
						last.labels[at] = fmt.Sprint(l.Value)
					}
				}
				for _, v := range series.Values {
					if at := time.UnixMilli(v.Timestamp).UTC(); at.After(last.at) {
						last.at, last.value = at, v.Value
					}
				}
				out[res.QueryName] = append(out[res.QueryName], last)
			}
		}
	}
	return out, nil
}
