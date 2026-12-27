# Inbound › Upstream: Test connection — mockup frames (2026-12-28)

Basis: owner asked for a button in the upstream settings under Inbound to check
the connection and whether the settings are right. Design commit: `e9d50b8`
(`design: Test connection button on the Inbound upstream form`,
`panel/src/in-domain.html`, box 02 Upstream). No `internal/web/` changes yet.

## What the design changes

- Under the TLS help line sits a standard `div.buttons` row: primary
  **Save upstream** and secondary **Test connection** (`button`, icon `ti-plug`,
  already in the vendored subset). No new CSS or `sp-` classes; `outlines.json`
  and `panel.css` are unchanged. `check.py`: 0 violations.
- The secondary button submits the **current values of the form** (`host`,
  `port`, `tls_mode`) with `formaction` to `POST /inbound/domains/{id}/upstream/test`
  — so an edit is tested before it is saved. It carries a native `title` tooltip:
  *Checks host, port and TLS with SMTP and STARTTLS from this server. Sends no
  mail and saves nothing.*
- The result renders inside box 02 Upstream, below the buttons, as the existing
  `notification` (`is-success is-light` with `ti-circle-check`, or
  `is-danger is-light` with `ti-alert-circle`). It stays next to the fields the
  operator is looking at, needs no page scroll, and shows only after a test:
  idle form height is unchanged (347 px); with a result the card is 471 px tall.

## Behaviour the frames accompany (for implementation after acceptance)

- Permission: the same as editing this domain's upstream (`requireInboundDomain`;
  domain admins can test only their own domains). Rate-limited per user against
  repeated clicks. Overall timeout: 10 s. Always QUIT / close cleanly; never
  MAIL FROM / RCPT / DATA, never write the store or Postfix maps.
- Validation of host, port and TLS mode is the same as Save (including Verified
  refusing an IP address). Submitted values are kept in the form on both success
  and failure (and on validation refusal).
- SMTP check from this server: connect to `host:port`, read the `220` banner,
  send `EHLO`, then by TLS mode:
  - **Off**: no STARTTLS; plain SMTP greeting and EHLO must succeed.
  - **Opportunistic (`may`)**: if STARTTLS is offered, do the TLS handshake
    without certificate verification (as Postfix `may`) and report the TLS
    version; if STARTTLS is not offered, still OK, and the result says mail goes
    in clear.
  - **Required (`encrypt`)**: STARTTLS must be offered and the handshake must
    succeed (certificate chain/name not checked); failure if absent or broken.
  - **Verified (`secure`)**: Required plus the certificate chain must verify
    against trusted roots and be valid for `host` (Postfix `secure` level).
- Green/red text is short (2–3 lines at 1440): target `host:port`, mode, what
  succeeded or the concrete failure reason, and `Nothing saved.`

## Checks and files (`hashes.txt`)

- `mockup-upstream-test-form-1440.png` — box 02 at rest, two buttons, no result.
- `mockup-upstream-test-ok-1440.png` — Verified TLS success result.
- `mockup-upstream-test-fail-1440.png` — Verified TLS failure (certificate name
  mismatch); typed values stay in the form.
- `mockup-upstream-test-page-ok-1440.png` — full page at 1440 in the OK state, for
  context of how the taller right stack sits beside the left stack.
- Browser audit (`panel/audit.js` in headless Edge over local vendored CSS):
  3 pages at 1440 and 1280, 734 text nodes checked, `problems: []`.

## Implementation evidence (from real Go templates, 2026-12-28)

- Rendered by `renderSignedIn` in `internal/web/view` with fixtures and local
  `internal/web/view/static` assets (`panel.css`, Bulma, Tabler, fonts).
- `docs/assets/panel-redesign/evidence/in-domain.png` refreshed with the two-button
  Upstream form (1440×965, the page's existing evidence size).
- `impl-upstream-test-ok-1440.png` and `impl-upstream-test-fail-1440.png` — box 02
  of the real `in_domain.html` with `WithUpstreamTest`, byte-for-byte match with
  the accepted mockup crops (layout, spacing, icons, bold lead). The fail frame
  uses the exact production string produced by `checkFail` + `verifySecureCertificate`
  (`certificate is for mx.other.example, not mx.example.org`), which is a few words
  shorter than the mockup's illustrative phrasing and wraps onto 3 lines the same way.
- `panel/audit.js` on the three real-template HTML renders at 1440 and 1280:
  716 text nodes checked, `problems: []`.
- Guards and tests: full `go test ./...` and `go vet ./...` pass on Linux (selfpost2),
  Windows non-logtail `go test` and CI's pinned `staticcheck@2026.2.2` pass.
