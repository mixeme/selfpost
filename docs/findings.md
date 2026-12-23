# Registry of audit/review findings — citation targets for the code

**What this is.** The code comments in `build/`, `internal/`, `cmd/` and `.github/workflows/`
cite findings from closed audits/reviews by ID — `RV-M14`, `assumptions C-V5`,
`L22 of audit-2026-10-12`, etc. Those source files were removed from the tree
in commit `5dffeeb`-era cleanup ("Архив не нужен. Для этого есть git."),
because every statement in them is either fixed forward, restated in
`security.md` / `roadmap.md`, or recoverable from git history.

**How to read.** Each row gives the ID, the one-line finding, and where the
detail lives now:

- `RV-*` — [review-2026-12-22](review-2026-12-22.md) was removed; the fix state
  is in `CHANGELOG.md` (2.16.24–2.16.28) and in the code comments themselves.
- `assumptions X-Y` — the [assumptions register](assumptions-2026-10-14.md)
  was removed; its answer sections (Part A–D answers) and the code comments
  that cite them are the record.
- `audit-2026-10-12 H3` / `L22` — removed with `audit-2026-10-12.md`; `H3` is
  the queue-reconcile sweep finding, `L22` is the DMARC read-modify-write in
  `internal/store/dmarc.go:256`.

## RV-* (review 2026-12-22)

| ID | Finding | Status |
|---|---|---|
| `RV-H1` | Empty `TRUSTED_PROXY_CIDR` makes everyone behind the proxy share one bucket (reset/link/setup). | Fixed forward in `2.16.24`: text fix in `security.md` + `links.go` comment; compose default stays empty by owner decision. |
| `RV-M1` | Session token not reissued on password change. | Fixed (`8aed...` session rotation in one transaction). |
| `RV-M2` | Revoking sessions/reset links on password change is outside the delete transaction. | Fixed (`review 2026-12-22` one-transaction revocation). |
| `RV-M3` | Race between `CountTestMessagesSince` and `InsertTestMessage` bypasses the ten-test-messages-an-hour cap. | Fixed (lock/ordering in `internal/store`). |
| `RV-M4` | DMARC ingest races with deleting/recreating a domain. | Fixed (domain delete ties reports to owner domain). |
| `RV-M5` | `status = ?` defeats the send_log partial indexes. | Measured fix: four per-status partial indexes (migration 0015), plans pinned in `TestSendLogQueriesUseTheirIndexes`. |
| `RV-M6` | `rate_limits` cleanup outside the delete transaction. | Fixed (one transaction, rate_limits + domain delete). |
| `RV-M7` | `RecalcAutoRateLimit` overwrites a hand-set limit. | Fixed (auto-limit overwrite guard). |
| `RV-M8` | Outbound journal commits once per recipient. | Fixed (one row per recipient, cap counts each). |
| `RV-M9` | Vendored go-milter v0.4.1 lacks v0.5.0 fixes. | Fixed upstream PR #39 merged (ecca1f2); vendored copy retires at v0.5.0. |
| `RV-M10` | DMARC report over 10 MiB dropped in silence. | Fixed (per-kind field limits + 256 MiB domain budget in `PruneDMARCReports`). |
| `RV-M11` | DMARC storage grows by byte amplification from unauthenticated senders. | Measured: worst report 6.6 MiB → 1.67 MiB after field limits; budget 256 MiB. |
| `RV-M12` | Log tailer idles in silence when mail.log is unavailable. | Fixed: `logtail.Reading()` card on Health, `Store > Health` stamp. |
| `RV-M13` | Panel shutdown budget not aligned with supervisord. | Fixed: `stopwaitsecs=40` vs Docker grace 45 s (`RV-M13`). |
| `RV-M14` | Certificate/key pair not validated at container start. | Fixed (cert pair check `RV-M14`). |
| `RV-M17` | CI on PR neither builds image nor validates compose fragments. | Fixed (PR CI: compose validation + image build). |
| `RV-M19` | govulncheck reports twenty stdlib vulnerabilities in the analysed toolchain. | Not reproducible on Go 1.27.5 + staticcheck 2026.2.2; pinned in CI. |
| `RV-M20` | Empty `sp-box-foot` band on create-application form. | Fixed (`Stats Foot` → `*Foot`). |
| `RV-M21` | `aria-live="polite"` on regions polled every five seconds. | Fixed (`aria-live` off polled regions). |
| `RV-M22` | Vendored module's test red; CI does not see it. | Fixed (CI runs vendored go-milter tests; `AbortFlow` test guards macro map). |
| `RV-M23` | E2e teardown not guaranteed on early error/timeout. | Fixed (teardown on every path + docker deadlines). |

## assumptions X-Y (register 2026-10-14)

| ID | Finding | Where the answer lives |
|---|---|---|
| `A-8` … `A-65` | Part A answers (log tailer, Health, `cmd/panel`) — `A-65` DOES NOT HOLD: `TLS_CERT_FILE` is not what Postfix serves (tls-internal copy); Health can show OK while expired cert is served. | Code comments at `cert.go:27`, `build/postfix-cert-reload.sh`; Part A answers section in git history. |
| `B-G5` | go-milter session lifecycle assumption WRONG?: quoted-local-part branch never runs in production. | Code comments in `internal/milter/*`. |
| `B-PM12`, `B-PQ1`, `B-PQ10`, `B-PS1`, `B-U2`, `B-PM12` | Postfix 3.7.11 milter/macro/reply handling assumptions (mostly GUESSED). | Code comments citing Postfix source; answers sections in git history. |
| `C-D1`, `C-E2`, `C-K5`, `C-K8`, `C-K9`, `C-M7`, `C-M8`, `C-P31`, `C-P34`, `C-P42`, `C-P8`, `C-Q4`, `C-R4`, `C-S3`, `C-V5`, `C-V6`, `C-V10`, `C-X1` | Build/deploy/component assumptions (mostly GUESSED, some MEASURED). | Answers sections Part C in git history. |
| `D-B3`, `D-S3`, `D-S7` | Store/web/component assumptions. | Answers sections Part D in git history. |

## audit-2026-10-12

| ID | Finding | Status |
|---|---|---|
| `H3` | Queue-reconcile sweep marks delivered mail `bounced` whenever the queue is empty (measured, minutes of scanning, every five minutes). | Fixed forward (sweep rewritten; refs in `internal/logtail/logtail.go:458`). |
| `L22` | `IncrDMARCParseFailures` is read-modify-write losing updates under concurrency. | Fixed: single upsert `CAST(NULLIF(settings.value,'') AS INTEGER) + 1` (`internal/store/dmarc.go:256`). |

## security-audit-2026-10-17 (cited IDs)

| ID | Finding | Status |
|---|---|---|
| `A1` | Every visitor shares one sign-in/reset/link setup limit behind an untrusted proxy (empty `TRUSTED_PROXY_CIDR`). | Fixed forward: text corrected in `security.md` + `links.go` comment; compose default stays empty by owner decision. |
| `A2` | A stolen `global` session could set its own password on the user form and pass the backup check. | Fixed (user form re-asks the signed-in password for add/change/delete, 2026-10-16). |
| `A3`, `A4` | Reset mails per hour; a duplicate-cookie log line printing a link token (unprefixed). | Fixed (A3 per-name buckets; A4 redacted log line). |
| `A8`, `A9` | No log line for a refused sign-in/lockout; IPv6 clients keyed per /128. | Fixed (sign-in refusal logging; /128 keying). |
| `M1` | Level-2 domain limit keyed on the `MAIL FROM` domain before the sender check. | Fixed (keyed on the login's domain). |
| `M2`, `M3` | A refused recipient writing an Inbound row in a stranger's words; one message as a thousand journal rows uncut. | Fixed (Postfix's own tail; recipient dedup + 1 MiB line ceiling). |
| `W1`, `W3` | A custom DMARC report address on the server's name opening an untagged mailbox; the sender-map rebuild not serialised. | Fixed (domain-tagged address, keyed to its domain; serialised rebuild). |
| `I1`, `I2` | The TLS key readable by Postfix through group 10998; a link the entrypoint could follow at the DMARC maps. | Fixed (group 10997; map ownership normalisation). |
| `I3`–`I6`, `X1` | No `pids_limit`; mutable references; no rebuild cadence; `/healthz` public through every proxy fragment; `SECURITY.md` naming the `1.x` line. | Fixed in `2.14.4`/follow-ups (`I3`–`I5` hardened image, pinned refs, rebuild cadence; `I6` and `X1` text/health fixes). |

**Stage H** (S1/S2/S3/S5/CAA — the host) is tracked in `docs/roadmap.md` § `security-audit-2026-10-17`: S3 DMARC done, CAA open with the owner's zone at SmartApe, S1/S2/S5 moot (host decommissioned).

## security-audit-2026-11-05

| ID | Finding | Status |
|---|---|---|
| `E1` | The absent absolute session cap stated in the guide was not under Accepted risks. | Placed under Accepted risks by the owner (2026-11-06). |
| `E2`, `E3` | The named accepted risks hold; dependencies/supply chain current. | Confirmed as written, no action. |

## audit-2026-11-05 (FT IDs)

| ID | Finding | Status |
|---|---|---|
| `FT1` | Five external commands in request/probe paths had no deadline. | Fixed (timeouts on each). |
| `FT3` | The reconcile sweep read the log again per row it closes. | Fixed (batch close, one read per file — `internal/logtail/logtail.go:455`). |
| `FT5`, `FT6`, `FT7`, `FT8`, `FT10` | Outbound log per-domain store queries per fragment; `postqueueTimeout` constant racing the size-cap test; `CreateUserLink` delete condition read as a typo; a failed map rewrite restoring an entry under a new id; thirteen limiter sweepers never stopped (FT10 harmless). | Fixed (per-request cache, constant→`parseTimeout`, typo condition, all-or-nothing rebuild, sweepers stopped). |

**The rest** (`audit-2026-10-12` H1–H4/M1–M21/L1–L22, `code-review-2026-11-05` M1–M2/N1–N4) is in git: every one is fixed forward (2.14.4–2.16.28) and its id may still appear in a code comment; `git log --all -- <file>` recovers the original text.

**Why these files are gone.** The seven removed files (`audit-2026-10-12.md`,
`audit-2026-11-05.md`, `code-review-2026-11-05.md`, `review-2026-12-22.md`,
`security-audit-2026-10-17.md`, `security-audit-2026-11-05.md`,
`assumptions-2026-10-14.md`) were closed audits whose line numbers and file
paths referred to tree revisions that no longer exist. The findings they priced
are fixed forward in releases; the remaining security substance is restated in
`security.md` (§ history, Accepted risks) and `roadmap.md` (Stage H). Anything
else is in git: `git log --all -- <file>` recovers the original text, and
every finding ID above still resolves through this file.
