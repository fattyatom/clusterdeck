# Design

## The gap it fills

A GitOps cluster already has a deploy engine and its UI (Argo CD or Flux),
and usually a telemetry stack (SigNoz, Prometheus and Grafana). What it lacks
is the page Coolify and Dokploy give you for free: "is everything up, how
busy are the nodes, did last night's backups run, restore that one." On a
plain cluster those answers are spread over `kubectl get cronjobs`, the
telemetry UI and a runbook.

clusterdeck is that page and nothing else. Three rules keep it small:

1. **It never deploys.** Git and the GitOps controller own desired state.
   Anything clusterdeck changes is a new Job (backup, restore), the
   `restartedAt` annotation that `kubectl rollout restart` and Argo CD's own
   restart action write, or a rollback to a pod template the cluster already
   ran. It refuses a rollback the GitOps controller would undo. In git it only
   writes rollbacks, and merges one only when a person confirmed it.
2. **It stores release records and nothing else.** No database, no PVC. State
   comes from the Kubernetes API, and optionally a metrics backend and doco-cd. The one
   exception is a ConfigMap per release in its own namespace, because Argo CD
   keeps only its last few syncs and not how they went. Losing them loses
   history, never the ability to run: git stays the audit trail.
3. **Conventions are labels.** Backups are CronJobs, restores are Job
   templates in ConfigMaps. Any cluster can adopt them, and a cluster without
   them still gets the Overview, Apps and Load tabs.

## Where to run it

| | On the cluster | Off the cluster (a VM or a PaaS such as Dokploy) |
|---|---|---|
| Credentials | An in-cluster ServiceAccount; the token never leaves the cluster | A kubeconfig token for the cluster stored on another machine |
| Control-plane exposure | None beyond the ingress for the UI | The Kubernetes API must be reachable from that machine |
| When the cluster is down | Down too | Up, but can only say "API unreachable"; restores still need the cluster |
| Running backups and restores | Jobs run next to the data they mount | Same Jobs, created over a longer and more fragile path |
| Managed by | The same GitOps flow as every other app | A second deploy system |
| Blast radius if compromised | Bounded by its RBAC (read, plus Job create in chosen namespaces) | Same RBAC, plus whatever else that machine can reach |

**Recommendation: run it on the cluster**, read-only by default, actions
limited to the namespaces whose backups it manages, behind an auth proxy, and
LAN-only or behind an identity-aware tunnel.

The usual argument for off-cluster is "I need it when the cluster is broken".
That is the job of the telemetry and uptime stack, which should already run
outside the cluster and alert on its own. During a cluster outage the
dashboard cannot fix anything anyway: restores are Jobs, and Jobs need the
cluster. The break-glass path stays `kubectl`.

## Build or adopt

| Tool | Strong at | Why it is not this |
|---|---|---|
| Headlamp (the Kubernetes project's recommended UI since the official Dashboard was archived) | Generic resource browsing, plugins, OIDC | Resource-centric. It has no notion of backup health or restore templates; you would write a plugin for both. A good companion to clusterdeck. |
| Argo CD UI | Sync, health, resource tree, logs, restart | Per Application. It shows nothing about backups and has no cluster-wide load history. clusterdeck shows Argo CD status and leaves syncing to it. |
| Rancher | Multi-cluster management | Heavy (its own agents, CRDs, auth), and it wants to own the cluster. |
| Portainer | Docker and Kubernetes management | Deploy-centric; overlaps with GitOps. |
| Kubero, Devtron and other Kubernetes PaaS tools | Build and deploy from git | They are the deploy engine, which competes with Argo CD or Flux. |

## Security model

- Read access is cluster-wide: nodes, namespaces, pods, pod logs, events,
  ConfigMaps, workloads, Jobs, CronJobs, node metrics, Argo CD Applications.
  Never Secrets. Pod logs and ConfigMaps can still hold sensitive values, so
  treat access to the UI like access to `kubectl` with the `view` role.
- A GitHub token, when configured, can write to every repository it is
  granted. Scope it to the repositories your Applications use and protect
  their target branches.
- With the rollback service, that write access is out of clusterdeck's reach.
  The service does not trust clusterdeck: it takes names and versions from it,
  never a path, a branch or content, and looks up the rest in Argo CD, or for a
  Docker app in doco-cd's deployment file in git. That holds
  only while clusterdeck cannot edit an Application's source and history, which
  takes an admission policy when it may ask for syncs. The service cannot tell
  whether a person really asked, so a clusterdeck that was taken over can still
  roll an app back to a version it recently ran, or a Docker app to one of the last
  10 versions of its folder. It can also ask the restore step of a Docker app for a
  backup, by time only. The step finds the backup itself, saves the current data
  first, and leaves the app stopped when there is no such backup. The limits bound how often.
- Write access exists only when `actions.enabled` is true: `create` on Jobs
  and Events, `patch` on Deployments, StatefulSets and DaemonSets, and
  `update` on Deployments (rollback), cluster-wide or only in
  `actions.namespaces`.
- With releases on, clusterdeck may also create, update and delete ConfigMaps in
  its own namespace, and only there. RBAC cannot limit `create` by name, so this
  covers every ConfigMap in that namespace; an admission policy on the
  `release-` prefix closes that.
- Creating a Job in a namespace means running a pod with that namespace's
  service accounts and Secrets. That is why clusterdeck only runs a Job that
  someone has already declared: a CronJob carrying the backup label, or a
  ConfigMap carrying the restore-template label. Whoever can write those
  objects decides what clusterdeck may run, so keep them in git.
- Identity comes from clusterdeck's own OpenID Connect login, or from a
  header set by an authenticating proxy. With the header, enable the
  NetworkPolicy so nothing else can reach the pod and forge it. With OIDC
  login the header is ignored, and the session cookie is only as safe as
  `SESSION_SECRET` and TLS on the route.
- Actions need an identified user and a same-origin request header, and are
  logged as JSON (`"msg":"action"`) with the user, path and result.

## Rollback and GitOps

A rollback in the cluster and a rollback in git are different things. With
Argo CD self-heal on, only the second one sticks, so for those apps
clusterdeck opens a pull request instead.

It restores the Application's path to its state at an earlier synced commit,
rather than reverting individual commits. That is what "go back to what was
running" means, and it works the same whether the commits since were merges,
squashes or several unrelated changes. Files outside the path are left alone
and listed, because a shared base usually serves other environments too.

Automatic mode on a Deployment only opens the pull request, and merging it stays a human
decision. On the Releases page that decision is typing the app's name: clusterdeck then
merges the pull request it just opened, pinned to the commit it wrote. A second
approval on GitHub would only slow down an outage. Branch protection still
applies, and a rollback that leaves changed shared files behind waits for a look.

Restoring data loses what was written since the snapshot, so it is part of the same
confirmation, and only offered when the snapshot is known to be
from before the releases being undone. The restore itself is the app's own hook
Job, asked for in git: clusterdeck never touches a volume.

Merging without a person is for testing only, where a wrong rollback costs little and a
broken app blocks what is to be promoted. It is a list of apps on both sides, so taking over
clusterdeck does not widen it, and the code that merges refuses any folder not named
`testing` whatever the lists say. It goes back only to a version that is known to have run
well, and once a day per app: a rollback that does not help points to a cause a second one
would not repair. When in doubt it does nothing and says why.

## Not yet

- Scaling an app down before a restore and back up after it. Today a
  template's description has to tell the operator to do it.
- Listing backup files to pick from. Today `DUMP`-style parameters are typed
  in. Listing needs a read-only mount of the backup volume, or a small
  sidecar that serves the listing.
- Velero and CloudNativePG `Backup` resources as backup sources, beside
  CronJobs.
- Rollback for StatefulSets and DaemonSets (ControllerRevisions).
- Health from telemetry (error rate or latency in SigNoz) as an auto-rollback
  signal, beside pod state.
