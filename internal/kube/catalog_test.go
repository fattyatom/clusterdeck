package kube

import (
	"reflect"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func placed(env, group, namespace, name string) App {
	return App{Env: env, Group: group, Namespace: namespace, Name: name, Healthy: true,
		Workloads: []Workload{{Ready: 1, Desired: 1, Pods: []PodInfo{{Name: name + "-1"}}}}}
}

func keys(e Environment) (out []string) {
	for _, g := range e.Groups {
		out = append(out, g.Key)
	}
	return out
}

func TestCatalogOrdersEnvironmentsAndApplications(t *testing.T) {
	got := Catalog([]App{
		placed("platform", "argocd", "argocd", "server"), placed("production", "shop", "shop", "web"), placed("lab", "blog", "blog-lab", "web"),
		placed("testing", "shop", "shop-testing", "web"), placed("testing", "blog", "blog-testing", "web"), placed("dev", "shop", "shop-dev", "web"),
	}, []ScheduledJob{}, []RestoreTemplate{})
	var ids []string
	for _, e := range got {
		ids = append(ids, e.ID)
	}
	if want := []string{"testing", "dev", "production", "lab", "platform"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("environments = %v, want %v", ids, want)
	}
	if want := []string{"blog", "shop"}; !reflect.DeepEqual(keys(got[0]), want) {
		t.Errorf("testing = %v, want %v", keys(got[0]), want)
	}
	if got := Catalog(nil, nil, nil); got == nil || len(got) != 0 {
		t.Errorf("nothing = %#v, want an empty list", got)
	}
}

func TestCatalogAddsUpAnApplication(t *testing.T) {
	argo := ArgoStatus{Application: "shop", Namespace: "argocd"}
	web, worker, tools := placed("production", "shop", "shop", "web"), placed("production", "shop", "shop", "worker"), placed("production", "shop", "a-shop", "tools")
	web.Argo, worker.Argo, tools.Argo = []ArgoStatus{argo}, []ArgoStatus{argo}, []ArgoStatus{{Application: "a-tools", Namespace: "argocd"}}
	worker.Healthy, worker.Restarts, worker.Workloads[0].Ready = false, 3, 0
	calm := placed("production", "blog", "blog", "web")
	restarted := placed("production", "photos", "photos", "web")
	restarted.Restarts = 2

	env := Catalog([]App{tools, web, worker, calm, restarted}, []ScheduledJob{}, []RestoreTemplate{{Namespace: "shop", Name: "db"}, {Namespace: "blog", Name: "db"}})[0]
	if env.Unhealthy != 1 || env.Pods != 5 || env.BackupProblems != 0 {
		t.Errorf("environment = %+v", env)
	}
	blog, photos, shop := env.Groups[0], env.Groups[1], env.Groups[2]
	if !reflect.DeepEqual(shop.Namespaces, []string{"a-shop", "shop"}) || shop.Unhealthy != 1 || shop.Restarts != 3 || shop.Ready != 2 || shop.Desired != 3 || shop.Pods != 3 || len(shop.Apps) != 3 {
		t.Errorf("shop = %+v", shop)
	}
	if len(shop.Argo) != 2 || shop.Argo[0].Application != "a-tools" || shop.Argo[1] != argo {
		t.Errorf("an application of Argo CD that several apps share is listed once: %+v", shop.Argo)
	}
	if len(shop.Templates) != 1 || shop.Templates[0].Namespace != "shop" {
		t.Errorf("templates = %+v", shop.Templates)
	}
	for name, tc := range map[string]struct {
		g    Group
		text string
		tone platform.Tone
	}{"healthy": {blog, "healthy", "good"}, "restarted": {photos, "healthy", "warn"}, "unhealthy": {shop, "unhealthy", "bad"}} {
		if tc.g.Status.Text != tc.text || tc.g.Tone != tc.tone {
			t.Errorf("%s: %v, %s, want %s, %s", name, tc.g.Status, tc.g.Tone, tc.text, tc.tone)
		}
	}
}

func TestAnApplicationCanBeActedOnWhenOneOfItsAppsCan(t *testing.T) {
	web, worker := placed("production", "shop", "shop", "web"), placed("production", "shop", "shop-jobs", "worker")
	if g := Catalog([]App{web, worker}, nil, nil)[0].Groups[0]; g.CanAct {
		t.Error("none of its apps can be acted on, but the application says yes")
	}
	web.CanAct = true
	if g := Catalog([]App{web, worker}, nil, nil)[0].Groups[0]; !g.CanAct {
		t.Error("one of its apps can be acted on, but the application says no")
	}
}

func TestCatalogShowsTheWorstBackup(t *testing.T) {
	for name, tc := range map[string]struct {
		states  []string
		want    string
		problem bool
	}{
		"ok":                      {[]string{"ok"}, "ok", false},
		"one runs":                {[]string{"running", "ok"}, "running", false},
		"pending":                 {[]string{"running", "pending"}, "pending", true},
		"suspended":               {[]string{"suspended", "pending"}, "suspended", true},
		"unknown":                 {[]string{"unknown", "suspended"}, "unknown", true},
		"stale":                   {[]string{"unknown", "stale", "ok"}, "stale", true},
		"never":                   {[]string{"never", "stale"}, "never", true},
		"failed is the worst one": {[]string{"ok", "failed", "never"}, "failed", true},
	} {
		jobs := []ScheduledJob{{Namespace: "blog", Health: "failed"}}
		for _, s := range tc.states {
			jobs = append(jobs, ScheduledJob{Namespace: "shop", Health: s})
		}
		env := Catalog([]App{placed("production", "shop", "shop", "web")}, jobs, nil)[0]
		g := env.Groups[0]
		if g.Backup == nil || *g.Backup != toned(tc.want) || g.BackupProblem != tc.problem || (env.BackupProblems == 1) != tc.problem || len(g.Jobs) != len(tc.states) {
			t.Errorf("%s: %v, problem %v, %d jobs", name, g.Backup, g.BackupProblem, len(g.Jobs))
		}
	}
}

func TestCatalogTellsNoBackupsFromUnreadOnes(t *testing.T) {
	apps := []App{placed("production", "shop", "shop", "web")}
	if g := Catalog(apps, []ScheduledJob{}, []RestoreTemplate{})[0].Groups[0]; g.Backup != nil || g.Jobs == nil || g.Templates == nil {
		t.Errorf("no backups: %+v", g)
	}
	if g := Catalog(apps, nil, nil)[0].Groups[0]; g.Backup == nil || g.Backup.Text != "unknown" || g.BackupProblem || g.Jobs != nil || g.Templates != nil {
		t.Errorf("not read: %+v", g)
	}
}
