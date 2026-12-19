# Last-send date in the domain's application list — wording choice

Date: 2026-12-19. Task: show the date of the last send (or last SASL login,
per the owner's follow-up «Хотя дата последней отправки нас тоже устроит») in
the Applications table of an outgoing domain.

## Basis

- Mockup under test: `docs/assets/panel-redesign/panel/out-domain.html`
  (Applications box, table columns: Login / May send as / 30 days / Limits).
- Data fact: `send_log.created_at` per `app_login` provides the date;
  `view.FormatAge` is already used on other pages for relative ages.
- Layout decision from this session: a sixth column breaks the «30 days»
  header on both 1280 and 1400 widths, so the date goes as a second line
  inside the «30 days» cell.
- Wording variants compared: `sent …` vs `last send …`, each with a third row
  («quiet», 0 msg) honestly saying `no mail in 90 days` instead of a fake
  date.
- Frames rendered from the variant HTML in `dev/variants/` (mk4.py)
  headless-Edge on vendored Bulma 1.0.4 + panel theme, 2× scale, one window
  per width; they are mockup renders, not container shots.

## Files

| File | What |
|---|---|
| `wording-sent-1400.png` / `wording-sent-1280.png` | Variant «sent 2 h ago» / «sent 2026-11-02» |
| `wording-lastsend-1400.png` / `wording-lastsend-1280.png` | Variant «last send 2 h ago» / «last send 2026-11-02» |

## SHA-256

- `wording-sent-1400.png` `48ed9e35173f11fe54f17b49d14639170268e74b669ad3ac4a576e6475fde376`
- `wording-sent-1280.png` `8326873f3eeaeb8377f233223bcafcfffdc20fb8b50d3fa7caea8bf20f2fe1ad`
- `wording-lastsend-1400.png` `bcd2a4cab371d4857a3fc8f33da983f8e077207d593483ce3aecef3391d2e549`
- `wording-lastsend-1280.png` `8a9090165d9753444f109b27c459a1457381c0fc0fb7f02a23ea50e66f3966c4`

## Status

Awaiting the owner's wording choice; the mockup edit and `design:` commit
follow it.
