# Last-send date in the domain's application list

Date: 2026-12-19. Task: show when an application last sent mail in the
Applications table of an outgoing domain. The owner's earlier follow-up:
«Хотя дата последней отправки нас тоже устроит» (no SASL login date needed).

## Final decision (owner, 2026-12-19)

«Лучше будет столбец отдать под последнюю отправку, а статистику перенести в
карточку приложения поближе к настройке лимитов.»

So: the table's third column becomes **Last send**; the 30-day window stats
leave the table and the application page's head, and appear on the
application page under the Rate limit box. Mockup commit `84b09ea` (`design:`).

## Basis

- Mockup under test: `docs/assets/panel-redesign/panel/out-domain.html`
  (Applications box) and `out-app.html` (Rate limit box).
- Data fact: `send_log.created_at` per `app_login` provides the date;
  `view.FormatAge` is already used on other pages for relative ages.
- Retention fact: `send_log` keeps 90 days by default
  (`store.SendLogRetentionDaysDefault`), configurable 7–365 in
  Server › Settings. A row with no send therefore says `no send in N days`
  with N = the actual retention, never a fake date.
- Why not a second line in the old stats cell: the column header said
  «30 days» while the date could be older than that window (up to the
  retention), so one cell would mix two different windows.
- Frames: headless-Edge render of the built mockups on vendored Bulma 1.0.4 +
  panel theme, 2× scale, one window per width; mockup renders, not container
  shots.

## Files and SHA-256

Final mockup frames (the decision above):

| File | What | SHA-256 |
|---|---|---|
| `mockup-out-domain-1400.png` | Domain page: Last send column, three rows incl. «quiet» | `342616417df74f008aa6e3333c056c7afb05c1205b5410d41429f6f2947b96b2` |
| `mockup-out-domain-1280.png` | Same, 1280 px | `a7ab1b914d19a3c7e5049c73eacebf9cb579b4f20856ec5f81c569e8786ee9db` |
| `mockup-out-app-1400.png` | Application page: stats under Rate limit, no head lead | `940792c0e8d13e8f2f8de7b8ed18c745fad2320482dbc758953f4006ebd87fca` |
| `mockup-out-app-1280.png` | Same, 1280 px | `f1e474965719b1da8f926a40ac43fe6b88457d7dd53e1d0014d4a5c2b1dc6ba1` |

Earlier wording study (superseded by the decision above, kept for the record):

| File | What | SHA-256 |
|---|---|---|
| `wording-sent-1400.png` | «sent 2 h ago» / «sent 2026-11-02», second line in the 30 days cell | `48ed9e35173f11fe54f17b49d14639170268e74b669ad3ac4a576e6475fde376` |
| `wording-sent-1280.png` | Same, 1280 px | `8326873f3eeaeb8377f233223bcafcfffdc20fb8b50d3fa7caea8bf20f2fe1ad` |
| `wording-lastsend-1400.png` | «last send 2 h ago» / «last send 2026-11-02» | `bcd2a4cab371d4857a3fc8f33da983f8e077207d593483ce3aecef3391d2e549` |
| `wording-lastsend-1280.png` | Same, 1280 px | `8a9090165d9753444f109b27c459a1457381c0fc0fb7f02a23ea50e66f3966c4` |

## Status

Accepted by the owner (2026-12-19: «Принимаем.») and implemented. The
implementation's evidence frames, rendered from the real templates and
fixtures (headless Edge, 2×, one window per width), are in
`docs/assets/panel-redesign/evidence/`:

| File | SHA-256 |
|---|---|
| `out-domain-last-send-1400.png` | `1195f9c16ad87d5df8a854534842dcfb284be91c64d5080a7a2302cd68d3d699` |
| `out-domain-last-send-1280.png` | `2330bd94093ac1819b649285039fa46bccf03a6eb184902af94d0059eadac187` |
| `out-app-stats-under-limits-1400.png` | `22915e8440a2e0748eb38ee007646c1a2b849486db62a6c1ad368b64947fe05d` |
| `out-app-stats-under-limits-1280.png` | `ed7b0d7104f77ee01b8f6636be6391b57cea4f37b7715ac94e41db8c3576b2df` |

These are local renders of the templates, not container shots (no Docker on
the maintainer's machine); `go test ./...`, `go build ./...` and `go vet
./...` are green on the final version.
