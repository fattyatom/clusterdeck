package inflight

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/release"
)

var ErrNotConfigured = errors.New("the In flight view needs INFLIGHT_REPO and GitHub credentials")

type Report struct {
	Rows         []release.Row `json:"rows"`
	Notices      []string      `json:"notices"`
	GeneratedAt  time.Time     `json:"generated_at"`
	SoakSeconds  int64         `json:"soak_seconds"`
	WatchSeconds int64         `json:"watch_seconds"`
}

type Service struct {
	Promotions *release.Promotions
	Argo       release.ArgoLister
}

func (s *Service) Report(ctx context.Context) (*Report, error) {
	if s == nil || !s.Promotions.Configured() {
		return nil, ErrNotConfigured
	}
	var apps []kube.ArgoApplication
	var notices []string
	if s.Argo != nil {
		var err error
		if apps, err = s.Argo.ArgoApplications(ctx); err != nil {
			notices = append(notices, "Argo CD Applications could not be read: "+err.Error())
		}
	}
	prs := s.Promotions.Rows(ctx, apps)
	rep := &Report{
		Rows: []release.Row{}, Notices: append([]string{}, append(notices, prs.Notices...)...), GeneratedAt: prs.At,
		SoakSeconds: int64(s.Promotions.Soak / time.Second), WatchSeconds: int64(s.Promotions.Watch / time.Second),
	}
	rep.Rows = append(rep.Rows, prs.Open...)
	rep.Rows = append(rep.Rows, prs.Merged...)
	rep.Rows = append(rep.Rows, argoRows(apps)...)
	sortRows(rep.Rows)
	return rep, nil
}

func sortRows(rows []release.Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i].Since, rows[j].Since
		switch {
		case a == nil && b == nil:
			return rows[i].PR > rows[j].PR
		case a == nil:
			return false
		case b == nil:
			return true
		}
		return a.After(*b)
	})
}

func argoRows(apps []kube.ArgoApplication) []release.Row {
	var rows []release.Row
	for _, a := range apps {
		wait := ""
		switch {
		case a.OperationPhase == "Running" || (a.Sync != "" && a.Sync != "Synced"):
			wait = release.WaitSync
		case a.Health != "" && a.Health != "Healthy":
			wait = release.WaitHealth
		}
		if wait == "" {
			continue
		}
		env, app := "production", a.Name
		if base, ok := strings.CutSuffix(a.Name, "-testing"); ok {
			env, app = "testing", base
		}
		rows = append(rows, release.Row{
			App: app, Env: env, Kind: release.KindSync, To: release.ShortSHA(a.Revision),
			Health: a.Health, CI: "",
			Argo:      &release.Argo{Application: a.Name, Sync: a.Sync, Health: a.Health, Revision: a.Revision},
			WaitingOn: wait, Since: a.Changed,
		})
	}
	return rows
}
