# Log tailer card on Health

Date: 2026-12-22. Task: RV-M12 of the 2026-12-22 review — the log tailer
idles in silence when `mail.log` is unavailable: the wait loop
(`internal/logtail/follow.go:61-70`) writes nothing, `/healthz` stays green
and delivery lines stay `queued` for good. The owner chose a row in a
**Log tailer card** on Health (answer, 2026-12-22: «Строка в карточке
“Log tailer”»).

## Basis

- Accepted mockups: `docs/assets/panel-redesign/panel/src/health.html` and
  `panel/help.html` (their built copies beside them).
- The card follows the shape of Sender check (03): a table of periods and a
  body that says what the numbers are and where they come from — the same
  reading, in the same stack.
- Data already recorded: the tailer counts a stretch it could not read in
  `delivery_log_days.tailer_blind_seconds` (`store.AddTailerBlind`,
  `blindness` in `follow.go`), kept for a year (migration 0007). One short
  gap is a log rotation and is not counted (`blindMin`, 3 s). Nothing new is
  stored for this card; the warning threshold (five minutes, as the review
  names it) is the panel's.
- Placement: between Sender check (03) and Hostname (06 after the shift), so
  the left stack keeps its order of importance and the alternating left/right
  numbering of the cards is preserved. Every card after the new one moves up
  one number: certificate 04→05, hostname 05→06, notification mail 06→07,
  machine 07→08, configuration 08→09, test message 09→10, version 10→11.
- `outlines.json` rewritten with `check.py --write`: the only structural
  change is `box[Log tailer]:table+body` inserted in the left stack.

## The frame

| File | What | SHA-256 |
|---|---|---|
| `mockup-health-1400.png` | Health, 1400 px window, 2× scale, light theme: the new 04 Log tailer card in the left stack | `62d8ab7e5c34f79a1a623fe2f0f1309732c4b340c5fd30f6a35ed8c42a31530e` |
| `mockup-health-1280.png` | The same at 1280 px: two columns still side by side, the last width before Bulma folds them | `7895e481eb0968a9e1126b9366e77c9b6d70bcf4f973ab2ac34cc84a1cc75cb2` |
| `mockup-health-log-tailer-card.png` | The new card alone, cropped from the 1400 frame between Sender check above and Hostname below: the table of periods, the `reading` verdict tag and the body | `2857e6cf2cb35f0d1885e6da36204d98f3e6d91a4c8ee8bb411667072f10d38f` |

Render: headless Edge, the built `panel/health.html` with its four
stylesheet links rewritten to local `file:///` copies (vendored Bulma 1.0.4,
Tabler 3.49.0, `shared/brand.css`, `panel/theme.css`), so the frame shows the
real theme, not a CDN guess — the rewritten page is kept beside the frame as
`render-health.html` and is not a source of truth.

Command:

```
msedge.exe --headless=new --disable-gpu --hide-scrollbars \
  --force-device-scale-factor=2 --window-size=1400,3200 \
  --screenshot=…/mockup-health-1400.png file:///…/render-health.html
```

## What the frame shows, and what it does not

Shows: the card is where it is meant to be, numbered 04, with the same
table+body shape as Sender check; the numbers to its right and left keep
their alternation; the verdict tag reads `reading` when the file is being
read now (a warning tag when it has not been read for five minutes, a
`reading` tag otherwise), and the help link points at the new topic.

Does not show: any state of the running container — this is a mockup render.
The warning state is a variant of the same card, not drawn here. The card's
implementation comes only after the owner's explicit ok to this frame.

## Status

Awaiting the owner's ok. Nothing is implemented yet.
