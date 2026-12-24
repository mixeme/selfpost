# The per-domain spam filter opt-out on Inbound › Domain

Date: 2026-12-24. Task: the 2026-12-24 inbound work, second of the agreed
order — a domain's own say in spam filtering. The draft frame of the previous
session (`dev/render2/page.png`, uncommitted) gave each domain a filter
address and a down action of its own; this frame shows what replaces them and
why.

## Basis

- Mockups changed by the design commit: `panel/src/in-domain.html` (box 04
  *Spam filter*) and `panel/src/help.html` (the *Spam filter* topic). Built
  copies beside them.
- Why no filter address or down action per domain: Postfix attaches
  `smtpd_milters` to the port's smtpd service and `default_action` to the
  chain entry (`build/postfix-config.sh` writes the chain for the service
  only), and an earlier milter's accept does not shorten the chain —
  Postfix 3.10.13, `src/milter/milter.c:563` `milter_message()` walks the
  list until a non-null reply, and `src/milter/milter8.c:1186-1209`
  `SMFIR_CONTINUE` and `SMFIR_ACCEPT` both break with `def_reply`, null
  outside an error. A per-domain address would take a dispatcher milter that
  proxies to per-domain downstreams; that option is priced for the owner.
- The opt-out the form saves is enforced by the antispam sidecar over the
  maps under `/data/antispam` — the same files the filter lists use. The
  down behaviour stays the server's and covers opted-out domains too; the
  Help topic says so.
- The form carries `sp-form mt-4`, the Account page's way of separating two
  blocks in one box body.
- `outlines.json` is unchanged: the box keeps one body,
  `box[Spam filter]:body`, so `check.py` passes without `--write` and the
  outline guard sees the same skeleton.

## The frame

| File | What | SHA-256 |
|---|---|---|
| `mockup-in-domain-1400.png` | Inbound › Domain at a 1400 px window, 2× scale, light theme: the whole page with the opt-out form in box 04 | `f8d64ffbedcdaffc8f460e50081fbdf7bebffad58c6dbe6c932a39ab9429f552` |
| `mockup-in-domain-filter-box.png` | Box 04 alone, cropped from the 1400 frame: the three server facts, then the form | `4400c3018de51a7d200fd5021d7c0dec31b2cc32aeb86857ce867d013909a69b` |

Render: headless Edge, the built `panel/in-domain.html` with its four
stylesheet links rewritten to local `file:///` copies (vendored Bulma 1.0.4,
Tabler 3.49.0, `shared/brand.css`, `panel/theme.css`); the rewritten page is
kept beside the frame as `render-in-domain.html` and is not a source of
truth.

```
msedge.exe --headless=new --disable-gpu --hide-scrollbars \
  --force-device-scale-factor=2 --window-size=1400,1600 \
  --screenshot=…/mockup-in-domain-1400.png file:///…/render-in-domain.html
```

## What the frame shows, and what it does not

Shows: the form where it sits under the server facts, the fact wording
"unless it opts out below", the help line that keeps the address and the
down behaviour the server's, and the box's own help link. The Help topic's
new text is not in this frame; it is in the design commit.

Does not show: any state of the running container — this is a mockup
render. The select shows the default state (*As on the server*); the
opted-out state is the same control with *Passed to the upstream unfiltered*
chosen.

## Status

Awaiting the owner's ok. Nothing is implemented yet: the columns saved by
the earlier code stay until the implementation reshapes them to the toggle
this frame draws.
