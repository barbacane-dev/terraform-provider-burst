# Contributing

## How the provider is built

Burst's OpenAPI specification is the source of the provider. Each operation of a resource the provider can manage carries `x-burst-resource` in the spec, naming the resource and the operation's role: `create`, `read`, `update`, `delete` or `list`.

```
api/burst-api.yaml ─┬─ tools/burstgen ──► internal/resources/zz_generated.go ──► internal/engine
api/resources.yaml ─┘                     (one descriptor per resource)         (one generic resource
                                                                                 and data source)
api/burst-api.yaml ─── oapi-codegen ────► internal/burstapi/client.gen.go ─────► hand-written parts
```

- **`api/burst-api.yaml`** is the spec of the Burst commit or release in `api/BURST_REF`.
- **`api/resources.yaml`** holds what the spec cannot say: each resource's documentation, fields to ignore, sensitive and volatile fields, data source lookups, and whether part of the lifecycle is written by hand.
- **`tools/burstgen`** reads both with libopenapi and writes a descriptor per resource. From the spec it infers each attribute: required or optional from the create request, replacement when only the create request takes it, computed when only responses carry it, kept from creation when only the create response returns it.
- **`internal/engine`** serves any descriptor as a resource and a data source: create, read, update, delete, import, and drift detection.
- **`internal/resources`** holds the hand-written parts: archiving a channel on destroy, uploading an emoji, and `burst_user_role`, which manages an account that already exists.
- **`internal/burstapi`** is the typed client oapi-codegen generates for the operations the hand-written parts call.

## Updating the spec

```bash
make spec BURST_REF=v0.3.0     # a release tag or a commit of barbacane-dev/burst
```

This fetches the spec, records the ref and regenerates the client, the descriptors and the docs. Review the diff of `internal/resources/zz_generated.go`: it shows each attribute that changed.

Generation fails when the spec and `api/resources.yaml` disagree: a marked resource missing from the overlay, a field the overlay names that the spec lacks, a request field that no response returns, a file upload with no hand-written create.

## Adding a resource

1. In Burst, mark the resource's operations with `x-burst-resource`. Burst's tests require every marked resource to have a read operation, a delete when it has a create, and its read, update and delete at one path below the collection it is created in.
2. Here, add the resource to `api/resources.yaml` with its description, then `make spec`.
3. If its lifecycle is not plain CRUD, set `hooks: true` and register its hooks in `internal/resources/resources.go`.
4. Add an acceptance test in `internal/provider/acc_test.go`, and an example in `examples/`.

## Tests

```bash
make test      # unit tests, and engine tests that drive OpenTofu against a fake API
make lint
make check-generate
```

The acceptance tests run every resource against a real Burst, with Postgres and a mock identity provider in containers:

```bash
cargo build -p burst --bin burst                        # in a Burst checkout at api/BURST_REF
make testenv-up BURST_BIN=../burst/target/debug/burst   # COMPOSE=podman-compose for Podman
make testacc                                            # OpenTofu
make testacc-terraform                                  # Terraform
make testenv-down
```

## Commits and releases

Commits follow [Conventional Commits](https://www.conventionalcommits.org/) and are signed off (`git commit --signoff`). release-please keeps a release pull request open; merging it tags the release, and the release workflow builds the archives and signs the checksums with the key in the `GPG_PRIVATE_KEY` and `PASSPHRASE` secrets.
