# AGENTS.md — working in this repository

SelfPost is written by AI agents under its maintainer's direction
([development.md](docs/development.md) § Authorship and disclosure). This file
is the maintainer's standing working agreement, for any agent in any tool.
Process and mechanics live in [development.md](docs/development.md), open work
in [roadmap.md](docs/roadmap.md). Where a rule here conflicts with a generic
default elsewhere, this file wins: these are the maintainer's own decisions.

## Working with the maintainer

- He follows sessions from his phone and decides from pictures. Show a page,
  mockup or variant as a rendered PNG sent to him as a file; prompts that need
  a browser pane never reach him and stall the work — never wait on one.
- **One question at a time**, each with a recommendation and the reason; never
  list several pending decisions together, including in a closing summary. He
  answers «Да», «Вариант N» or corrects.
- Answer him in Russian. «Дай сводку» = short status: done (with commits),
  findings that matter, what is left. A mechanism question gets a plain answer
  first, after checking the code or the source.

## Once a plan is agreed

His standing rule (2026-10-14/15): «Продолжай без моего да. Коммиты на каждом
шаге. Делай всё, что запланировано. Остановка только в случае, когда нужно моё
решение.» «Вопросы про резку не задавай, просто режь.»

- Work the plan's checklist lines in order, end to end, without asking before
  each step; one commit per step ([development.md](docs/development.md) § Plan
  checklists), push, roll out where the code changed.
- Cut the versions the plan names without asking. His «режем» authorises the
  cut at the **end** of the agreed sequence — reviews, e2e and rollout come
  first; it is not permission to skip them.
- Stop and ask (one question, with a recommendation) only when the plan does
  not decide something, a finding contradicts it, or a step would go outside
  it — deleting server data, touching published images, and the like.
- Outside an agreed plan, no commits without an explicit instruction
  ([.cursor/rules/agent-rules.mdc](.cursor/rules/agent-rules.mdc)).

## Reports

Every finding carries an action with its cost and a recommendation, including
the cheapest honest option. "Not doing" is allowed only with an argument that
answers «почему» in two lines; a "not planned" list is not a parking lot.

## Evidence, not guesses

- Before designing around another program's behaviour, read its documentation
  or source at the version the image runs, and cite component, version, file
  and function in the code comment ([development.md](docs/development.md) §
  Code that relies on another component's behaviour). Never present a guess or
  a composed fixture as a fact.
- Operator-facing numbers (memory, limits, sizing) are measured at rest **and**
  under load made for the purpose, for every option combination; the boundary
  is found by test, and anything unmeasured is named as an allowance with its
  size.
- Claims about mail activity come from `send_log` in the database, never from
  `docker logs`: logs start at the last container recreation and say nothing
  about what happened before it.

## Panel design

- A visual change is mockup-first: edit only the mockup, commit `design: …`,
  show the rendered result and get his explicit ok before the implementation
  commit — CI's `design-first` enforces the separation. The contract is
  [.cursor/rules/panel-design.mdc](.cursor/rules/panel-design.mdc); a missing
  component, state or layout means stop and ask, never approximate.
- Never edit a guard (`check.py`, `outlines.json`, `legacy_pages.txt`, guard
  tests) to make work pass. When his own dated decision changed the design or
  the routes and a guard still encodes the old state, the guard may be updated
  in a separate commit that quotes that decision and touches nothing else.
- No box or text that only fills space. When one defect is found, measure all
  screens and fix the cause
  ([docs/plans/panel-redesign.md](docs/plans/panel-redesign.md)).

## Release policy

- The only live installation is his own: breaking changes (URLs, schema, file
  formats) are cheap — state the consequence in one line. No migration paths,
  upgrade gates or compatibility shims for hypothetical operators.
- Published git tags and registry images are history: never move, delete or
  re-publish them; a defect in one is fixed forward in the next version
  ([development.md](docs/development.md) § Release image).
- Never pin distribution packages' user/group ids; our only fixed id is the
  `selfpost` group, 10998 (outside the 100-999 system range).
- Every version cut gets its tag and its image; a GitHub Release is published
  only when he asks.

## The maintainer's machines

Access details and credentials live outside this repository; in his checkout
`dev/` (gitignored) holds the local state, machines and mechanics.

- The test servers are shared with his other projects (Carrel, Wynd): never
  touch their containers, data, ports or files — SelfPost's own only.
- ssh and rollouts to the SelfPost test servers are standing permission
  (2026-10-09/11); keep a rollback copy (DB, compose) before each rollout.
  Anything beyond that needs his go-ahead.
- His DNS for the project zone is at SmartApe, where a record name without a
  trailing dot is relative and gets the zone appended: give him either the
  relative part or the full name with the trailing dot, and verify the result
  on ns2.smartape.ru.
