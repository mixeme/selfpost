# The spam filter card: final mockup round

Date: 2026-12-24. Task: the 2026-12-24 inbound work, second of the agreed
order — a domain's own say in spam filtering. Third round of frames; the
owner's words on the second (2026-12-24): variant 1 is chosen (the server's
filter facts live on Inbound domains); "меню" meant the card's own select
dropdown, not the navbar; and the card must not span the page.

## What these frames settle, and what they do not

Settled and drawn here (design commit `9b3c68e`):

- The card holds only the domain's state and control: the state sentence,
  the select *As on the server / Passed to the upstream unfiltered*, a help
  line pointing at Inbound domains, the save button. The head tag reads the
  domain's state.
- The card is half width, beside *Valid recipients* — a second form, as the
  layout contract requires of what stands beside a narrow form. The page
  reads in two pair rows: 01 MX record | 02 Upstream, then 03 Valid
  recipients | 04 Spam filter.
- The server's filter facts (engine, down behaviour, where the lists are)
  are box 03 of Inbound domains; the Help topic says the same. The Health
  variant is withdrawn.

Open: the owner's ok on these frames. Nothing is implemented yet.

## The frames

| File | What | SHA-256 |
|---|---|---|
| `mockup-in-domain-1400.png` | Inbound › Domain, 1400 px, 2×: the new pair-row layout with the half-width card | see `hashes.txt` |
| `mockup-in-domain-filter-box.png` | Card 04 alone: the default state (*As on the server*) | see `hashes.txt` |
| `mockup-in-domain-filter-select.png` | The card with its dropdown contents shown: both options of the select | see `hashes.txt` |
| `mockup-in-domain-filter-off.png` | The opted-out state: tag `off`, the unfiltered sentence, the second option | see `hashes.txt` |
| `mockup-in-domains-variant1.png` | Inbound domains with box 03 *Spam filter* — the chosen home of the server's facts (round 2, unchanged) | see `hashes.txt` |

`hashes.txt` beside this file carries the SHA-256 of every frame PNG.

## Render devices (render-*.html are not sources of truth)

- All frames: headless Edge over the built mockup pages with their four
  stylesheet links rewritten to local `file:///` copies (vendored Bulma
  1.0.4, Tabler 3.49.0, `shared/brand.css`, `panel/theme.css`).
- `mockup-in-domain-filter-select.png`: the select is shown with `size="2"`
  and a fixed height in the render copy only, so both options can be seen
  at once; the page itself uses a dropdown. The option rows and their
  highlight are the browser's own rendering of the same control.
- `mockup-in-domain-filter-off.png`: the render copy swaps the sentence,
  the selected option and the head tag to draw the opted-out state; the
  mockup source draws the default state only.

Superseded earlier frames kept in git: `mockup-menus-open.png` (the navbar
dropdowns — drawn when "меню" was misread), `mockup-health-variant2.png`
(withdrawn variant), `mockup-in-domain-filter-select.png` of the first crop.

## Status

Awaiting the owner's ok. Implementation follows the ok: the template, the
form and the toggle reshaping of migration 0017's columns.
