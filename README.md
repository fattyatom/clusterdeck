# clusterdeck

A small, self-hosted dashboard for a Kubernetes or k3s cluster. It covers the
parts a GitOps setup leaves without a page: **how loaded the cluster is, which
apps are unhealthy, how each rollout went, whether the backups ran, and
guarded buttons to roll back or restore**.

clusterdeck is not a deploy tool. Argo CD, Flux or `kubectl apply` stay in
charge of what runs. clusterdeck reads the cluster, runs a few Jobs, and rolls
a Deployment back in the cluster only where your GitOps controller will not
undo it. Where it would, the rollback is a pull request.

| Tab | What it shows | Where the data comes from |
|---|---|---|
| Overview | Nodes ready, pod phases, and recent warning events. **Dismiss** hides one in your browser until it happens again | Kubernetes API |
| Apps | A sidebar per environment (Testing, Production, Platform) listing each application by name. An application's page has its Argo CD sync and health with **Deploy**, every workload and pod with state, restarts, age and node, each with a page of its own, **Restart** per pod, **Rolling restart** per workload and **Restart all**, and its namespace's backups with **Run now** and **Restore**. Its page also has the warning events about anything of it, the CPU and memory of its containers over time (SigNoz or Prometheus), and [the logs of the whole app](#logs). An app that [doco-cd](https://github.com/kimdre/doco-cd) deploys has the same page, with its health, commit, services and jobs, and **Roll back** to an earlier version, a backup of its data, or both, by pull request | Kubernetes API, Argo CD `Application`s (optional), backup CronJobs, doco-cd (optional) |
| App → Releases | Every release of the application in testing and production, side by side: what was merged, by whom, and a timeline of what Argo CD did with it. Below it, per Deployment: a Synced → Rolled out → Available → Healthy pipeline, the last 10 revisions with their images, Argo CD sync history with a **rollback pull request** to any earlier one | Release records (below), Deployments, ReplicaSets, pods, Argo CD `Application`s |
| Containers | Every pod and every container of a Docker app in one list to sort and filter: state, restarts, age, node, images, CPU and memory of a pod, and **Restart** for the pods of an app. A click on a row opens the page of the container, with a link to its app, its warning events, its CPU and memory over time and its [logs](#logs) | Kubernetes API, metrics-server (optional), doco-cd (optional) |
| Activity | Releases under way or in trouble, Argo CD applications not synced or not healthy, promotion and rollback pull requests that have not reached the cluster with what each waits on, everything released in the last day, and doco-cd's newest deployment run and those that failed, for both environments | Release records (below), GitHub (optional), doco-cd (optional) |
| Tasks | Every backup and restore-check CronJob, and every scheduled job of a Docker app, in one list to sort and filter: health, last run and success, next run. For a CronJob also its last 5 runs and **Run now** | CronJobs and Jobs you label, doco-cd (optional) |
| Restore | Restore templates with typed parameters and a typed confirmation | ConfigMaps you label |
| Infra | Each node with its readiness, version, pressure and CPU and memory now, the machines around the cluster (Docker hosts, hypervisors, VMs), and graphs of CPU, memory and restarts by node and namespace over 1h to 7d, or the part of it you drag over; a graph's details link to the containers behind each line | Kubernetes API, metrics-server, SigNoz or Prometheus (optional) |

Actions (Run now, Restore, Deploy, Restart pod, Rolling restart, Roll back) are **off by default**. When they
are on, every action is logged as JSON with the user who asked.

## Install

```bash
helm install clusterdeck deploy/helm/clusterdeck -n clusterdeck --create-namespace
kubectl -n clusterdeck port-forward svc/clusterdeck 8080:80
```

This is read-only and anonymous, which is fine behind a port-forward. Before
exposing it, give it an identity: either its own OpenID Connect login, or an
authenticating proxy in front of it.

### OpenID Connect login

Register clusterdeck as a confidential client with your identity provider
(Pocket ID, Authelia, Keycloak, Dex, ...), with the redirect URL
`https://<your host>/auth/callback`, and put the client secret in a Secret:

```yaml
auth:
  allowedUsers: [you@example.com]
  oidc:
    issuerURL: https://id.example.com
    clientID: clusterdeck
    redirectURL: https://deck.example.com/auth/callback
    existingSecret: clusterdeck-oidc
    clientSecretKey: client-secret
```

clusterdeck runs the authorization code flow with PKCE, checks the ID token's
signature, issuer, audience, expiry and nonce, and keeps the user in a signed,
`HttpOnly`, `SameSite=Lax` session cookie. The session slides: each visit extends it, and it ends after
`SESSION_TTL` (7 days) without use or `SESSION_MAX_AGE` (30 days) after sign-in.
The user is the `email` claim (`auth.oidc.userClaim`), and an email the
provider marks unverified is refused. Every page and API call then needs a
session; `/healthz` does not.

The cookie is signed with `SESSION_SECRET` (at least 32 characters, from
`auth.oidc.sessionSecretKey`). Without one, each start picks a random key, so
a restart signs everyone out; with single sign-on at the provider that only
costs a redirect.

### Authenticating proxy

Or put it behind oauth2-proxy, Pomerium, Authelia, Traefik forward-auth, ...
and tell clusterdeck which header carries the user:

```yaml
auth:
  header: X-Forwarded-Email
  allowedUsers: [you@example.com]
networkPolicy:
  enabled: true
  ingressFromNamespaces: [ingress-nginx]
```

The NetworkPolicy matters: clusterdeck trusts the header, so only the proxy may
reach the pod. Then turn actions on, ideally only for the namespaces whose
backups you want to run:

```yaml
actions:
  enabled: true
  namespaces: [shop, photos]
```

### View-only users

`auth.viewOnlyUsers` lists users who may sign in and see everything, pod logs
included, but run no action: the page offers none and the server refuses them.
They don't need to be in `allowedUsers`, and a user on both lists is view-only.
The list restricts nobody else: with `allowedUsers` empty, everyone the
provider lets in can still act.

```yaml
auth:
  allowedUsers: [you@example.com]
  viewOnlyUsers: [monitor@example.com]
```

## Labels (the whole contract)

| Object | Label | Optional annotations |
|---|---|---|
| Backup CronJob | `clusterdeck.io/role: backup` | `clusterdeck.io/description`, `clusterdeck.io/app` |
| Restore-check CronJob | `clusterdeck.io/role: restore-check` | same |
| Restore template ConfigMap | `clusterdeck.io/role: restore-template` | `clusterdeck.io/params` (comma-separated env names a user may set), `clusterdeck.io/description`, `clusterdeck.io/app` |

The selectors are configurable (`selectors.*` in the chart), so an existing
label such as `app.kubernetes.io/component=backup` works too.

A restore template is a ConfigMap whose `job.yaml` key holds a `batch/v1` Job.
**Restore** creates that Job in the template's own namespace, with the declared
parameters set as env vars on every container. clusterdeck refuses templates
that use host namespaces, hostPath volumes or privileged containers, refuses
undeclared parameters, and only accepts parameter values made of
`A-Z a-z 0-9 . _ : @ + = -` (no `..`). See `examples/`.

Keeping the Job inside a ConfigMap means your GitOps tool syncs the template,
never the destructive Job itself.

## Apps: environments and actions

The Apps tab sorts every app into an environment by its namespace:

- a suffix names it: `shop-testing` and `shop-test` are Testing, `shop-prod`
  is Production, `shop-staging` is Staging;
- an unsuffixed namespace is Production when the same application (its
  `app.kubernetes.io/part-of`, or else the namespace without the suffix) also
  runs in a suffixed one, so `shop` next to `shop-testing` is Production;
- anything else (`argocd`, `cert-manager`, ...) is Platform.

Testing and Production are the two tabs at the top of the sidebar; Platform
and any other environment sit under them. The sidebar lists applications by
name, each with a health dot, its ready count and a flag when its backups are
not healthy. An application page links to the same application in its other
environments.

On an application page, each button acts only where actions are allowed
(`actions.namespaces`; the page says when it is read-only):

| Button | What it does | RBAC |
|---|---|---|
| Deploy | Asks Argo CD to sync the Application to the revision it tracks, like `argocd app sync` without prune; refused while an operation is queued or running, or when the Application's destination namespace is outside `actions.namespaces` | `patch` on `applications.argoproj.io` in `actions.argoSync.namespace` (default `argocd`), limited to `actions.argoSync.applications` when set |
| Restart (pod) | Deletes the pod so its controller starts a new one; refused for a pod without a controller | `delete` on `pods` |
| Rolling restart, Restart all | Sets `kubectl.kubernetes.io/restartedAt` on one or every workload | `patch` on Deployments, StatefulSets, DaemonSets |
| Run now, Restore | As on the Tasks tab, for this namespace's CronJobs and templates | `create` on Jobs |

## Logs

The **Logs** of an app's page have the lines of all its containers, those that are gone
included, its errors and warnings over time, and the fields of each line. It
needs `metrics.provider: signoz`, and finds the lines by the OpenTelemetry names
of where they come from: `k8s.namespace.name` and `k8s.pod.name` for an app on
Kubernetes, `service.name` (the app) and `deployment.environment` (its
environment) for one on Docker. `GET /api/apps/{env}/{app}/logs` takes `range`
or `from` and `to` (milliseconds), `level` (`warn` or `error`) and `q`, and
answers with the newest 500 lines. A line without a severity gets its level from
its text. `GET /api/containers/{ns}/{name}/logs` takes the same for one pod, also when
it is gone. The lines of Docker do not name their container, so the page of one
there shows those of its app.

**From the pod**, on the page of a pod, works without SigNoz: it follows what the pod
writes now and shows what its previous container wrote. It asks the server for `GET /api/pods/{ns}/{pod}/logs` with
`container`, `tail` (1-5000, default 500), `since` and `until` (RFC 3339),
`level` (any of `debug,info,warn,error,unknown`), `q` (a case-insensitive
substring) and `previous=true`. `since` goes to the Kubernetes API; the rest is
applied by clusterdeck on up to the last 20,000 lines (8 MiB), so the browser
only receives what matches. The severity comes from JSON fields (`level`,
`severity`, ...), logfmt `level=`, klog prefixes or a leading `INFO`/`WARN`/...
word; indented lines such as stack frames take the level of the line above.

## Rollouts and rollback

Each Deployment of an app gets a pipeline:

| Stage | Done when | Fails when |
|---|---|---|
| Synced (Argo CD) or Applied | Argo CD reports `Synced` | |
| Rolled out | Every replica runs the newest revision | The progress deadline passes, or a new pod is in `CrashLoopBackOff`, `ImagePullBackOff`, `ErrImagePull`, `CreateContainerConfigError`, `CreateContainerError` or `InvalidImageName` |
| Available | Every replica is available | the rollout failed |
| Healthy | No new pod has a problem, and Argo CD (if any) reports `Healthy` | a new pod has one of the problems above |

Every rollback goes through git, so clusterdeck never puts an earlier version on the
cluster by itself. A Deployment that no Argo CD Application manages can only be rolled
back with the tool that deployed it.

clusterdeck finds the owning Argo CD Application from the
`argocd.argoproj.io/tracking-id` annotation, then the
`app.kubernetes.io/instance` label, then the Application deploying to the
Deployment's namespace.

### Rollback by pull request

When `gitops.github` is configured, the **Open rollback PR** button on an app's rollouts
goes back to the commit before, and each earlier entry in the Argo CD sync history gets a
**Rollback PR to this** button.

The pull request restores the Application's `spec.source.path` to exactly what
it was at the chosen synced commit: changed files go back, files added since
are deleted, and nothing outside the path changes. It targets the
Application's `targetRevision` branch (the default branch for `HEAD`).
Nothing changes in the cluster until it is merged and Argo CD syncs. Only the
Releases page merges it for you ([Rolling back a release](#rolling-back-a-release)).

Its description lists, each cut at 30 entries with "… and N more":

- **Files restored**: every file under the path that goes back or is deleted.
- **Not reverted**: files outside the path that changed since the chosen
  commit and that the Application can render from. clusterdeck reads the
  path's kustomization at the chosen commit and at the branch head and
  follows `resources`, `components`, `bases`, `patches`, generator `files`
  and the like, recursively and through relative paths such as `../base`. A
  referenced directory without a kustomization counts as a whole; remote
  references are skipped. When the path has no kustomization, or it cannot be
  read, the list falls back to changed files in the path's parent folder and
  its heading says so. GitHub reports at most 300 changed files per
  comparison; the description notes when that limit was hit.
- **Commits since**: commits on the branch after the chosen commit that
  touched the path or one of the files under *Not reverted* (the first 10
  of them), or, in the fallback, the parent folder. Other commits in a
  monorepo are left out.

| Supported | Not supported (the page says why) |
|---|---|
| One git source on github.com, with a `path`, tracking a branch | Several sources, Helm charts from a chart repository, other git hosts, a `targetRevision` that is a tag or commit |

The chosen commit has to be on that branch: a commit that was never merged is refused.

clusterdeck authenticates in one of two ways. Unless a [separate
service](#a-separate-rollback-service) does the writing, either needs, on the
repositories your Applications use, **Contents: read and write** and **Pull
requests: read and write**. clusterdeck only creates branches named
`clusterdeck/rollback-*`, and merges only a pull request a person just confirmed on
the Releases page; protect your target branch if a rollback must have a review.

| Mode | Set | Pull requests and commits show | Notifications |
|---|---|---|---|
| **GitHub App** (preferred) | `GITHUB_APP_ID` + `GITHUB_APP_PRIVATE_KEY` | `<app-slug>[bot]` | native, like Renovate's |
| Token | `GITHUB_TOKEN` (a fine-grained personal access token) | the token's owner | none: GitHub never notifies you about your own activity |

With both set, the App wins. In App mode clusterdeck finds the App's
installation on each target repository, mints a one-hour installation token
scoped to that one repository, caches it, and re-mints it with less than 20
minutes left. Create the App with webhooks off, install it only on the
repositories you roll back, and give it the two permissions above.
`GITHUB_APP_PRIVATE_KEY` is the PEM, the PEM with `\n` escapes, or base64 of
the PEM.

```yaml
gitops:
  github:
    app:
      existingSecret: clusterdeck-github-app
      appIDKey: app-id
      privateKeyKey: private-key
    # or, with a personal access token:
    # existingSecret: clusterdeck-github
    # secretKey: token
```

The pod also needs outbound HTTPS to `api.github.com` (or your
`gitops.github.apiURL`).

RBAC cannot scope a pull request, so with `actions.namespaces` set,
clusterdeck itself refuses a rollback pull request for an Application whose
destination namespace is not in that list.

## Health of a backup

| Health | Meaning |
|---|---|
| ok | The last run succeeded and no scheduled run was missed |
| running | A run is in progress |
| failed | The most recent run failed |
| stale | Two scheduled runs have passed since the last success |
| never | It has existed for two scheduled runs and never succeeded |
| pending | New, has not had the chance to run yet |
| suspended | `spec.suspend: true` |

## Releases and Activity

With `RELEASES_ENV` set, clusterdeck follows every Argo CD `Application` of that
environment and records a **release** each time Argo CD applies a new change to
it, whoever merged it. It looks every 15 seconds, and reads syncs it missed from
Argo CD's sync history.

| State | Meaning |
|---|---|
| backing up | The app's `pre-release-backup` hook Job is running |
| rolling out | Argo CD is applying the change, or did and the app is not healthy yet |
| retrying n/limit | The sync failed and Argo CD is trying again |
| blocked | The sync failed for good. It stays so until a new commit or a manual sync |
| failed | Synced, but Argo CD reports the app `Degraded`, or not healthy after 10 minutes |
| applied | Synced, and Argo CD reports the app healthy. Health checks follow (below) |
| superseded | A newer release replaced it before it finished |
| reverted | A later release rolled it back: a `pin-rollback` or clusterdeck rollback pull request |

- **Environment:** from the folder the Application applies (`<app>/testing`,
  `<app>/production`), else from a `-testing` suffix on its name or namespace, or
  from a folder such as `<app>/testing-jobs` applied by an Application named
  `<app>-testing-jobs`, else production.
- **Who merged it:** with `RELEASES_REPO` and GitHub credentials, clusterdeck
  looks up the newest commit that touched the app's folder or the `base` folder
  beside it, and that commit's pull request. It asks for at most five releases
  per pass, so names fill in over a few minutes after the first start.
- **Argo CD applications:** Activity also lists each one that is not `Synced`, has a
  sync running or is not `Healthy` or `Suspended` (parked on purpose), unless its
  newest release already says so.
- **Order:** releases under way or in trouble come first. A failed one stays there
  until a newer release of the same application has been applied.
- **Pull requests:** Activity answers from memory. When its pull requests are over
  60 seconds old it shows the last ones and reads new ones from GitHub in the
  background, so nothing is read while nobody has the page open.
- **Syncs that changed nothing:** when a sync applies a newer revision but the
  app's newest commit is the same, it is noted on the existing release. A change
  that lives only in a folder shared by several apps is noted this way too.

### Pull requests in Activity

With `RELEASES_REPO` (`owner/name`) and the GitHub token or App above, Activity
lists the promotion and rollback pull requests of that repository:

| Row | From | Waiting on |
|---|---|---|
| Open pull request labelled `pin-promotion`, `pin-rollback` or `folder-promotion` | the `<!-- pin-promoter:{json} -->` footer (`old_tag` → `new_tag`, `path`, `source`, or `mode: folder` with `source_commit`) | `soak` while the bump in the testing file is younger than `SOAK_SECONDS`, then `health` until the `pin-promoter/testing-health` status is green, `CI` until `ci-ok` (or `ci-ok-fallback`) and every other check is green, `human` with the `needs-human` label, else `merge` |
| Merged promotion, not labelled `watch-ok` or `rolled-back` | merged within `WATCH_SECONDS` (plus 15 minutes of grace) | `watch` |
| Merged rollback | until its Argo CD application is `Synced` and `Healthy` | Argo CD |

The soak is the age of the newest commit on `RELEASES_BRANCH` whose diff of the
testing file adds or removes `repo:new_tag` (only `new_tag` in a
`kustomization.yaml`), the same rule as pin-promoter's `bump_age_seconds`.
Applications are matched by name: `<app>` for production, `<app>-<env>`
otherwise, where `<app>` is the folder above `production/` or `testing/` in the
footer's path.

The GitHub App needs **Pull requests: read** and **Contents: read**, and for
the health and CI badges also **Commit statuses: read** and **Actions: read**.
Without the last two the rows stay, the badge shows `?`, and the page
names the missing permission.

### Health checks

With `RELEASES_REPO`, GitHub credentials and `HEALTH_POLICY_PATH`, an applied
release of that repository is watched for 15 minutes in testing or 30 in
production, using the per-app rules in the `policy.json` at that path: error
lines in SigNoz, the Uptime Kuma monitor, a successful run for scheduled jobs,
and the workloads. Each app is keyed by the folder above its `testing/` and
`production/` folders. Without `HEALTH_POLICY_PATH` no release can be verified.
A release applied more than an hour before clusterdeck first saw it is not checked.
A minute when every monitor of the environment was down does not count against a
release, because it points at Uptime Kuma or its network. This needs at least three
other monitors whose `monitor_status` has the environment in `deployment.environment`.
If it covers the end or most of the watch, the release can't be verified.

`policy.json` is pin-promoter's: `apps` maps a folder to its rules, and an app with
`manual` instead of a `slug` is promoted by a person, so a release of it can't be
verified. To check its releases all the same, add the folder to `releases`, which
pin-promoter ignores. The entry replaces the one in `apps` and names all there is
to check besides the rollout, so `{}` checks the rollout alone:

```json
{
  "apps": {"apps/shop": {"manual": "it logs too little to promote it unseen"}},
  "releases": {
    "apps/shop": {"monitor": "{app}-{env}"},
    "apps/photos": {"slug": "photos", "run_proof": "body CONTAINS 'run complete'"},
    "platform/relay": {},
    "platform/routes": {"config_only": "routes to other apps"}
  }
}
```

`slug` alone counts error lines as usual. With `run_proof` the release waits for a
successful run, and error lines count only if `error_filter` says which. A key that
clusterdeck does not know, or one without a value, makes the release unverifiable. `config_only` stands alone and says why
there is no program to watch. If the app does run one that Kubernetes itself knows,
the release can't be verified. clusterdeck can't tell what an operator runs for it,
so use it only where you know that there is nothing. An app in a folder without an environment, like `platform/relay`, is keyed
by that folder.

| Shown as | Meaning | Commit status |
|---|---|---|
| applied · checking | Under watch. A scheduled job can stay here for 26 hours, until it has run | `pending` |
| applied · checks passed | No errors, and up for the whole watch | `success` |
| applied · checks failed | Error lines, downtime, or a workload that broke | `failure` |
| applied · can't be verified | No rules for the app, or no answer from SigNoz. It says nothing about the app | `error` |
| applied · nothing to check | It has only roles, quotas, admission policies or Argo CD applications, which run nothing | `success` |
| applied · config only | Its rule says `config_only`, and it stayed synced and healthy for the whole watch. It is no pass: nothing shows that the configuration works, and an automatic rollback never returns to it | `success` |
| applied · parked | It has Deployments or StatefulSets, all scaled to zero, every CronJob is suspended, and there is no DaemonSet. If some are in a namespace other than the Application's, which is not read, it can't be verified instead | `success` |

A person acts on a verdict, or clusterdeck itself for the apps that are [rolled back
without a person](#rolling-back-without-a-person). It is published on the
merge commit as `clusterdeck/release-<env>`, for information only, and links to
the app's Releases page when `OIDC_REDIRECT_URL` says where that is. When one
commit releases several apps the status is the worst of them. This needs the
GitHub App permission **Commit statuses: write**; without it the pages say so.

### A separate rollback service

A key that can open and merge a rollback can write anything to the repository. To
keep it away from clusterdeck, run `clusterdeck-rollback`, a second program in the
same image, and give clusterdeck itself read-only access. The buttons work as before.
[`examples/rollback-service.yaml`](examples/rollback-service.yaml) has the manifests.

```yaml
gitops:
  github:
    app: {existingSecret: clusterdeck-github-app} # Contents and Pull requests: read-only
  rollbackService:
    url: http://clusterdeck-rollback.clusterdeck-rollback.svc:8080
```

clusterdeck then sends only the application's name, the versions, the snapshot and
who asked, and proves who it is with a Kubernetes token made for this service. The
service reads the rest from Argo CD and refuses a request unless:

- the application is in its Argo CD namespace, deploys to one of `ROLLBACK_NAMESPACES`,
  and comes from `ROLLBACK_REPO` and `ROLLBACK_BRANCH`;
- the version is in the application's Argo CD sync history, its last 10 syncs by
  default, and is a commit of the branch;
- the snapshot is in the application's own backup folder;
- for a Docker app, the stack is in the service's own `DOCO_CD_ROLLBACK_STACKS`, if set, and in its
  `DOCO_CD_DEPLOY_CONFIG`, at the branch's head and at the chosen commit, and the request is to
  merge. Data goes back only for a stack
  with a [restore step](#restoring-the-data-of-a-docker-app), to a time span of at most 3 hours that has passed or
  to before an update in the last 28 days, and never without a person;
- the application had no rollback within 10 minutes, and all of them had fewer than
  6 within an hour;
- for a rollback [without a person](#rolling-back-without-a-person) that is to be merged, the
  app is in `ROLLBACK_AUTO_APPS`, had no rollback within 24 hours, and there were fewer than
  two such rollbacks within an hour.

So an older version than Argo CD lists needs a pull request of your own. Whoever takes
clusterdeck over can still ask for a rollback within these rules, in anyone's name.

To set it up:

1. Create a second GitHub App with **Contents** and **Pull requests: read and write**,
   installed only on that repository, and put its key in the service's namespace. An
   App's key can mint every permission the App has, so the two cannot share one.
2. Deploy the service. Keep its namespace out of `actions.namespaces`, and its Argo CD
   Application out of what clusterdeck may sync. With `actions.argoSync`, keep the
   example's admission policy: without it clusterdeck could rewrite an Application's
   source and history, which the service trusts.
3. Set `gitops.rollbackService.url` and try a rollback in testing.
4. Take the write access to Contents and Pull requests from clusterdeck's own App.
   Only this step removes the risk. Keep **Commit statuses: read and write** if it
   publishes [health checks](#health-checks).

| Variable of the service | Default |
|---|---|
| `ROLLBACK_REPO`, `ROLLBACK_BRANCH` | required, as owner/name; `main` |
| `ROLLBACK_NAMESPACES` | required: the destination namespaces it may roll back |
| `DOCO_CD_DEPLOY_CONFIG` | empty: no Docker app is rolled back; else [doco-cd's deployment file](#rolling-back-a-docker-app) in `ROLLBACK_REPO` |
| `DOCO_CD_ROLLBACK_STACKS` | empty: every stack in that file; else the only ones that may be rolled back, comma-separated |
| `ROLLBACK_AUTO_APPS` | empty: nothing is merged without a person; else the apps that may be, as in `AUTO_ROLLBACK_APPS` |
| `ROLLBACK_CALLER` | required: clusterdeck's account, `system:serviceaccount:<namespace>:<name>` |
| `ROLLBACK_AUDIENCE` | `clusterdeck-rollback`, as in `gitops.rollbackService.audience` |
| `ROLLBACK_APP_INTERVAL`, `ROLLBACK_HOURLY_LIMIT` | `10m`, `6`; counted in memory, so run one replica |
| `ARGOCD_NAMESPACE` | `argocd` |
| `GITHUB_APP_ID`, `GITHUB_APP_PRIVATE_KEY`, `GITHUB_TOKEN`, `GITHUB_API_URL` | as for clusterdeck; the App or the token is required |
| `LISTEN_ADDR`, `KUBECONFIG` | `:8080`, in-cluster config |

### Rolling back a release

The latest release has a **Roll back to …** button when an earlier one ran well:
it was applied, not reverted, and its checks did not fail. "Can't be verified"
counts as having run; the dialog then says it was never confirmed. Only releases of
this clusterdeck's own environment have it, in namespaces where actions are allowed.

Typing `<env>/<app>` is the approval: clusterdeck opens the pull request described
under [Rollback by pull request](#rollback-by-pull-request) and squash-merges it.
It refuses when the releases changed since the dialog opened, when git holds a newer
change to the app, or when another rollback of the app is open. It leaves the pull
request for you to merge when it was already open, when files the app uses outside its
folder also changed, or when GitHub refuses, for example because of a required review.

**Data.** An app with a `pre-release-backup` Job, an Argo CD `Sync` hook in an early
wave, can have its data put back too. The Job logs what it did:

```
clusterdeck.snapshot file=<path> fingerprint=<fp> kind=<release|pre-restore|existing>
clusterdeck.snapshot none fingerprint=<fp>
```

clusterdeck keeps that path on the release and offers the snapshot from before the first
release being undone. When that snapshot is chosen, the pull request also adds
`restore-request.yaml`, and the app's `restore-hook` Job restores it and logs
`clusterdeck.restored releaseId=<id> snapshot=<path>`. Everything written since the
snapshot is lost, and the dialog says how long ago that was. A release rolled back without its
data gets **Restore data…** as soon as it is synced, also while the older version does not
start, until the next release. When it is not known whether a
release changed data without a snapshot, the data is not offered, and the dialog says why.

This needs `RELEASES_REPO`, GitHub credentials that may merge, `ACTIONS_ENABLED`, and read
access to Jobs and pod logs.

### Rolling back without a person

In testing, clusterdeck can also start and merge a rollback itself, for the apps you
name. Production always needs a person: clusterdeck refuses to start with this setting in
any other environment, and only a folder named `testing` is merged without one.

```yaml
actions:
  autoRollback:
    enabled: true
    apps: [shop-testing, docker/testing-wiki] # Argo CD applications, and stacks of doco-cd
```

It needs the [rollback service](#a-separate-rollback-service), which limits how many there
are. The service has a list of its own, `ROLLBACK_AUTO_APPS`, in the same form. An app
that is not on both lists is left to you.

| | Argo CD application | Docker app |
|---|---|---|
| **Counts as failed** | Its health checks failed, or the release failed 5 minutes ago and has not recovered. "Can't be verified" and a sync that was blocked do not count, nor does anything that goes wrong after the checks passed | doco-cd reports it unhealthy for 10 minutes, within an hour of a change to it |
| **Goes back to** | The version the button offers, only if its checks passed | The last version clusterdeck saw run well for 10 minutes since it started. A change that needed no new container leaves the app naming an older commit; when that one cannot be put back, it is the newest change that was deployed for 10 minutes while the app ran well |
| **Data** | Restored when there is a snapshot no older than 2 hours; an older one is left to you | Stays as it is |

It acts within an hour of a failure and of the end of the soak, once: an app that had any rollback within 24 hours is
left alone, and the service allows two automatic rollbacks an hour in total. The pull request
stays open for you in the same cases as with the button. When it does nothing, the release's
timeline or the Docker app's page says why.

### Records

Each release is one ConfigMap, `release-<env>-<app>-<revision>`, labelled
`clusterdeck.io/role=release`, in `RELEASES_NAMESPACE`. The newest 20 per app are
kept. This needs `create`, `update` and `delete` on ConfigMaps in that namespace
(the chart adds the Role with `releases.env`). If a record cannot be written,
the pages keep working from memory and say so.

Run one clusterdeck per environment. Each records its own and reads the other's
records from `RELEASES_PEER_NAMESPACE`, which it never writes.

`GET /api/releases?application=<name>` (repeatable) and `GET /api/activity`
return the same data as JSON.

## Docker apps

With `DOCO_CD_URL` and `DOCO_CD_API_KEY` set, the Apps tab lists what one
doco-cd deploys beside the apps of the cluster, and the Activity tab its runs (written against v0.143.0). clusterdeck only sends it GET requests,
and needs a key with exactly these permissions:

| Permission | Shows |
|---|---|
| `projects:inspect` | the apps; it lets the key read the command, labels and mounts of every Compose project on that host |
| `runs:read` | failed deployments, and the newest run |
| `jobs:read` | the scheduled jobs, on the Tasks tab |

Without one of them its section is replaced by a notice. doco-cd's own error text
can quote a secret, so clusterdeck shows a reason in its own words, or points to
doco-cd's log. Everyone who can open clusterdeck can see all of this.
`GET /api/apps` and `GET /api/activity` return the same data as JSON.

### Health checks of a Docker app

With `RELEASES_ENV`, `HEALTH_POLICY_PATH` and `DOCO_CD_DEPLOY_CONFIG` set, a new version of each Docker app of that
environment is watched like a [release](#health-checks), by the same rules in `policy.json`. The app's
page then says "checks passed", "checks failed" or "can't be verified", and lists the checks. An app is keyed by the
folder above the `testing` or `production` one that is its `working_dir`, or by its `working_dir` itself.

- **It only reports.** No rollback starts because of it, and it sets no commit status. A failure is also logged once
  at level `ERROR`, as "a Docker app failed its checks after a deployment", so that an alert can find it.
  If you check clusterdeck itself by its error lines and let it roll back, leave this line out of its rule.
- It fails on error lines, downtime, or when the app was unhealthy, or its deployment failed, for 10 minutes. Shorter trouble is left to restarts and doco-cd's own retries. An app
  has recovered after 2 healthy minutes, and time in which nobody could look hardly counts.
- It passes only when doco-cd also said that it finished the deployment, so its key needs `runs:read`. Without that, or when
  doco-cd restarted and has not deployed since, the result is "can't be verified". A run covers every app of the
  deployment file, so while another app in it fails, that is also what this one gets.
- A version is the commit doco-cd put on the newest container. A change that needs no new container is not watched, nor is one
  deployed more than an hour before clusterdeck first saw it.
- Only the version that runs has a result. It is kept in the ConfigMap `release-<env>-docker-checks` in `RELEASES_NAMESPACE`, and
  the clusterdeck of the other environment shows it too.

### Rolling back a Docker app

With `DOCO_CD_DEPLOY_CONFIG` set to doco-cd's deployment file in `RELEASES_REPO`, such as
`.doco-cd.testing.yml`, every stack in that file gets a **Roll back…** button on its app's page. It lists the
last 10 commits that changed the stack's `working_dir`, with their images. Typing the
stack's name is the approval: clusterdeck opens a pull request that puts the folder back to
the chosen commit, and squash-merges it. doco-cd then deploys it like any other change;
clusterdeck sends doco-cd nothing.

- **The data stays as it is**, unless you [choose a backup](#restoring-the-data-of-a-docker-app).
  An older version may not be able to read data that a newer one changed, and the dialog says so.
- **Left for you to merge:** when the stack's entry in the deployment file changed since, when
  a file it uses outside its folder did (`extends`, `include`, `env_file`, mounts, `build` and
  the like), or when its Compose files can't be followed, for example a path with a variable.
- **Refused:** when git has a newer change than the list showed, and for a version
  that is not one of the last 10, or from before the stack was in the deployment file or in this folder.
- **No button:** for a stack that shares its folder with another, or with a `repository_url`, another `reference`, or no `working_dir`.

It needs `ACTIONS_ENABLED`, and GitHub credentials that may merge or a [rollback
service](#a-separate-rollback-service) with the same `DOCO_CD_DEPLOY_CONFIG`.
`ACTIONS_NAMESPACES` does not limit it: the file does, so give each environment a file of its own.
To offer it for some stacks in the file only, list them in `DOCO_CD_ROLLBACK_STACKS`, for both
clusterdeck and the service. Leave out what your deployments depend on, such as doco-cd itself or
the proxy in front of it: if that stops working, doco-cd can't deploy the way back.

### Restoring the data of a Docker app

For a stack that has a file `restore-request.env` in its `working_dir`, going back to an earlier
version also brings back the data from just before that version was updated. The dialog says so, and
offers to keep the data instead, or to use one of the last 3 scheduled backups, also without
changing the version. Each backup shows the version that git had by then, and the dialog warns when
that is newer than the version to go back to. clusterdeck writes the
choice to that file in the same pull request, and the stack's own restore step does the
work during the deployment. clusterdeck needs no access to the backups or the host.

```yaml
services:
  app:
    label_file: restore-request.env   # a new request changes a label, so Compose stops the app first
    depends_on: {restore: {condition: service_completed_successfully}}
  backup:
    labels:
      clusterdeck.io/role: backup     # the runs of this job are the backups to choose from
      cd.doco.job.enabled: "true"
      cd.doco.job.schedule: "0 */6 * * *"
      cd.doco.job.execution_mode: one_off
  restore:                            # yours: carries out the request or copies the data, then exits 0
    env_file: restore-request.env
    restart: "no"
```

Start with a `restore-request.env` that has only a comment. A request looks like this:

```sh
RESTORE_ID=20260102T031500Z
RESTORE_AFTER=2026-01-02T00:00:00Z    # the backup job ran between these two
RESTORE_BEFORE=2026-01-02T00:01:10Z
RESTORE_REQUESTED_AT=2026-01-02T03:15:00Z
```

For the data from before an update it has `RESTORE_BEFORE_UPDATE` instead of `RESTORE_AFTER` and
`RESTORE_BEFORE`: the time of the commit that replaced the chosen version.

Compose runs the step on every deployment, and the request stays in the file. So the step must:

- without a new request, copy the data. Compose has stopped the old version by then. Keep each copy for 30 days;
- for `RESTORE_BEFORE_UPDATE`, use the first copy made since then, also one saved by a restore. A later one can hold
  data that the new version changed already. Refuse a time more than 30 days ago;
- carry out each `RESTORE_ID` once: remember it next to the data;
- ignore a request whose `RESTORE_REQUESTED_AT` is older than a day, so that a pull request
  merged much later replaces nothing;
- save the current data before it replaces it, and fail before it changes anything when it can't
  find the backup. The app stays stopped after a failure, until you choose another backup or
  revert the pull request.

The backup job must run in `one_off` mode, because only then does doco-cd's "succeeded" mean
that it finished. The list comes from the runs doco-cd remembers. It forgets them when it
restarts, so the list is empty until the next backup. Keep at least 4 backups.

A version from before the stack had this file can't bring the data back too, and the dialog
says so. The copy from before an update is offered for 28 days. A rollback without data leaves the request in the file as it is, so it never repeats an old one.

## Metrics

| `metrics.provider` | Needs | Metrics used |
|---|---|---|
| `none` | nothing | Infra still shows live usage from metrics-server |
| `signoz` | `url`, an API key Secret, optional `filter` | the OpenTelemetry `kubeletstats` and `k8s_cluster` receivers: `k8s.node.cpu.usage`, `k8s.node.memory.working_set`, `k8s.pod.cpu.usage`, `k8s.pod.memory.working_set`, `k8s.container.restarts` |
| `prometheus` | `url` | node-exporter, cAdvisor and kube-state-metrics series |

Use a SigNoz key with the Viewer role; clusterdeck only queries.

With SigNoz, Infra also lists the machines whose metrics it finds there, and leaves the list out
when there are none. `filter` does not apply to it, since it picks the cluster:

- **Hosts**, except the nodes of a cluster: the OpenTelemetry `hostmetrics` receiver
  (`system.cpu.time`, `system.cpu.logical.count`, `system.memory.usage`, `system.filesystem.usage` of `/`).
  A host with `container.cpu.utilization`, from the `docker_stats` receiver, is a Docker host.
- **Hypervisors and VMs** of Proxmox VE, except templates: `prometheus-pve-exporter` (`pve_up`,
  `pve_guest_info`, `pve_cpu_usage_ratio`, `pve_cpu_usage_limit`, `pve_memory_usage_bytes`,
  `pve_memory_size_bytes`, `pve_uptime_seconds`).

A machine that sent nothing for 5 minutes is "not reporting", and leaves the list after an hour.

## Configuration

The binary reads environment variables; the chart sets them from values.

| Variable | Default |
|---|---|
| `LISTEN_ADDR` | `:8080` |
| `CLUSTER_NAME` | `cluster` |
| `KUBECONFIG` | in-cluster config |
| `AUTH_HEADER`, `AUTH_ALLOWED_USERS` | empty: anonymous, read-only |
| `AUTH_VIEW_ONLY_USERS` | empty; users who may sign in and look but run no action ([view-only users](#view-only-users)) |
| `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_REDIRECT_URL` | empty: no login; all four or none, and not with `AUTH_HEADER` |
| `OIDC_USER_CLAIM`, `OIDC_SCOPES` | `email`, `openid,email,profile` |
| `SESSION_SECRET`, `SESSION_TTL`, `SESSION_MAX_AGE` | random per start, `168h` idle, `720h` absolute (at least `SESSION_TTL`) |
| `ACTIONS_ENABLED` | `false`; needs `AUTH_HEADER` or OIDC login |
| `ACTIONS_NAMESPACES` | empty: all namespaces (every action: run backup, restore, restart, rollback and deploy; and the Applications a rollback pull request or deploy may target, by destination namespace. The chart also scopes RBAC to it) |
| `AUTO_ROLLBACK_ENABLED`, `AUTO_ROLLBACK_INTERVAL` | `false`, `30s`; needs `ACTIONS_ENABLED` |
| `AUTO_ROLLBACK_APPS` | empty; the apps that are [rolled back without a person](#rolling-back-without-a-person), comma-separated: Argo CD applications, and stacks as `docker/<stack>`. Needs `AUTO_ROLLBACK_ENABLED`, `ROLLBACK_SERVICE_URL`, `RELEASES_REPO` and `RELEASES_ENV=testing`, and for stacks `DOCO_CD_DEPLOY_CONFIG` |
| `GITHUB_APP_ID`, `GITHUB_APP_PRIVATE_KEY` | empty; both or neither; the App wins over `GITHUB_TOKEN` |
| `GITHUB_TOKEN`, `GITHUB_API_URL` | empty (no rollback by pull request), `https://api.github.com` |
| `ROLLBACK_SERVICE_URL`, `ROLLBACK_SERVICE_TOKEN_FILE` | empty: clusterdeck writes rollbacks itself; `/var/run/secrets/rollback-service/token`. Needs a GitHub token or App too, to read. See [A separate rollback service](#a-separate-rollback-service) |
| `RELEASES_REPO`, `RELEASES_BRANCH` | empty: no pull requests, merges, health checks or release rollbacks; `main`. Needs `RELEASES_ENV` and a GitHub token or App |
| `DOCO_CD_URL`, `DOCO_CD_API_KEY` | empty: no Docker apps. The address without `/v1/api`, and a key ([permissions](#docker-apps)). With only one of them they are off and a warning is logged |
| `DOCO_CD_DEPLOY_CONFIG` | empty: Docker apps can't be rolled back; else [doco-cd's deployment file](#rolling-back-a-docker-app) in `RELEASES_REPO`, e.g. `.doco-cd.testing.yml` |
| `DOCO_CD_ROLLBACK_STACKS` | empty: every stack in that file; else the [only ones that can be rolled back](#rolling-back-a-docker-app), comma-separated |
| `RELEASES_ENV` | empty: releases are not recorded; `testing` or `production` |
| `RELEASES_NAMESPACE`, `RELEASES_PEER_NAMESPACE` | empty; where records are kept (needed with `RELEASES_ENV`), and where the other environment's clusterdeck keeps its own |
| `HEALTH_POLICY_PATH` | empty: releases can't be verified; the path of the `policy.json` with the [health rules](#health-checks) in `RELEASES_REPO`, e.g. `health/policy.json` |
| `SOAK_SECONDS`, `WATCH_SECONDS` | `3600`, `3600`; match the promoter's |
| `HIDE_NAMESPACES` | `kube-system,kube-public,kube-node-lease` (Apps, and the errors on Overview) |
| `BACKUP_SELECTOR`, `RESTORE_CHECK_SELECTOR`, `RESTORE_TEMPLATE_SELECTOR` | `clusterdeck.io/role=...` |
| `METRICS_PROVIDER` | `none` |
| `SIGNOZ_URL`, `SIGNOZ_API_KEY`, `SIGNOZ_FILTER` | |
| `SIGNOZ_CUSTOM_HEADERS` | none; `Name:Value,Name:Value` sent on every SigNoz request, e.g. a Cloudflare Access service token (`CF-Access-Client-Id:...,CF-Access-Client-Secret:...`). `SIGNOZ-API-KEY` cannot be overridden |
| `PROMETHEUS_URL` | |

## Develop

The UI is Svelte 5, built by Vite into `web/dist`, which the Go binary embeds.
Build it before any Go command:

```bash
make test
make demo
```

`make demo` serves the real UI against a fake cluster on `:8099` with actions
on, including a failing rollout and an Argo CD self-healed app. For UI
work, run it and `npm run dev` in `frontend/`
(Vite proxies `/api` to the demo).

### Tests

`./hack/test.sh` is the single definition of green, locally and in CI. It runs
gofmt, vet, Go tests with an 80% per-package coverage floor, the frontend unit
tests with coverage floors, the UI build, and Playwright end-to-end tests
(`frontend/e2e/`) against the demo cluster, including a read-only instance.
`./hack/test.sh --unit` skips the browser for a quicker loop.

Every pull request must carry the tests that cover its code
(`hack/check-tests-changed.sh`) and fill in the Behavior → test table in the
PR template. The workflow is described in `.claude/skills/` (`tdd`,
`go-backend`, `svelte-frontend`, `e2e`, `pr-governance`).

### Dependency updates

`.github/renovate.json` lets [Renovate](https://docs.renovatebot.com) propose updates
of the GitHub Actions (pinned to a commit), npm packages, Go modules and base images,
on Mondays before 06:00 UTC, once a release is 7 days old. A fix for a known
vulnerability is proposed at once. Renovate never merges.

Some updates need a check by hand, because the release-number and image jobs run only
after a merge:

- `actions/checkout` or a `docker/*` action: check the `ci` run on `main`.
- A base image: CI tests with the Node version in `.github/workflows/ci.yml` and the Go
  version in `go.mod`, so change those to match in the same pull request. Then check
  the `ci` run on `main`.

### Release numbers

Every push to `main` that passes CI becomes a release numbered
`<year>.<month>.<count>`: `2026.12.1`, then `2026.12.2`. The month is UTC and not
padded, and the count restarts each month. `hack/claim-release-number.sh` takes the
next number by pushing it as a git tag on the commit, and the image
`ghcr.io/fattyatom/clusterdeck` gets the same tag. Running CI again on a commit
keeps its number. If a newer commit was numbered first, the older one gets no
number (its `sha-` image is still published), so the highest number is always the
newest code. The run's summary shows the image with its digest, ready to pin.

## Design and alternatives

See [docs/DESIGN.md](docs/DESIGN.md) for where to run it, what it deliberately
does not do, and how it compares with Headlamp, Rancher, Portainer and the
Argo CD UI.
