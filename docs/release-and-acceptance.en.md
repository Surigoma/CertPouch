# Releases and operational acceptance

[日本語](release-and-acceptance.md)

This guide covers building release candidates and the checks to run before introducing CertPouch into an existing environment.

## Release candidates

### Preparation

- Install Go 1.26.11 or later and [Task v3.54.0](https://github.com/go-task/task/releases/tag/v3.54.0).
- Open the commit to release in a clean checkout.

| Task | Purpose |
| --- | --- |
| `task build` | Builds a binary for the current platform into `dist/`. Set the output with `BUILD_OUTPUT` |
| `task test` | Runs the Go tests |
| `task verify` | Runs `go vet` and the race-enabled tests |

### Package and verify

On Linux or in Git Bash, the following builds and verifies the Linux amd64 and arm64 tar.gz archives and `SHA256SUMS` in `dist/`. The archives contain the READMEs, the overall specification (SPEC.md, SPEC.ja.md), configuration examples, systemd unit examples, operational documents, and brand assets from the same commit.

```sh
task release:package RELEASE_VERSION=v0.2.1
task release:verify RELEASE_VERSION=v0.2.1
```

| Variable | Meaning |
| --- | --- |
| `RELEASE_VERSION` | The stable tag embedded in `--version`. Defaults to `dev` |
| `OUTPUT_DIR` | The output directory. If you change it, pass the same value to both tasks |
| `RELEASE_COMMIT` | What `release:verify` compares against. Defaults to the current `HEAD` |

`release:verify` checks the SHA-256 values and, for each binary inside, the OS, architecture, commit ID, and whether there were uncommitted changes. On Linux amd64 it also starts the extracted binary and tests installation and removal.

### GitHub Actions

| Workflow | What it does |
| --- | --- |
| `Verify` | Runs `task verify` and `task test:installer` on pull requests and manual runs. The main branch protection requires an up-to-date success on the PR, so it does not run again after merging |
| `Release` | Runs Release Please on pushes to main, and on a release verifies, runs `govulncheck`, packages, attaches, and publishes. For tags that have the Taskfile it uses the packaging and verification tasks; to repackage older tags it uses that tag's scripts |
| `Docs` | Builds the site and checks links on pull requests that change documentation, and publishes it to GitHub Pages on pushes to main. See [documentation site](#documentation-site) |

Release flow:

1. On a push to main, Release Please opens a release PR that updates the version and CHANGELOG from Conventional Commits.
2. When the release PR is merged, Release Please creates the tag and a draft GitHub Release. The same workflow verifies and packages the tagged commit and attaches the two archives and `SHA256SUMS` to the draft.
3. Once verification and attachment succeed and all three assets are present, the workflow publishes the stable release. If anything fails before that, the draft stays.

Check the release notes and acceptance results before merging the release PR.

**Manual runs**

- With `release_tag` empty, the workflow only produces its artifacts.
- With the tag of an existing draft (for example `v2.5.0`), it rebuilds the artifacts from that commit and attaches them to the draft. Publish a manually repackaged draft after checking its assets.

**Repository settings**

- To let the workflow open release PRs, enable **Allow GitHub Actions to create and approve pull requests** under Settings → Actions → General.
- The built-in `GITHUB_TOKEN` is used, so if required checks wait on a release PR, approve the runs on GitHub or configure how they are triggered to match your CI practice. See [Release Please permissions and CI](https://github.com/googleapis/release-please-action#github-credentials).

### Documentation site

The Japanese and English documentation site is generated from `README.md`, `SPEC.md`, their Japanese versions, and `docs/` with MkDocs (Material) and published on GitHub Pages. Japanese `*.md` files are the default, and English versions are the `*.en.md` files next to them.

```sh
python -m pip install -r website/requirements.txt
task docs:build
```

- `website/stage.py` copies the documents into `website/build/src`, turns the README into the home page, and points links to files outside the site (configuration examples, systemd units, and so on) at GitHub.
- `mkdocs build --strict` fails on links to missing documents or anchors.
- Once, set Source to **GitHub Actions** under Settings → Pages → **Build and deployment**.

## DNS and Sheets

1. With a test inventory in Sheets and a read-only service account, fetch into a cache in an isolated location. Check that only the expected ranges are fetched and that the contents match the previous success record.
2. Feed the same inventory to the old Python tool and to CertPouch, and compare the forward and reverse record sets. Check the SOA, NS, TTL, static records, and the handling of IDN and empty cells, and record any differences so that you can explain them before migrating.
3. Back up the current NSD configuration and zones separately, then validate and apply candidates on an isolated NSD. Decide the limit on removals and replacements for production, and check the served SOA serials and representative A, PTR, and static records.

### End-to-end test with a real NSD

On an isolated Linux host, put `nsd`, `nsd-control`, `nsd-checkconf`, and `nsd-checkzone` on the PATH and run the following. NSD starts with a temporary configuration on loopback.

```sh
CERTPOUCH_TEST_NATIVE_PIPELINE=1 go test -count=1 ./cmd/certpouch \
  -run '^(TestPipelineSheetsToCertificatePublication|TestNativeNSDActivation)$'
```

- Covers the first zone registration, updates, alias removal, and certificate issuance from simulated Sheets responses.
- With the real NSD, also checks adding and removing reverse zones, and A and PTR answers before and after rollback.

## Keycloak, CA, and backups

1. In an isolated environment, use the same service user, group, and unit as in production, and check read access to keys, denial of writes, restarts, and rollback to the previous generation.
2. Reproduce the production CA key protection with a test CA, and run the whole flow from the renewal timer through publication, distribution, and Pull. Check that a failed issuance keeps the current published generation and that the distribution service user cannot read the CA private key.
3. Restore backups of the destinations, synchronization state, configuration, and trust CAs in an isolated environment. Check the owners and permissions of private keys, `status`, and the services' TLS responses.

## Security checks

Check the following before a release:

- Source IP and client authentication
- Per-certificate authorization
- Rejection after revocation
- Errors and logs without secrets
- Recovery when a generation switch fails
- Security updates for dependencies and target environments

Never put production keys or credentials in the repository, tests, or CI artifacts.

Check Go code for known vulnerabilities with the following command. Review both the reports inside dependency modules and those on the application's call paths. See the [official Go vulnerability management documentation](https://go.dev/doc/security/vuln/).

```sh
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
```
