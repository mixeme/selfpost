# The spam filter switch: final mockup round

Date: 2026-12-24. Task: the 2026-12-24 inbound work, second of the agreed
order — a domain's own say in spam filtering. Fourth round of frames; the
owner's words on the third (2026-12-24): the half-width card left a hole on
the page, and the dropdown can be simplified to On/Off.

## What these frames settle, and what they do not

Settled and drawn here (design commit `7b8da36`):

- The page's boxes lie as Domain settings does: two `is-6` stacks closed up
  — 01 MX record and 03 Valid recipients left, 02 Upstream and 04 Spam
  filter right. No pair of unequal heights opens a gap; the stacks step at
  their bottom edge, as the accepted page does.
- The card's dropdown is **On / Off**. The state sentence mirrors it; the
  help line says what Off does and that the engine and the down behaviour
  are shown on Inbound domains.
- The server's filter facts stay box 03 of Inbound domains; the Help topic
  speaks of a switch now.

Open: the owner's ok on these frames. Nothing is implemented yet.

## The frames

| File | What | SHA-256 |
|---|---|---|
| `mockup-in-domain-1400.png` | Inbound › Domain, 1400 px, 2×: the two closed stacks, the card in the right one | see `hashes.txt` |
| `mockup-in-domain-filter-box.png` | Card 04 alone: On state | see `hashes.txt` |
| `mockup-in-domain-filter-select.png` | The card with its dropdown contents shown: On and Off | see `hashes.txt` |
| `mockup-in-domain-filter-off.png` | The Off state: tag `off`, the unfiltered sentence, the switch off | see `hashes.txt` |
| `mockup-in-domains-variant1.png` | Inbound domains with box 03 *Spam filter* — the server's facts (round 2, unchanged) | see `hashes.txt` |

`hashes.txt` beside this file carries the SHA-256 of every frame PNG.

## Render devices (render-*.html are not sources of truth)

- All frames: headless Edge over the built mockup pages with their four
  stylesheet links rewritten to local `file:///` copies (vendored Bulma
  1.0.4, Tabler 3.49.0, `shared/brand.css`, `panel/theme.css`).
- `mockup-in-domain-filter-select.png`: the select is shown with `size="2"`
  and a fixed height in the render copy only, so both options can be seen
  at once; the page itself uses a dropdown.
- `mockup-in-domain-filter-off.png`: the render copy swaps the sentence,
  the selected option and the head tag to draw the Off state; the mockup
  source draws the On state only.

Superseded earlier frames kept in git: the round-3 pair-row layout
(`9b3c68e`, replaced by the closed stacks), `mockup-menus-open.png` (the
navbar dropdowns — drawn when "меню" was misread), the long-option
dropdowns of round 3.

## Status

Awaiting the owner's ok. Implementation follows the ok: the template, the
On/Off form and the toggle reshaping of migration 0017's columns.
