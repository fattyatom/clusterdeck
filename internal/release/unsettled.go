package release

import "github.com/fattyatom/clusterdeck/internal/kube"

// unsettledRows lists the applications Argo CD reports as not synced or not
// healthy; a suspended one is parked on purpose. view holds the releases, newest first: an application whose newest
// release is under way or in trouble is left out, as that release says why.
func unsettledRows(apps []kube.ArgoApplication, view []Release) []Row {
	explained, seen := map[string]bool{}, map[string]bool{}
	for _, rel := range view {
		if !seen[rel.Application] {
			seen[rel.Application] = true
			explained[rel.Application] = rel.State.Active() || rel.State == StateBlocked || rel.State == StateFailed
		}
	}
	rows := []Row{}
	for _, a := range apps {
		wait := ""
		switch {
		case a.OperationPhase == "Running" || (a.Sync != "" && a.Sync != "Synced"):
			wait = WaitSync
		case a.Health != "" && a.Health != "Healthy" && a.Health != "Suspended":
			wait = WaitHealth
		}
		if wait == "" || explained[a.Name] {
			continue
		}
		app, env := Identify(a)
		rows = append(rows, Row{
			App: app, Env: env, Kind: KindSync, To: ShortSHA(a.Revision), Health: a.Health,
			Argo:      &Argo{Namespace: a.Namespace, Application: a.Name, Sync: a.Sync, Health: a.Health, Revision: a.Revision},
			WaitingOn: wait, Since: a.Changed,
		})
	}
	return rows
}
