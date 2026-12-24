package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

var machinesNow = time.UnixMilli(1797889800000).UTC()

// sample is the last value of a series, as many minutes old as it says.
type sample struct {
	labels []string
	value  float64
	age    int
}

// machineBackend answers every query by its name, and keeps the requests.
func machineBackend(t *testing.T, answers map[string][]sample) (*SigNoz, func() string) {
	t.Helper()
	bodies := make(chan string, 9)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies <- string(body)
		var q capturedQuery
		if err := json.Unmarshal(body, &q); err != nil {
			t.Error(err)
		}
		var results []string
		for _, query := range q.CompositeQuery.Queries {
			var series []string
			for _, s := range answers[query.Spec.Name] {
				var labels []string
				for i, g := range query.Spec.GroupBy {
					labels = append(labels, fmt.Sprintf(`{"key":{"name":%q},"value":%q}`, g.Name, s.labels[i]))
				}
				at := machinesNow.Add(-time.Duration(s.age) * time.Minute).UnixMilli()
				series = append(series, fmt.Sprintf(`{"labels":[%s],"values":[{"timestamp":%d,"value":%g},{"timestamp":%d,"value":999}]}`,
					strings.Join(labels, ","), at, s.value, at-60000))
			}
			results = append(results, fmt.Sprintf(`{"queryName":%q,"aggregations":[{"series":[%s]}]}`, query.Spec.Name, strings.Join(series, ",")))
		}
		fmt.Fprintf(w, `{"status":"success","data":{"data":{"results":[%s]}}}`, strings.Join(results, ","))
	}))
	t.Cleanup(srv.Close)
	return &SigNoz{URL: srv.URL, APIKey: "key", Filter: "k8s.cluster.name = 'my-cluster'"}, func() string {
		close(bodies)
		var all string
		for b := range bodies {
			all += b
		}
		return all
	}
}

func ptr(n int64) *int64 { return &n }

func show(m Machine) string {
	b, _ := json.Marshal(m)
	return string(b)
}

func TestMachinesAreTheHostsOutsideTheClusterAndTheVMs(t *testing.T) {
	s, asked := machineBackend(t, map[string][]sample{
		"host_cpu":    {{[]string{"docker-1", "user"}, 0.5, 0}, {[]string{"docker-1", "system"}, 0.25, 0}, {[]string{"docker-1", "idle"}, 3, 0}, {[]string{"docker-1", "wait"}, 0.25, 0}, {[]string{"node-1", "user"}, 1, 0}},
		"host_cores":  {{[]string{"docker-1"}, 4, 0}, {[]string{"node-1"}, 4, 0}, {[]string{"desk"}, 8, 0}, {[]string{""}, 8, 0}},
		"host_memory": {{[]string{"docker-1", "used"}, 300, 0}, {[]string{"docker-1", "free"}, 100, 0}, {[]string{"docker-1", "cached"}, 500, 0}, {[]string{"docker-1", "buffered"}, 100, 0}, {[]string{"docker-1", "slab_reclaimable"}, 70, 0}},
		"host_disk":   {{[]string{"docker-1", "used"}, 60, 0}, {[]string{"docker-1", "free"}, 39, 0}, {[]string{"docker-1", "reserved"}, 1, 0}},
		"docker":      {{[]string{"docker-1"}, 7, 0}},
		"nodes":       {{[]string{"node-1"}, 1, 0}},
		"guests":      {{[]string{"qemu/101", "vm-1", "hyper-1", "0"}, 1, 0}, {[]string{"lxc/102", "vm-2", "hyper-1", "0"}, 1, 0}, {[]string{"qemu/900", "golden", "hyper-1", "1"}, 1, 0}},
		"up":          {{[]string{"qemu/101"}, 1, 0}, {[]string{"lxc/102"}, 0, 0}, {[]string{"qemu/900"}, 0, 0}, {[]string{"node/hyper-1"}, 1, 0}, {[]string{"storage/hyper-1/local"}, 1, 0}, {[]string{"cluster/lab"}, 1, 0}},
		"cpu":         {{[]string{"qemu/101"}, 0.25, 0}, {[]string{"lxc/102"}, 0, 0}, {[]string{"node/hyper-1"}, 0.1, 0}},
		"cores":       {{[]string{"qemu/101"}, 2, 0}, {[]string{"lxc/102"}, 1, 0}, {[]string{"node/hyper-1"}, 16, 0}},
		"memory":      {{[]string{"qemu/101"}, 1024, 0}, {[]string{"lxc/102"}, 0, 0}, {[]string{"node/hyper-1"}, 4096, 0}},
		"memory_size": {{[]string{"qemu/101"}, 2048, 0}, {[]string{"lxc/102"}, 512, 0}, {[]string{"node/hyper-1"}, 8192, 0}},
		"uptime":      {{[]string{"qemu/101"}, 3600, 0}, {[]string{"lxc/102"}, 0, 0}, {[]string{"node/hyper-1"}, 7200, 0}},
	})
	got, err := s.Machines(context.Background(), machinesNow)
	if err != nil {
		t.Fatal(err)
	}
	hour, two := machinesNow.Add(-time.Hour), machinesNow.Add(-2*time.Hour)
	running := platform.Status{Text: "running", Tone: platform.Good}
	want := []Machine{
		{Name: "desk", Kind: "Host", Status: running, CPUTotalMilli: ptr(8000)},
		{Name: "docker-1", Kind: "Docker host", Status: running, CPUUsageMilli: ptr(750), CPUTotalMilli: ptr(4000), MemUsageBytes: ptr(300), MemTotalBytes: ptr(1000), DiskUsageBytes: ptr(60), DiskTotalBytes: ptr(100)},
		{Name: "hyper-1", Kind: "Hypervisor", Status: running, CPUUsageMilli: ptr(1600), CPUTotalMilli: ptr(16000), MemUsageBytes: ptr(4096), MemTotalBytes: ptr(8192), Started: &two},
		{Name: "vm-1", Kind: "VM", On: "hyper-1", Status: running, CPUUsageMilli: ptr(500), CPUTotalMilli: ptr(2000), MemUsageBytes: ptr(1024), MemTotalBytes: ptr(2048), Started: &hour},
		{Name: "vm-2", Kind: "VM", On: "hyper-1", Status: platform.Status{Text: "stopped", Tone: platform.Muted}, CPUUsageMilli: ptr(0), CPUTotalMilli: ptr(1000), MemUsageBytes: ptr(0), MemTotalBytes: ptr(512)},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d machines, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if show(got[i]) != show(want[i]) {
			t.Errorf("machine %d\n got %s\nwant %s", i, show(got[i]), show(want[i]))
		}
	}
	if strings.Contains(asked(), "my-cluster") {
		t.Error("the filter of the cluster must not hide the machines outside it")
	}
}

func TestAMachineThatWentSilentIsStillListed(t *testing.T) {
	s, _ := machineBackend(t, map[string][]sample{
		"host_cores": {{[]string{"docker-1"}, 4, 6}, {[]string{"docker-2"}, 4, 5}},
		"guests":     {{[]string{"qemu/101", "vm-1", "hyper-1", "0"}, 1, 30}},
		"up":         {{[]string{"qemu/101"}, 1, 30}, {[]string{"node/hyper-1"}, 0, 0}},
	})
	got, err := s.Machines(context.Background(), machinesNow)
	if err != nil || len(got) != 4 {
		t.Fatalf("%+v, %v", got, err)
	}
	silent := platform.Status{Text: "not reporting", Tone: platform.Bad}
	for i, want := range []platform.Status{silent, {Text: "running", Tone: platform.Good}, {Text: "stopped", Tone: platform.Bad}, silent} {
		if got[i].Status != want {
			t.Errorf("%s: %+v, want %+v", got[i].Name, got[i].Status, want)
		}
	}
}

func TestAHostThatIsAlsoAVMIsListedOnce(t *testing.T) {
	s, _ := machineBackend(t, map[string][]sample{
		"host_cores": {{[]string{"vm-1"}, 2, 0}},
		"host_disk":  {{[]string{"vm-1", "used"}, 5, 0}, {[]string{"vm-1", "free"}, 5, 0}},
		"docker":     {{[]string{"vm-1"}, 1, 0}},
		"guests":     {{[]string{"qemu/101", "vm-1", "hyper-1", "0"}, 1, 0}},
		"up":         {{[]string{"qemu/101"}, 1, 0}},
	})
	got, err := s.Machines(context.Background(), machinesNow)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
	if m := got[0]; m.Kind != "Docker host" || m.On != "hyper-1" || m.DiskTotalBytes == nil || *m.DiskTotalBytes != 10 {
		t.Errorf("got %s", show(m))
	}
}

func TestMachinesWithoutAnyAreAnEmptyList(t *testing.T) {
	s, _ := machineBackend(t, nil)
	got, err := s.Machines(context.Background(), machinesNow)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("%v, %v", got, err)
	}
}

func TestMachinesThatCannotBeReadAreAnError(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		answer string
	}{
		"refused":    {http.StatusUnauthorized, "no"},
		"not JSON":   {http.StatusOK, "<html>"},
		"not a list": {http.StatusOK, `{"status":"error"}`},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.answer)
			}))
			defer srv.Close()
			if _, err := (&SigNoz{URL: srv.URL, APIKey: "key"}).Machines(context.Background(), machinesNow); !errors.Is(err, ErrNoAnswer) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
