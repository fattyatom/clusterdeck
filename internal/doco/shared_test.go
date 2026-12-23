package doco

import (
	"reflect"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func TestSharedApp(t *testing.T) {
	a := App{
		Stack: "prod-shop", Env: "prod", App: "shop", Revision: sha1, DeployedAt: &t0, Health: Degraded,
		Services: []Service{
			{Name: "web", Container: "prod-shop-web-1", Image: "example/shop:2", Role: RoleService, State: "running", Health: "unhealthy"},
			{Name: "init", Container: "prod-shop-init-1", Image: "example/shop:2", Role: RoleOneShot, State: "exited"},
			{Name: "backup", Container: "prod-shop-backup-1", Image: "example/backup:1", Role: RoleJob, State: "exited", ExitCode: 3},
		},
	}
	want := platform.App{
		Platform: "docker", Env: "production", Group: "shop", Name: "prod-shop", Health: "degraded", Revision: sha1, DeployedAt: &t0, ReleasedAs: []string{"docker/prod-shop"},
		Containers: []platform.Container{
			{Name: "prod-shop-web-1", Workload: "web", Role: "service", Images: []string{"example/shop:2"}, State: "running", Health: "degraded"},
			{Name: "prod-shop-init-1", Workload: "init", Role: "one-shot", Images: []string{"example/shop:2"}, State: "exited", Health: "healthy"},
			{Name: "prod-shop-backup-1", Workload: "backup", Role: "job", Images: []string{"example/backup:1"}, State: "exited", Health: "healthy"},
		},
	}
	if got := a.Shared(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if got := (App{Stack: "traefik", App: "traefik"}).Shared(); got.Env != platform.Shared || got.Containers == nil {
		t.Fatalf("without a target = %+v", got)
	}
}
