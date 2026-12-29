# Forking devkit

**English** | [简体中文](forking.zh-CN.md)

A fork changes the GitHub owner of the three framework repositories, publishes
its own signing key, and republishes the framework. Do this before generating
services from the fork.

## 1. Change the owner

Clone `devkit`, `devkit-common` and `devkit-registry` side by side, on clean
working trees, and preview the change:

```sh
cd devkit
scripts/set-org.sh --all --dry-run acme-inc
scripts/set-org.sh --all acme-inc
```

`--all` updates all three sibling repositories. Without it,
`scripts/set-org.sh acme-inc` updates only the `devkit` checkout containing the
script. `--dry-run` lists the files and writes nothing. The script checks every
selected repository and prepares all replacements before writing; if writing
fails or is interrupted, it restores the original files and removes temporary
files. It skips `.git`, `bin`, `dist`, symbolic links and binary files. If the components of `devkit-registry` declare different owners in `CommonModule`, `--all` fails before writing any file; align those owners first.
If every selected repository already uses the target owner, the script exits
successfully without changing anything. With `--all`, it continues when any
selected repository uses a different owner. A dry run can also list files that
are read-only.

Review the changes with `git diff` in each repository. Then:

```sh
(cd ../devkit-common && go mod tidy && go test ./...)
(cd ../devkit && go mod tidy && make build)
```

## 2. Generate and protect the signing key

`idl/devkit.yaml` and the Redis key registry it names are signed.
`devkit lint` (rule `registry-signed`) verifies `idl/registry.sig` with the
public key compiled into devkit. This rule cannot be disabled in configuration.

The person who grants ownership runs these commands in their own terminal:

```sh
devkit registry keygen
devkit registry passwd
```

- `keygen` writes the private key to `~/.config/devkit/registry.key` with mode
  0600 and refuses to overwrite an existing key. It prints the base64 public
  key.
- `passwd` encrypts the private key with a passphrase of at least 12
  characters (Argon2id and AES-256-GCM). Run it again to change the passphrase.
  The passphrase is entered at the terminal only.

Back up the protected private key securely. Never commit the private key.
`--key <file>` selects another key file, for example a throwaway key for
testing.

Replace `teamPublicKey` in `devkit/internal/registry/pubkey.go` with the public
key printed by `keygen`, then rebuild:

```sh
cd devkit
make build
```

## 3. Sign the IDL registries

From each project directory, or from inside its IDL repository, the owner runs:

```sh
/path/to/devkit/bin/devkit registry sign
/path/to/devkit/bin/devkit registry verify
```

`sign` shows the changes since the last valid signature. With a protected key,
entering the passphrase confirms the signature; with an unprotected key, type
`sign` to confirm. Signing requires a person at a terminal: there is no
`--yes`, and the passphrase is not read from a flag, a file or the environment.
If the registries change while the question is waiting, nothing is signed.

Commit and push `idl/registry.sig` together with the signed files. Sign again
after every change to those files. `--idl <dir>` selects another IDL directory.

## 4. Republish the fork

1. Commit and push `devkit-common`, wait for its CI, and publish a new
   `devkit-common` version tag.
2. Commit and push `devkit`, wait for `ci` on `main`, and publish a new devkit
   `vX.Y.Z` tag. The release workflow publishes the binaries.
3. In **both** `devkit-registry` components, set `CommonVersion` and the literal
   `devkit-common` version in `post_update` to the new common version, and set
   `DevkitVersion` to the new devkit release. Bump both component versions,
   add changelog entries and update `registry.json`. Run
   `python3 scripts/check.py`, push a branch, and publish with
   `scripts/publish.sh` (see [registry.md](registry.md)).
4. Install the fork's devkit for the team. Check `~/.devkit/config.yaml` for
   explicit `registry_repo` or `devkit_repo` overrides.
5. For existing services, update imports and module paths to the new owner,
   run `devkit update`, and run `make lint`.

Rotating the signing key repeats steps 2 to 4: move the old private key to a
secure backup first, because `keygen` does not overwrite it. Every project must
be signed again with the new key, and every developer and CI pipeline must use
the new devkit release.

## Identity settings

devkit-common v0.86.0 has no project-specific default issuer, audience or
service identity directory. A new service receives the project's issuer:
`project.auth_issuer` in the IDL repository's `devkit.yaml` when it is set,
else the one issuer the project's existing services name, else, in a project
whose services do not authenticate yet, the project directory's name.
`--set AuthIssuer=<issuer>` overrides it. devkit does not guess where the
existing services disagree, or have authentication on and name no issuer (they
ran on the former default): the new service then reads `AUTH_JWT_ISSUER`, does
not start without it, and `ngs` / `nas` say so. Set `project.auth_issuer` once
and every later service gets it. Before upgrading existing services,
follow the upgrade instructions in the service's `conf/README.md`.

## Shared libraries

Publish shared Go code as its own module with version tags:

```sh
cd lib
git tag v1.0.0
git push origin v1.0.0

cd ../order
go mod edit -dropreplace=github.com/acme-inc/shop-lib
GOWORK=off go get github.com/acme-inc/shop-lib@v1.0.0
GOWORK=off go mod tidy
GOWORK=off go build ./...
```

If the module is in a subdirectory of its repository, prefix the tag with that
directory, for example `lib/v1.0.0`. Do not move a published tag.

For private modules, set `go_private: true` in the project's `devkit.yaml`, or
configure Go directly:

```sh
go env -w GOPRIVATE=github.com/acme-inc,gitlab.example.com/acme-inc
```

`GOPRIVATE` makes Go fetch matching modules directly instead of through the
public module proxy and checksum database. Git still needs credentials:
`devkit auth <gitlab-url>`, an SSH key, or `~/.netrc`.

- GitHub Actions: a service generated with `GoPrivate` uses the
  `ORG_READ_TOKEN` secret, which needs read access to the private modules.
- GitLab CI: the job token is written to `~/.netrc`; allow the service in each
  private library's job token permissions.
- Docker: build with BuildKit and pass `--build-arg GOPRIVATE=...` and
  `--secret id=netrc,src=<netrc file>`.

Local development uses the project's `go.work`, which `devkit update`
maintains. Once every service requires a published version, the project can
switch on the rule that keeps it that way, in the IDL repository's
`devkit.yaml`:

```yaml
lint:
  no_local_replace: true
```

`devkit lint` (`make lint`, the pre-push hook and CI) then refuses a committed
`go.mod` `replace` that points to a local path (rule `no-local-replace`).
Replacements by another module version remain allowed, and one line can opt
out with `//devkit:lint-ignore no-local-replace`. The rule is off unless the
project switches it on: a project whose `lib` lives next to its services, in
one repository or without a server yet, builds through such a replace.
