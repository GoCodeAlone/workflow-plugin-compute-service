# workflow-plugin-compute-service

Public service and node-service runtime adapter plugin for Workflow Compute.

This initial RTE-3 slice exposes `service-run` adapters for service and
node-service OCI runtimes. `service-session` lifecycle helpers remain host-owned
until the follow-up session phase can move them without leaving a dual
implementation behind.

## Release preflight

For the Core v0.10.0 dependency-only update, the proposed next patch tag is
`v0.1.4`. Service and node-service adapters do not advertise or activate the
optional lease-attempt binding capability. The current Container v0.5.9 pin,
service-run contracts, engine/provider compatibility constraints, and
host-owned service-session lifecycle remain unchanged. Host negotiation,
durable assignment authority, and managed-runtime renewal are separate
qualification gates.

Keep the checked-in manifest and executable development version at
`0.0.0`; the existing GoReleaser workflow stamps both from the actual
release tag. Engine and provider compatibility constraints remain unchanged.

Set `TAG` to the exact proposed stable SemVer release tag (including its
leading `v`). Before creating that tag, run the normal checks using the
released wfctl version pinned in CI:

```sh
(
  set -eu
  : "${TAG:?set TAG to the proposed stable release tag}"
  case "$TAG" in *[!v0-9.]*) exit 1 ;; esac
  printf '%s\n' "$TAG" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
  GOWORK=off go build ./...
  GOWORK=off go test ./... -v -race -count=1
  GOWORK=off go vet ./...
  jq -e '.name == "workflow-plugin-compute-service" and .version == "0.0.0"' plugin.json >/dev/null
  wfctl plugin validate-contract .
  wfctl plugin validate-contract --for-publish --tag "$TAG" .
)
```

Repeat the sentinel and tag-specific checks on the exact signed, CI-green
merge commit and confirm the tag does not already exist. The release workflow
checks the stamped manifest against the actual host-native binary before
publishing. Dependency-only validation does not establish native OCI runtime
renewal, service-session support, registry adoption, or host rollout.
