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

## Round 2 (owner correction, 2026-12-27)

Owner: «У тебя зазоры по высоте над и под командой разные.» Measured in the browser:
round 1 had 16.5 px above and 4.5 px below (`mt-4` / `mb-1`). Code paragraph changed to
`mt-4 mb-4` (no `check.py` changes, 0 violations); measured gap above = 16.48 px, below = 16.48 px.

Round-2 design commit: `d20742e` (`design: equal vertical gaps above and below the update command on Health`).
Frames: `mockup-health-version-hint-r2-1440.png` (card crop) and `mockup-health-full-r2-1440.png` (full page).

## Round 3 (owner correction, 2026-12-27)

Owner: «Сделать зазор меньше.» Both gaps made smaller while staying equal via `mb-2`
(`check.py` BULMA has no `mt-*` below `mt-4`): lead paragraph `mt-4 mb-2`, command `mb-2`.
Measured in browser: 8.48 px above and 8.48 px below (round 2 was 16.48 px). `check.py` 0 violations.
Round-3 design commit: `8816eb0`; frames: `mockup-health-version-hint-r3-1440.png`
(card crop) and `mockup-health-full-r3-1440.png` (full page).
