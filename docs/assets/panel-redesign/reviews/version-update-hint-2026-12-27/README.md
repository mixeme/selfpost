# Version card update hint — mockup frame (2026-12-27)

Basis: owner asked whether the panel should also hint how to run the host update.
Design commit: `ee12017` (`design: Health Version card shows how to run the update on the host`,
`panel/src/health.html` box 11 Version, in the update-available state). No `internal/web/` changes yet.

What the mockup adds to the existing CHANGELOG line in box 11 Version:
- `On the host, in the project folder, run:` + `./update.sh <published>` in `<code>`;
- one help line: backs up first, keeps compose edits, updates `antispam/`, and links
  *One-line fetch in the guide* (guide § Upgrading) for installs that do not have `update.sh` yet.

check.py: 0 violations. Overflow of boxes at 1440 and 1280: none.

Files (`hashes.txt` has sha256 of each):
- `mockup-health-version-hint-1440.png` — box 11 Version crop at 1440 (decision frame).
- `mockup-health-full-1440.png` — whole Health page at 1440 for context.
