package metrics

import (
	"context"
	"testing"
	"time"
)

func scalarAnswer(rows string) string {
	return `{"status":"success","data":{"data":{"results":[{"queryName":"A","data":[` + rows + `]}]}}}`
}

func TestCountErrorsReadsWhereTheyCameFrom(t *testing.T) {
	s, filters := logBackend(t, scalarAnswer(`["shop","web-1","web","testing",3,1798156684783843600],[null,null,"blog","production",2,1798154133000000000]`), "")
	got, err := s.CountErrors(context.Background(), logsNow.Add(-time.Hour), logsNow)
	if err != nil || len(got) != 2 {
		t.Fatalf("errors = %+v (%v)", got, err)
	}
	if want := (ErrorCount{Namespace: "shop", Pod: "web-1", Service: "web", Env: "testing", Count: 3, Last: time.Unix(1798156684, 783843600).UTC()}); got[0].Last.Sub(want.Last).Abs() > time.Millisecond || got[0].Count != 3 || got[0].Pod != "web-1" || got[0].Namespace != "shop" {
		t.Errorf("a pod's = %+v, want %+v", got[0], want)
	}
	if got[1].Namespace != "" || got[1].Service != "blog" || got[1].Env != "production" || got[1].Count != 2 {
		t.Errorf("a Docker app's = %+v", got[1])
	}
	if filters["A"] != levelFilter["error"] {
		t.Errorf("asked for %s, want the errors that the logs page finds", filters["A"])
	}
}

func TestCountErrorsFailsOnAnAnswerItCannotRead(t *testing.T) {
	for _, answer := range []string{"nonsense", scalarAnswer(`["shop",3]`), scalarAnswer(`["a","b","c","d","many",1]`), scalarAnswer(`["a","b","c","d",1,null]`)} {
		s, _ := logBackend(t, answer, "")
		if got, err := s.CountErrors(context.Background(), logsNow.Add(-time.Hour), logsNow); err == nil {
			t.Errorf("%s = %+v, want an error rather than no errors", answer, got)
		}
	}
}

func TestLogSourceHas(t *testing.T) {
	pods, docker := LogSource{Namespace: "shop", Workloads: []string{"web", "db"}}, LogSource{Service: "blog", Env: "testing"}
	for _, c := range []struct {
		source LogSource
		count  ErrorCount
		want   bool
	}{
		{pods, ErrorCount{Namespace: "shop", Pod: "db-0", Service: "blog", Env: "testing"}, true},
		{pods, ErrorCount{Namespace: "shop", Pod: "website-1"}, false},
		{pods, ErrorCount{Namespace: "other", Pod: "web-1"}, false},
		{docker, ErrorCount{Service: "blog", Env: "testing"}, true},
		{docker, ErrorCount{Service: "blog", Env: "production"}, false},
		{docker, ErrorCount{Service: "shop", Env: "testing"}, false},
		{LogSource{Namespace: "shop"}, ErrorCount{Namespace: "shop", Pod: "website-1"}, true},
		{LogSource{Namespace: "shop"}, ErrorCount{Namespace: "other", Pod: "website-1"}, false},
	} {
		if got := c.source.Has(c.count); got != c.want {
			t.Errorf("%+v has %+v = %v", c.source, c.count, got)
		}
	}
}
