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

Open (round 5, the owner's question 2026-12-24: «Можем сделать on/off
переключателем, а не выпадающим меню с кнопкой сохранить?»): yes — the
control itself submits, so one click saves and no Save button is needed.
Because a state change must be a native HTML POST with no script required,
the control is a submit, not a JS hook. Two honest shapes are drawn:

- **Вариант 1 — switch** (`mockup-in-domain-filter-v1-switch.png`): a
  sliding toggle that is itself the submit (aria-pressed; the click posts
  the target state). Bulma ships no switch, so it becomes a new `sp-switch`
  component of the kit — the design commit adds it to theme.css and the
  components page, the implementation copies the rule into `panel.css`.
  The knob/track look in the frame is a proposal.
- **Вариант 2 — segmented** (`mockup-in-domain-filter-v2-segmented.png`):
  two joined submit buttons On | Off (`buttons has-addons`, already in the
  vocabulary), one click each. Nothing new enters the kit.

Both keep the state sentence and the help line. Nothing is implemented yet.

Round 5's answer (2026-12-24): **Вариант 1**, «но не ставить его на
отдельную строку» — the switch now shares the label's row (label left,
switch and its state right), as a settings row. `mockup-in-domain-filter-v1-switch.png`
is redrawn so; the separate label+switch lines of the first take are gone.
Round 5's second word (2026-12-24): «большая дырка между подписью и
ползунком — ставить рядом» — the row no longer spreads; the label and the
switch stand adjacent, the state word after the knob.
The switch's knob/track look and the row remain a proposal until the design
commit formalizes them (`sp-switch` + the row in `theme.css`, shown on the
components page).

## The frames

| File | What | SHA-256 |
|---|---|---|
| `mockup-in-domain-1400.png` | Inbound › Domain, 1400 px, 2×: the two closed stacks, the card in the right one | see `hashes.txt` |
| `mockup-in-domain-filter-box.png` | Card 04 alone: On state | see `hashes.txt` |
| `mockup-in-domain-filter-select.png` | The card with its dropdown contents shown: On and Off | see `hashes.txt` |
| `mockup-in-domain-filter-off.png` | The Off state: tag `off`, the unfiltered sentence, the switch off | see `hashes.txt` |
| `mockup-in-domain-filter-v1-switch.png` | **Вариант 1** — the sliding switch that saves on click | see `hashes.txt` |
| `mockup-in-domain-filter-v2-segmented.png` | **Вариант 2** — the joined On \| Off buttons that save on click | see `hashes.txt` |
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

## The batch for approval (round 6, 2026-12-24)

The owner asked to see the whole batch at once. The set is:

| # | Frame | The change it carries |
|---|---|---|
| 1 | `mockup-in-domain-1400.png` | Inbound › Domain: the two closed stacks; card 04 with the switch row |
| 2 | `mockup-in-domain-filter-box.png` | The card, On: the sentence, the label with the switch beside it, the help line |
| 3 | `mockup-in-domain-filter-off.png` | The card, Off: tag `off`, the unfiltered sentence, the switch off |
| 4 | `mockup-in-domains.png` | Inbound › Domains: the *Spam filter* column, a badge per domain (on / off), and box 03 with the server's facts above it |
| 5 | `mockup-help-filter-topic.png` | The Help topic *Spam filter*, rewritten for the switch and the opt-out |

Superseded by the switch: the dropdown frames (`mockup-in-domain-filter-select.png`,
the round-4 On/Off select) and `mockup-in-domains-variant1.png`. The switch
is now part of the kit proper (design commits `1b13343`, `1afb877`:
`sp-switch` + the row in `theme.css`, both states on the components page,
`WIDTH_OK` for the track and the knob); the frames are renders of the
mockup sources. Round 7's lesson (2026-12-24, owner: «зачем ты убрал бокс
с фактами?»): the table column was an addition beside the facts box, not a
replacement for it — `1afb877` restores the box and the two texts that
named it.

## Filter lists: the domain binding's variants (round 8, 2026-12-24)

Task 3 of the same day's work: the lists' entries bind to inbound domains.
The add form gains an *Applies to* selector (All domains / a domain), and
the entry's domain shows in the tables. The half-width tables cannot carry a
fifth column - panel/audit.js flags the scroll at 1280 (69 and 95px) - so
two shapes are drawn, both audit-clean (problems: []):

- **Вариант 1 - столбец** (`mockup-filter-lists-v1-column.png`): a *Domain*
  column, and the two lists stack full width so the tables breathe.
- **Вариант 2 - бейдж** (`mockup-filter-lists-v2-badge.png`): the lists stay
  side by side and the domain rides under each value as a muted line.

Both carry the add form's selector (Note and Applies to share a row of two
equal fields) and the popover sheets' *Domain* row. `render-lists-*.html`
are the render copies; the variant transforms are recorded here.

## The multi-domain pick: two fixes for the ragged pair (round 9)

The owner on the Note|checkboxes pair: «Плохо. Надо либо придумать другой
способ выбирать несколько доменов, либо придумать новую компоновку
карточки.» Both branches are drawn, both audit-clean (732 texts,
problems: []): Вариант 1 (`mockup-lists-pick-v1.png`) - the domain picks
on one line beside Note (the pair stands even, help under each);
Вариант 2 (`mockup-lists-pick-v2.png`) - new box layout: Note joins the
top row as its fourth field and Applies to takes its own full-width line.

## Status

Awaiting the owner's ok on the restored frame 4 (the facts box and the
table column together). Then the implementation: the template, the form
and the toggle reshaping of migration 0017's columns.
