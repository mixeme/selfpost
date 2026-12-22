# go-milter v0.4.1, as SelfPost builds it

This is github.com/emersion/go-milter at v0.4.1 (BSD 2-Clause, `LICENSE`),
copied from the Go module cache, with two changes. The main module takes it
through a `replace` in its `go.mod`; the module path stays the upstream one.
Left out of the copy: `cmd/` (a command-line tool SelfPost does not build) and
the protocol notes (`milter-protocol*.txt`).

## The change: headers are not kept

`session.go`, `Process()`, cases `CodeHeader` and `CodeEOH`. Upstream adds
every header of a session to a map (`m.headers`) that it empties only on
ABORT, and hands that map to the backend's `Headers` at the end of the
headers. Postfix bounds one header (60000 bytes with milters) but not their
number, so a message of nothing but headers, up to `message_size_limit`,
was held whole by the library in every milter that receives headers - the
sender check, the DKIM signer and the journal milter on 465/587, the inbound
journal milter on port 25 - on top of what the milters keep themselves
(security review of panel-dkim-signing, 2026-10-16).

Patched, `CodeHeader` hands each header to the backend's `Header` and keeps
nothing; `CodeEOH` hands `Headers` an empty map. No SelfPost milter reads
that map: the sender check and the signer keep the headers they need
themselves (internal/milter, `senderSession`, `signSession`), and the journal
milters do not implement `Headers`.

The client side (`client.go`, used by the unit tests) is unchanged.

One test changed with this, `client_test.go` `TestMilterClient_UsualFlow`:
it asserted that `Headers` receives the three headers the client sent, which
is what upstream's map does and what this patch stops doing. It now asserts
what the patch does - an empty map - and the rest of the flow (body, modify
actions) still runs. Before, the vendored module's test was red and went
unnoticed because the root `go test ./...` does not run this module
(review 2026-12-22, RV-M22).

## The change: the packet checks of upstream v0.5.0

`session.go`, ported from v0.5.0 (review 2026-12-22, RV-M9), which v0.4.1
lacks and which is what a malformed packet on the socket needs:

- `readPacket` refuses a zero-length packet and one longer than
  `maxPacketSize` (1 MiB) before allocating its slice;
- `CodeConn` checks `len(msg.Data) < len(hostname)+2` before reading the
  family byte, and `CodeMacro` checks the data is not empty - the two places
  that indexed a packet without a check;
- `HandleMilterCommands` recovers from a panic, logging it with the stack, so
  a panic in a backend or in parsing one packet ends that connection and not
  the panel's process.

Not ported from v0.5.0: the `Server.SymList` macro negotiation (`server.go`,
`session.go` `CodeOptNeg`). No SelfPost milter asks for macros by name; it
reads the ones Postfix always sends (`macro()` in internal/milter).

## Taking a new upstream version

Copy the files again, apply both changes above, and keep this note. Read the
new `session.go` first: if upstream bounds or drops the map itself, the first
change - and this copy - may go; the packet checks go with upstream's text.
