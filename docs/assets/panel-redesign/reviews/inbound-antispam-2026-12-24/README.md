# The spam filter card rework and where the server's state lives

Date: 2026-12-24. Task: the 2026-12-24 inbound work, second of the agreed
order — a domain's own say in spam filtering. Second round of frames: the
owner's word on the first round (2026-12-24) was that a per-domain setting
makes the whole card wrong as drawn ("всю карточку надо теперь целиком
переработать. Иначе её тексты вводят в заблуждение"), and that the server's
spam-filter state belongs on a page of its own — "либо overview для inbound,
либо на страницу про весь сервер" — plus the menus were not shown.

## What these frames settle, and what they do not

Settled by the owner's word and drawn here: box 04 of Inbound › Domain holds
only the domain's own setting — what happens to this domain's mail and the
one control that changes it. The server facts (engine, down behaviour, where
the lists are) leave the card.

Open, and the question asked: which page carries those server facts.
Вариант 1 — Inbound › Domains, box 03 under the table. Вариант 2 —
Server › Health, card 12 at the end of the right stack. The domain page and
its card are the same in both.

## Basis

- The card rework supersedes design commit `1bd9ab2` (its facts moved out);
  the mockup edits of this round are not committed yet — the design commit
  comes with the owner's choice, `check.py --write` and the Help topic's
  text.
- The card: the state sentence ("This domain's mail is screened by the
  server's spam filter before it goes on to the upstream"; the opted-out
  state reads "…goes to the upstream unfiltered"), the select *As on the
  server / Passed to the upstream unfiltered*, and a help line that keeps
  the engine and the down behaviour the server's.
- The side menu keeps its four entries; the *Spam filter* tag now reads the
  **domain's** state, not the server's.
- `mockup-menus-open.png`: the render copy has one injected rule that
  displays the navbar dropdowns (`display: block` on `.navbar-dropdown`) so
  the menu contents can be seen at all; the copy is not a source of truth.
- `outlines.json` is stale in the worktree (both variant pages gained a
  box); it is rewritten in the design commit of the chosen variant only.

## The frames

| File | What | SHA-256 |
|---|---|---|
| `mockup-in-domain-1400.png` | Inbound › Domain, 1400 px, 2×: the reworked card 04 and the side menu | see `hashes.txt` |
| `mockup-in-domain-filter-box.png` | Card 04 alone, cropped from the frame above | see `hashes.txt` |
| `mockup-menus-open.png` | The navbar with every dropdown open: Outbound, Inbound, Server, admin | see `hashes.txt` |
| `mockup-in-domains-variant1.png` | **Вариант 1** — Inbound › Domains with box 03 *Spam filter* under the table | see `hashes.txt` |
| `mockup-health-variant2.png` | **Вариант 2** — Server › Health with card 12 *Spam filter* in the right stack | see `hashes.txt` |

`hashes.txt` beside this file carries the SHA-256 of every frame PNG.

Render: headless Edge over the built mockup pages with their four stylesheet
links rewritten to local `file:///` copies (vendored Bulma 1.0.4, Tabler
3.49.0, `shared/brand.css`, `panel/theme.css`); the rewritten pages are kept
beside the frames as `render-*.html` and are not sources of truth.

## Status

Awaiting the owner's choice of variant. Nothing is implemented yet.
