# SelfPost — development

**What this file is.** How to build, test, document, and ship changes. Open
work lives in [roadmap.md](roadmap.md) and linked
[plans/](plans/). Product boundaries: [product.md](product.md). As-built layout:
[architecture.md](architecture.md). The maintainer's standing working
agreement for agents — [AGENTS.md](../AGENTS.md).

---

## Resuming work

After `/clear` or a fresh chat:

1. Read [AGENTS.md](../AGENTS.md) (the maintainer's working agreement) and
   this file (process, docs rules, model routing).
2. Open [roadmap.md](roadmap.md) for the index of open work; follow the linked
   plan file for the active item. Accepted risks — [security.md](security.md);
   as-built — [architecture.md](architecture.md).
3. Skim [product.md](product.md) if scope is in doubt.
4. Continue from the next unchecked step in the **active** plan file (not the
   roadmap index).
5. In the maintainer's checkout, `dev/handoff.md` and `dev/workflow.md` (not
   in git) say where the last session stopped, the state of the test
   machines and how changes reach them.

History of closed phases is in `git log` and [CHANGELOG.md](../CHANGELOG.md),
not duplicated here.

---

## Authorship and disclosure

**Decided, not open for re-litigation.** SelfPost is written by AI agents under
a maintainer's direction, and the project says so rather than hiding it.

Concretely, this is what "says so" means, and none of it is an oversight to be
tidied away later:

- `Co-Authored-By: Claude <model>` trailers stay in commit messages, including
  the ~140 commits that predate v1.0.
- The model routing table below is public, in a file the README links to.
- [docs/agent-rules.mdc](../docs/agent-rules.mdc) ships in
  the repository.
- Process notes written for an agent — "after a context reset, pick an item
  marked `agreed`" in [roadmap.md](roadmap.md) — stay as they are.

**Why not quietly drop it.** Once the trailers are in the history, removing the
routing table or the rules file would not conceal authorship, it would only
make the project look like it was trying to. Partial concealment reads worse
than the plain statement, and the plain statement costs nothing: the code is
reviewed, tested, and shipped under the same rules either way, and the
[security design](security.md) records what was audited and what was accepted.

**Revisit if:** the disclosure ever conflicts with the licence or a downstream
obligation — not because the convention around AI authorship shifts.

---

## Model routing

| Kind of work | Model | Examples |
|---|---|---|
| Security, infra, file permissions, Postfix/`postqueue`, open-relay risk | **Opus** | `mail.log` under `/data`, entrypoint permissions, queue reconcile |
| UI / JS / CSS, templates, documentation (English), README | **Sonnet** | adaptive polling, this file's Documentation section |
| Trivial mechanics: retarget links, grep, compose bump, CHANGELOG cut | **Haiku** | Makefile / release.yml comment fixes, deleting closed plan files |
| Security **review** (not authorship) | **Fable** | pre-release checklist (CHANGELOG `[0.5.0]` Security / [security.md](security.md) — done) |

Default rule: risk-critical → Opus; UI / docs / boilerplate → Sonnet; trivial
mechanics → Haiku. Reviewers must not be the author of the code under review.

**Composer → Opus → Fable** (when a plan specifies it): **Composer** writes all
implementation for that item (code, tests, docs); **Opus** does the technical
review of the result; **Fable** does the security review. A plan's checklist
overrides the default routing table for that item only.

---

## Plan checklists

Open [roadmap.md](roadmap.md) items with a linked plan file carry an
**Implementation checklist** in [plans/](plans/). After a context reset, work
the **active** plan — not the roadmap prose — from the first unchecked line.

**Checklist format**

- `- [ ] Step description — **Model**` (model from the routing table above).
- Mark `[x]` only in the commit that actually finishes the step.
- `candidate` items: checklist may exist, but no code until the roadmap status
  is agreed.

**Progress column** in the roadmap index (`0/N`) counts every checklist line in
that plan (including docs and `go vet` / `go test` steps). Update `N` when the
checklist changes; update the numerator when steps are checked off.

### Roadmap track: commit and version

For the roadmap queue ([roadmap.md](roadmap.md) index), stricter
than the default «meaningful step» rule in [§ Commits and release build](#commits-and-release-build):

**After each checklist step**

1. Check off the step in the plan file; bump `Progress` in the roadmap index.
2. Append [CHANGELOG.md](../CHANGELOG.md) under `[Unreleased]` for that step.
3. Commit on `main` (a tag only with a version cut, below).

**After each roadmap stage** (all checklist steps done; «Done when» satisfied)

1. Version cut in one commit: rename `[Unreleased]` to `[X.Y.Z] - date`, open a
   fresh `[Unreleased]`, bump the image pin in
   [deploy/docker-compose.yml](../deploy/docker-compose.yml).
2. Git tag `vX.Y.Z` on that commit - every version cut gets one, and the tag
   publishes the image (see [§ Release image](#release-image)).
3. The item leaves [roadmap.md](roadmap.md) and its plan file is deleted; what
   it did is in the CHANGELOG, the rest in git history. A report whose
   finding ids the code cites (the audits, the assumptions register) stays,
   marked closed.

Docs-only prep (checklists in plans, no product code) uses the same per-step
commit rule but **no** version cut until the next product stage ships.

---

## Technology stack and tools

| Component | Version / notes |
|---|---|
| **Go** | 1.27+ (`go.mod`); `CGO_ENABLED=0` — pure Go, static linking |
| **SQLite** | `modernc.org/sqlite` (pure Go, no cgo) |
| **Build** | [Makefile](../Makefile): primary targets `vet`, `test`, `build`, `e2e` (also `all`, `clean`) |
| **Container** | Docker + Compose v2 on the dev host and in CI |
| **Image (build stage)** | `golang:1.27.5-trixie` — [build/Dockerfile](../build/Dockerfile). The **patch is pinned**, together with `go-version` in [.github/workflows/](../.github/workflows/): a standard-library advisory fixed in a later patch (`net/http`, `html/template`, …) fails the vulnerability step instead of disappearing under a floating tag, so raising it is a commit (security audit 2026-10-17, I4; review 2026-12-22, RV-M19). Dependencies are raised by hand (`go get …@latest`, `go mod tidy`), at least at each audit |
| **Image (runtime)** | `debian:trixie-slim` (bookworm until `2.7.0`) + Postfix, supervisord, SASL, logrotate (OpenDKIM until `2.8.0`; the panel signs since) |
| **CI** | GitHub Actions — [.github/workflows/](../.github/workflows/) |
| **Image registry** | `ghcr.io/mixeme/selfpost` |

**Repository layout** (brief; process details in [architecture.md](architecture.md)):

- `cmd/panel` — HTTP panel + milters (sender check, DKIM signer, journal) + log-tailer + notifier
- `cmd/selfpost-backup` — backup CLI (`docker exec … selfpost-backup`)
- `internal/` — domain logic, store, web, health
- `build/` — Dockerfile, supervisord, Postfix, entrypoint
- `deploy/` — `docker-compose.yml`, proxy examples, `.env.example`
- `test/e2e/` — **separate Go module**; container integration tests

---

## External libraries

The project is **AGPL-3.0** ([LICENSE](../LICENSE)). Copyright holder and
third-party notices: [NOTICE](../NOTICE). The tree does not use per-file
`SPDX-License-Identifier` headers; AGPL-3.0 does not require them. New Go
dependencies must be permissive or GPL-family (see
[docs/agent-rules.mdc](agent-rules.mdc)).

### Main module (`go.mod`)

| Package | Version | Repository | License |
|---|---|---|---|
| `github.com/emersion/go-milter` | v0.4.1, patched in `third_party/go-milter` (its `PATCHES.md`; `replace` in `go.mod`) | <https://github.com/emersion/go-milter> | BSD-2-Clause |
| `github.com/emersion/go-msgauth` | v0.7.1 (`dkim`, the signer) | <https://github.com/emersion/go-msgauth> | MIT |
| `golang.org/x/crypto` | v0.62.0 | <https://github.com/golang/crypto> | BSD-3-Clause |
| `modernc.org/sqlite` | v1.64.0 (SQLite 3.54.1) | <https://gitlab.com/cznic/sqlite> (mirror: <https://github.com/modernc-org/sqlite>) | BSD-3-Clause |

Transitive dependencies — `go mod graph` / `go.sum`; all indirect packages in
the tree are AGPL-3.0-compatible.

### Vendored front-end

| Asset | Version | Repository | License |
|---|---|---|---|
| `internal/web/view/static/htmx.min.js` | 2.0.4 | <https://github.com/bigskysoftware/htmx> | 0BSD |
| `internal/web/view/static/ibm-plex-*.woff2` | latin subset | <https://github.com/IBM/plex> | SIL OFL 1.1 (`OFL.txt` beside the files) |
| `internal/web/view/static/bulma.min.css` | 1.0.4 | <https://github.com/jgthms/bulma> | MIT |
| `internal/web/view/static/tabler-icons.css` | 3.49.0 (57-icon subset) | <https://github.com/tabler/tabler-icons> | MIT |
| `internal/web/view/static/tabler-icons.woff2` | 3.49.0 (57-icon subset) | <https://github.com/tabler/tabler-icons> | MIT |

### E2e module (`test/e2e/go.mod`)

| Package | Version | Repository | License |
|---|---|---|---|
| `github.com/emersion/go-msgauth` | v0.7.1 (`dkim`), `golang.org/x/crypto` v0.62.0 | <https://github.com/emersion/go-msgauth> | MIT |

The test module is not part of the main `go build` graph and is not shipped in
the image. The e2e sink image also installs dkimpy (`python3-dkim`, Debian
trixie) as the verifier that is not the signer's library
([test/e2e/sink/Dockerfile](../test/e2e/sink/Dockerfile)).

### Debian packages in the runtime image

Postfix, `supervisord`, `sasl2-bin`, `logrotate`, and others come
from Debian trixie repositories; licenses are in each package's `copyright`
file on <https://packages.debian.org/trixie/>.
The image also ships [LICENSE](../LICENSE), [NOTICE](../NOTICE), and the IBM
Plex [OFL.txt](../internal/web/view/static/OFL.txt) under
`/usr/share/doc/selfpost/`. The panel serves the AGPL text at `/license` and
the OFL text at `/static/OFL.txt`.

### Code that relies on another component's behaviour

The owner's rule (2026-10-14): what another program does is read in its
documentation or its source - never guessed. SelfPost reads Postfix's log
lines and reply codes, parses `postqueue`, `postconf`, `supervisorctl` and
`db_dump` output, talks the milter protocol through go-milter, signs with
go-msgauth over the headers Postfix hands a milter, relies on SQLite's locking, on logrotate's and Docker's
behaviour. Every block of code that does so carries a comment that says
what it relies on and where that is written, for the version the image runs
(the Debian trixie package, not upstream's head):

```go
// Postfix 3.10.13, src/smtpd/smtpd_check.c,
// reject_auth_sender_login_mismatch(): the SASL login is compared with
// each owner in sender_login_maps by strcasecmp_utf8.
```

The Debian sources of the image's versions are fetched with `apt-get source`
inside a `debian:trixie` container (`postfix`, `cyrus-sasl2`, `supervisor`,
`logrotate`); `dev/upstream/` (not in git) is where they are kept for
reading. `opendkim` is no longer the image's since `2.8.0`; it stays in
`dev/upstream/` only as what a historical comment cites (the signer's
header list, `internal/milter/sign.go`, names OpenDKIM's). The bookworm
sources the citations named before `2.7.0` are no longer kept: the
register's line numbers are those of that old tree, and the sources are
re-fetched with `apt-get source` in a `debian:bookworm` container if a
closed entry is ever re-read. Go modules are read in the module cache at
the version `go.mod` pins.

The image takes `debian:trixie-slim` and installs without pinning (pinned
Debian versions leave the mirrors), so a rebuild after a point or security
release runs packages the citations were not read against. The versions
read are these - source versions, which a binary-only rebuild (`+bN`, on
one architecture) does not change; the e2e stand compares them with
`dpkg-query` in the image it built (`checkCitedPackageVersions`), and a
difference fails the run -
re-read what changed, update the citations, then this table:

<!-- cited-package-versions -->
| Package | Version read |
|---|---|
| `postfix` | `3.10.13-0+deb13u1` |
| `libsasl2-2` | `2.1.28+dfsg1-9` |
| `sasl2-bin` | `2.1.28+dfsg1-9` |
| `supervisor` | `4.2.5-3` |
| `logrotate` | `3.22.0-1` |
<!-- /cited-package-versions -->

A security update of one of these, or of OpenSSL or Berkeley DB, reaches
operators with the next release: a published tag is not rebuilt for it. That
is the default, not a ban (owner, 2026-10-27): the owner may still publish a
version again or delete old ones from GHCR.
`.github/workflows/base-packages.yml` compares every Monday what
`debian:trixie-slim` would install with the versions the last release was
built with, below, and fails when one has moved - the sign to cut a patch
release. Cutting a release updates this table from the image
(`dpkg-query -W` of these names; security audit 2026-10-17, I5):

<!-- base-package-versions -->
| Package | Built with |
|---|---|
| `postfix` | `3.10.13-0+deb13u1` |
| `libsasl2-2` | `2.1.28+dfsg1-9` |
| `libsasl2-modules` | `2.1.28+dfsg1-9` |
| `libsasl2-modules-db` | `2.1.28+dfsg1-9` |
| `sasl2-bin` | `2.1.28+dfsg1-9` |
| `openssl` | `3.5.10-1~deb13u1` |
| `libssl3t64` | `3.5.10-1~deb13u1` |
| `libdb5.3t64` | `5.3.28+dfsg2-9` |
| `supervisor` | `4.2.5-3` |
| `logrotate` | `3.22.0-1` |
| `db-util` | `5.3.4` |
| `ca-certificates` | `20250419+deb13u1` |
<!-- /base-package-versions -->

A document instead of source: its URL and section. Where neither answers the
question, the comment says so and what was measured instead - "measured on
the e2e stand, 2026-10-14: ..." - and a measurement is never written as if
it were read. A test fixture copied from a real log says where and when it
was seen; one composed by hand says that it was composed. The heuristics
review of 2026-10-14 (stage 2c; the code audit and the assumptions register,
see [docs/findings.md](findings.md) for their ID registry) brought the code
that
existed then up to this rule.

---

## Building binaries and the image

### Local binaries

Requires Go 1.27+ and `CGO_ENABLED=0`.

```sh
make build        # bin/panel, bin/selfpost-backup (VERSION=dev by default)
make build VERSION=1.2.3
```

Or directly:

```sh
go build -trimpath -ldflags "-X github.com/mixeme/selfpost/internal/buildinfo.Version=dev" -o bin/panel ./cmd/panel
```

The version is stamped into both binaries via `-ldflags` and **must match the
Docker image tag** — restore checks backup version compatibility.

### Docker image

From the repository root:

```sh
docker build -f build/Dockerfile -t selfpost:dev --build-arg VERSION=dev .
```

The Dockerfile has a build stage (`go vet`, `go build` with `VERSION`) and a
runtime stage (Debian + mail stack). Runtime config and scripts use `COPY
--chmod` so file modes in the image do not depend on how the build context was
synced (e.g. a Windows checkout widening permissions on `logrotate-mail.conf`).
See [architecture.md](architecture.md) § Image and processes.

---

## Commits and release build

Commit on every meaningful step (a working sub-feature, a green build, end of a
phase) — not every file save, and not only at phase end. Minimum: one commit per
closed phase, plus intermediate commits for coherent sub-steps. Branch `main`
unless a separate branch is requested. Push / PR only on explicit request.

Commit messages end with
`Co-Authored-By: Claude <model> <noreply@anthropic.com>` for the model that did
the step (e.g. `Claude Sonnet 4.6`).

Every such step also updates [CHANGELOG.md](../CHANGELOG.md) under
`[Unreleased]` (Keep a Changelog). On an explicit version cut, rename
`[Unreleased]` to `[X.Y.Z] - date` and open a fresh empty `[Unreleased]`, then
tag it `vX.Y.Z` (see `release.yml`).

### Release image

The release image is published **only** for a SemVer version `X.Y.Z`: a
pushed git tag `vX.Y.Z`, or a `workflow_dispatch` that supplies that version
(the tag must exist). Every version cut is tagged, so every version has its
image (owner, 2026-10-25; before that a tag only on his word, which is why
`2.0.1` to `2.16.2` have none). Ordinary commits do not publish.
The version is the single source that drives the image tag and `-ldflags` in
the binaries so they cannot drift apart. The e2e gate rebuilds the image it
then pushes, so `release.yml` hands it the version as `SELFPOST_E2E_VERSION`;
the suite's `image_stamped_with_version` and a check right before the push
both compare `panel -version` and `selfpost-backup -version` with it. (Until
`2.4.2` the rebuild stamped every published image `e2e`; those images stay as
they are.)

**Steps (every version cut):**

1. Close `[Unreleased]` in [CHANGELOG.md](../CHANGELOG.md) and bump the pin
   in the **same** release commit: in
   [deploy/docker-compose.yml](../deploy/docker-compose.yml) the image tag and
   the build's `VERSION`, one version (`deploy/compose_test.go`); the
   local-trial image references; guide § Fixed image tag (the pin, the
   checkout and the local build).
2. Check `git diff v<previous>..HEAD -- deploy/docker-compose.yml`: if anything
   changed beyond the three version pins, `apply_compose_extra_migrations` in
   `deploy/selfpost-update.sh` must carry an idempotent rule for it (the script
   copies the key's line from the target tag's upstream compose only when the
   operator's compose lacks it, so operator edits survive). Both
   `deploy/update.sh` and `deploy/selfpost-update.sh` ship in every tag; an
   operator's `./update.sh X.Y.Z` downloads the worker from `vX.Y.Z`.
3. Create and push git tag `vX.Y.Z` on that commit (lightweight, like the
   earlier ones). No GitHub Release is needed.
4. Workflow [release.yml](../.github/workflows/release.yml) runs on the tag
   push: it builds, e2e-gates, and publishes `ghcr.io/mixeme/selfpost:X.Y.Z`
   (checks out tag `vX.Y.Z`). Only a `vX.Y.Z` tag starts it; a failed run
   publishes nothing, and its tag is left as it is - the fix goes into the
   next version (`v2.16.2` is one such tag; `2.16.3` is its image).

Push `main` and tags **only to Gitea** (`origin`) in the normal flow (owner,
2026-12-29). Never push directly to GitHub routinely and never push a tag to
both remotes: the Gitea → GitHub push mirror carries commits and tags to
**github.com/mixeme/selfpost**, and Actions reads GitHub. Pushing an existing
tag to Gitea after it is already on GitHub can make the mirror start
`release.yml` again (`v2.16.33`, 2026-12-29).

**Gitea → GitHub tag mirror.** Tags are pushed once to Gitea and reach GitHub
through the push mirror; the mirrored tag push is what starts the build
(`v2.16.2`, 2026-10-25). Not always: the Gitea host's TLS connection to
github.com breaks now and then (`TLS connect error ... unexpected eof while
reading`, the mirror's last error on 2026-10-26), and a sync that failed is
not retried until the next push or the mirror's interval - `v2.16.3` and
`v2.16.4` stayed on Gitea alone. Check `gh api
repos/mixeme/selfpost/git/ref/tags/vX.Y.Z`; if it is absent, create the same
tag on GitHub (`gh api repos/mixeme/selfpost/git/refs -f
ref=refs/tags/vX.Y.Z -f sha=<full sha>`) - that starts the run, and the
mirror's later push of the same ref changes nothing. Two things follow:

1. **A tag push runs the workflow file at that tag's commit**, not `main`'s.
   A change to `release.yml` takes effect only for tags on commits that have
   it; re-running an old tag runs its old workflow (or, by
   `workflow_dispatch`, `main`'s workflow on the old tag's code and tests).
2. **Tags are never deleted or moved**, on either side. GitHub fires a push
   for a tag only when the ref changes, so an unchanged tag the mirror
   pushes again starts nothing; a tag deleted and pushed again starts its
   workflow again - for `v1.0.0`, whose workflow also runs on `push: tags`,
   that would republish `1.0.0-amd64` / `1.0.0-arm64`. The GitHub Releases
   of `1.0.0` and `1.3.0` stay; deleting their tags would turn them back
   into drafts. GHCR cleanup is package versions, not tags.

Ordinary commits **do not** publish an image. The compose pin and the git tag
must match (`1.0.0` / `v1.0.0` for the first published release). Intermediate
CHANGELOG sections (`0.2.0`…`0.6.0`) record development history before that cut.

---

## Phase closure

Before `/clear` at the end of a finished step:

1. Update [roadmap.md](roadmap.md) (and the active plan checklist, if any): what
   changed, what is next.
2. Check the applicable «Done when…» criteria.
3. Append [CHANGELOG.md](../CHANGELOG.md) under `[Unreleased]`.
4. Make the final commit for the step (when the user asks for a commit).

---

## Testing

### Static analysis and unit tests

Main module (`go test ./...`); e2e is a separate module — see below.

```sh
make vet          # go vet ./...
make test         # go test ./...
```

Or directly:

```sh
gofmt -l .        # in CI — fails on drift
go vet ./...
go test ./...
```

### Env documentation regression

`go test ./cmd/panel -run 'TestEnvironment'` compares what the code reads with
what the documents name ([cmd/panel/envdoc_test.go](../cmd/panel/envdoc_test.go)).
Read: the `envDefault` / `envInt` / `envBool` / `envSeconds` / `envDuration` /
`os.Getenv` / `os.LookupEnv` calls in `cmd/panel` and `internal` (tests aside),
and `${VAR:-…}` in `build/*.sh`. Named: [guide.md](guide.md) § Environment
variables (the table and the paragraph under it) and the internal list in
[architecture.md](architecture.md) § Configuration. A variable read and named
nowhere fails the first test; one named and read nowhere fails the second.

### Panel pages: the component kit and its guards

Every panel page is built from the component kit in
[internal/web/view](../internal/web/view): partials in
`templates/components.html`, their typed input in `components.go`, one stylesheet
`static/panel.css`, one layout `layout.html`. A page template calls partials with
a struct from a `view.New…` constructor and writes no component markup of its
own ([architecture.md § Panel HTTP surface](architecture.md#panel-http-surface)).
The guard tests (`internal/web/guard_*_test.go`, `internal/web/view/guard_*_test.go`)
run in `go test ./...` and read their rules from the accepted mockups under
[docs/assets/panel-redesign/panel/](assets/panel-redesign/index.html): which
classes and icons exist, what `panel.css` may contain, what component skeleton
each page has, which routes exist. A failing guard means the page is wrong, not
the guard.

Changing the design is mockup first: edit the fragment under `panel/src/`, run
`build.py` and `check.py --write`, commit as `design: …`, get it accepted, and
only then touch `internal/web`. CI enforces the order with `design-first`
([.github/scripts/design-first.sh](../.github/scripts/design-first.sh)): a commit
that changes the mockups, a guard or the script touches nothing else under
`internal/web/`, and a template that returns from git history is refused.
[panel-redesign.md](panel-redesign.md) § The contract and
§ Enforcement have the full rules.

**A drawn screen that is not built has a row.** A screen the mockups draw and
the panel does not build, or builds otherwise (the guards' `deferredScreens`
and `outlineExempt`), is named in [roadmap.md](roadmap.md) - a row of the index,
or an idea under *Ideas* - in the same commit that exempts it.
`TestUnbuiltScreensAreOnTheRoadmap` fails otherwise. The queue as a table and
the Inbound queue were drawn for 2.0, deferred on 2026-10-09 with no row of
their own, and then forgotten for nine releases, the guards green because they
had been told to be (owner, 2026-10-18: "Фиаско"); built in `2.16.0`.

### End-to-end (container suite)

Separate Go module `test/e2e/`; **not** included in the main module's
`go test ./...`.

```sh
make e2e
# same as: cd test/e2e && go test -v -timeout 20m ./...
```

**Stack:** [deploy/docker-compose.yml](../deploy/docker-compose.yml) +
[test/e2e/compose.override.yml](../test/e2e/compose.override.yml) — same
`cap_drop`/`cap_add`/`no-new-privileges` as production. Override: high ports
(`20465`/`20587`/`20080`, port 25 at `20025`, the stand's CoreDNS at
`20053/udp`), test hostname, self-signed TLS,
`PANEL_COOKIE_SECURE=false`, isolated compose project, and the image's
`VERSION` from `SELFPOST_E2E_VERSION` (unset locally: `e2e`). Mail is hermetic:
CoreDNS (fake zone) + Postfix `smtp-sink` as sink-MX; DKIM TXT is scraped from
the panel and published into the zone — the test verifies the records an
operator would actually use.

**Coverage (summary):** bootstrap → SMTP AUTH → delivery → DKIM verify →
send-log `queued → sent`; negatives (no AUTH, relay, sender/login mismatch,
L1/L2 limits, the panel down or hung mid-message (Postfix defers the mail
rather than letting it through: `panel_down_defers_mail`,
`panel_hung_mid_message_is_counted`), bad `SELFPOST_HOSTNAME`, session
survives `docker restart`); startup checks that supervisord actually brought up
the panel, Postfix, cert-reload and logrotate (`checkSupervisorProcesses`),
that `/data/dkim` is the panel's alone, directories 0700 and files 0600
(`checkDKIMTree`), and that the image's Debian packages are the cited ones
(`checkCitedPackageVersions`), plus logrotate config-mode and forced-rotation
checks (`checkLogrotateConfigMode`, `checkLogrotateRotation` —
[test/e2e/logrotate_check.go](../test/e2e/logrotate_check.go)).

DKIM has an oracle that is not the signer's library: on every positive send
and on a notification, `checkPanelSignature`
([test/e2e/mail_helpers.go](../test/e2e/mail_helpers.go)) requires exactly
one signature, the panel's (`relaxed/simple`, `rsa-sha256`, `From` signed and
over-signed), and has dkimpy (`dkimverify` in the sink) verify it against the
stand's CoreDNS; go-msgauth's verifier (`verifyDKIM`) checks the published
record as a receiver would. `signature_over_awkward_headers`
([test/e2e/dkim_shapes_test.go](../test/e2e/dkim_shapes_test.go)) sends the
header shapes Postfix hands a milter in its own way - folded, tab-led, no
space after the colon, two `To:` - and an 8-bit body, and dkimpy verifies
what was delivered. `TestStartsOnA28Data`
([test/e2e/upgrade_test.go](../test/e2e/upgrade_test.go)) starts the image on
a `/data` a 2.8.x image left: the old key tree `/data/opendkim` is removed,
the key under `/data/dkim` is kept unchanged and the selector table names
it, and a queue owned by other uids is handed to Postfix's users by name;
`TestRefusesA27Data` has the start stop on a `/data` whose keys are under
the old tree only, which is left as it was.
Waits poll with a timeout (`waitFor`); a fixed sleep is the exception and says
why where it stands (`sender_check_test.go`: a downtime worth a second or two,
and 35 s to show a row is not written again).

Requires **Docker + Compose v2** on the machine running the suite.

---

## CI

Workflows in [.github/workflows/](../.github/workflows/). What each job runs —
[§ Testing](#testing) above.

### `test.yml` — every push and PR to `main`

`design-first` (needs the full history) → `gofmt -l` → `go vet ./...` →
Staticcheck 2026.2.2 → `go test ./...` (main module, no e2e; includes the panel guard tests, see
[§ Panel pages](#panel-pages-the-component-kit-and-its-guards)) →
`govulncheck@v1.9.0 ./...` → the e2e
module compiled, not run (`go vet ./...`, Staticcheck and
`go test -c -o /dev/null .` in `test/e2e`) → the vendored go-milter's tests
(`third_party/go-milter`, with `-race`) → `docker compose config --quiet` over
the base file and each of the four reverse-proxy/antispam fragments merged
with it → `shellcheck` and the bash suite for the update scripts
(`deploy/update.sh`, `deploy/selfpost-update.sh`) → `docker build` of the image
(`build/Dockerfile`), not run.

### `release.yml` — a pushed `vX.Y.Z` tag, or a `workflow_dispatch` with SemVer

What starts a publish is written once, in
[§ Release image](#release-image): a pushed git tag `vX.Y.Z` — the tag must
exist, it is what the workflow checks out — or a `workflow_dispatch` whose
`X.Y.Z` input names one. Ordinary commits do not run it; no GitHub Release is
needed. `prepare` takes the version from `github.ref_name` on a tag push or
from the dispatch input, and a dispatch whose input is missing or not `X.Y.Z`
fails in `prepare`.

```
push tag vX.Y.Z (or workflow_dispatch with X.Y.Z)
prepare (version from github.ref_name or the dispatch input; checkout vX.Y.Z)
  → build [matrix: ubuntu-latest / ubuntu-24.04-arm]
      → docker build --load (VERSION from prepare)
      → e2e (test/e2e; rebuilds selfpost:e2e with SELFPOST_E2E_VERSION=X.Y.Z)
      → check panel / selfpost-backup -version = X.Y.Z
      → push ghcr.io/...:X.Y.Z-amd64 | X.Y.Z-arm64
      → point the per-arch tag at the image if the push made it an index
  → merge
      → docker buildx imagetools create → unified manifest X.Y.Z
      → GitHub Packages API → drop untagged versions no tagged manifest references
```

Native per-arch matrix (no QEMU): running the full Postfix stack under
emulation for e2e is impractical. E2e first, then push — the registry receives
the bytes that passed the gate. Each release leaves three tags in GHCR:
`X.Y.Z` (the multi-arch manifest operators pin) and `X.Y.Z-amd64` /
`X.Y.Z-arm64` (the images it points at). The per-arch tags must stay — GHCR
cannot drop a tag without deleting the image, and deleting it breaks pulls of
`X.Y.Z`. The last merge step removes only orphans: untagged versions left
behind when a version is published again.

On the amd64 runner the image the e2e rebuild leaves carries a provenance
attestation, so `docker push` sends `X.Y.Z-amd64` as an index over the image
and the attestation. Compose's `build.provenance: false` did not stop it there,
and the arm64 runner's Compose rejects the key (`v2.16.9`, whose run failed on
it). So a step after the push points each per-arch tag at the image itself
(`imagetools create --prefer-index=false`) and fails if the tag is still an
index; the cleanup then deletes the index and the attestation, and a release
leaves no untagged versions. `2.16.3` to `2.16.9` went up with the index, and
its two untagged versions were what `X.Y.Z` pointed at; those versions were
deleted from GHCR whole, tags included, after `2.16.10` was published (owner,
2026-10-27; his server was the only installation). Deleting an untagged
version a tag points at breaks pulls of that tag.

A failed e2e **blocks** image publication.

---

## Documentation

History of deleted plans lives in git and [CHANGELOG.md](../CHANGELOG.md).
There is no `docs/archive/` directory.

### Documentation map

| Home | File |
|---|---|
| Operator install / quick start | [README.md](../README.md) |
| Operator guide | [guide.md](guide.md) |
| Product boundaries | [product.md](product.md) |
| As-built design | [architecture.md](architecture.md) |
| Development process (this file) | [development.md](development.md) |
| Security requirements and accepted risks | [security.md](security.md) |
| SQLite schema and migrations | [schema-migrations.md](schema-migrations.md) |
| Roadmap | [roadmap.md](roadmap.md) |
| Closed audits, cited by finding id from the code | [docs/findings.md](findings.md) — the ID registry (the audit files themselves were removed; see it) |
| Active design plans | [plans/](plans/) |
| Release history | [CHANGELOG.md](../CHANGELOG.md) |

### User-facing deliverables

| Artefact | Role |
|---|---|
| [README.md](../README.md) | Overview, requirements, quick start, docs index, reference deploy, licence |
| [guide.md](guide.md) | Proxy, env, DNS, IP warmup, operations, rate limiting, backup, ports, image tag |
| [SECURITY.md](../SECURITY.md) | Private reporting channel, supported versions, scope |
| [LICENSE](../LICENSE) | AGPL-3.0 full text |
| [NOTICE](../NOTICE) | Copyright holder and third-party attributions |
| [deploy/docker-compose.yml](../deploy/docker-compose.yml) + proxies | Apache + nginx/Caddy/Traefik under [deploy/](../deploy/) |
| [deploy/.env.example](../deploy/.env.example) | Public env template; full reference in [guide.md](guide.md) |
| [CHANGELOG.md](../CHANGELOG.md) | Keep a Changelog |

Out of scope: `CONTRIBUTING.md` (dropped, with its condition, in
[roadmap.md](roadmap.md)), man pages, a separate docs site.

### Maintaining documentation

1. **Step rule:** a new or renamed env key, panel route, or observable mail-path
   behaviour ships together with [guide.md](guide.md) / `.env.example` and a
   CHANGELOG entry (see [§ Commits and release build](#commits-and-release-build)).
2. **Env regression:** [cmd/panel/envdoc_test.go](../cmd/panel/envdoc_test.go)
   fails on a variable the code or a build script reads that no document names,
and on one a document names that nothing reads.
3. **New gaps** go into [roadmap.md](roadmap.md) (or the active plan file), not
   silent drive-by edits.
4. **Schema changes:** update [schema-migrations.md](schema-migrations.md) in the
   same change as a new `internal/store/migrations/*.sql` file.

### Verifying docs against code

Every claim in the docs has a **source of truth in the tree**; verify from code
to prose.

| Claim class | Source of truth |
|---|---|
| Env keys and defaults | `loadConfig` — [cmd/panel/main.go](../cmd/panel/main.go); `${VAR:-…}` in [build/](../build/) |
| Mail path | [build/postfix-config.sh](../build/postfix-config.sh) |
| Panel routes | [internal/web/web.go](../internal/web/web.go) |
| Backup / restore, domain export | [internal/backup/](../internal/backup/), [cmd/selfpost-backup/](../cmd/selfpost-backup/) |
| Sessions | [internal/store/sessions.go](../internal/store/sessions.go), [internal/web/auth/session.go](../internal/web/auth/session.go) |
| Log rotation, reload | [build/logrotate-mail.conf](../build/logrotate-mail.conf), [build/logrotate-loop.sh](../build/logrotate-loop.sh), [build/postfix-cert-reload.sh](../build/postfix-cert-reload.sh) |
| Deploy | [deploy/docker-compose.yml](../deploy/docker-compose.yml), [build/Dockerfile](../build/Dockerfile) |
| Operator checklist | [§ User-facing deliverables](#user-facing-deliverables); detail — [guide.md](guide.md) |
| Product / out of scope | [product.md](product.md) |
| As-built | [architecture.md](architecture.md) |
| Mandatory security | [security.md](security.md) |

Order: list what the code actually does → find it in [guide.md](guide.md) /
`architecture.md`. Before every tag, a short pass over this table — not a full
prose rewrite.
