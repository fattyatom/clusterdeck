## Summary

<!-- One paragraph: what changes for the user or operator, and why. -->

## Behavior → test

<!-- Every behavior added or changed, and the test that pins it (unit, handler or e2e).
     A reviewer approves from this table, so a behavior without a test is a gap. -->

| Behavior | Test |
|---|---|
|  |  |

## Mutation checks

<!-- Guards or rules you broke on purpose to see a test go red, e.g. "removed the
     confirm in Backups.svelte → backups.spec.js failed". -->

## Tests changed or removed

<!-- Existing assertions you changed or removed, and why. Normally "None". -->

None

## Risk

<!-- What tests can't cover (real cluster RBAC, GitHub App permissions, Argo CD versions)
     and how to check it after deploy. -->

## Checklist

- [ ] `./hack/test.sh` is green locally (unit, coverage floors, build, e2e)
- [ ] Every code change carries the test that covers it (`hack/check-tests-changed.sh`)
- [ ] No skipped, deleted or weakened tests; no lowered coverage floors
- [ ] User-visible change: e2e spec added or updated, read-only mode covered
- [ ] Nothing in the diff, commits or this description names a real installation (`CLAUDE.md`, "This repository is public")
- [ ] New endpoint: handler test covers auth, read-only and CSRF header
