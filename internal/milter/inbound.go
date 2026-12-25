package milter

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net"
	"net/textproto"
	"regexp"
	"strings"

	"github.com/emersion/go-milter"

	"github.com/mixeme/selfpost/internal/mailhdr"
	"github.com/mixeme/selfpost/internal/store"
)

// InboundStore is what the inbound journal milter needs: the journal itself
// and the inbound domains with their spam filter switches, since port 25 also
// takes mail that is not the relay's and every recipient is judged by its own
// domain's setting. *store.Store satisfies it; tests substitute a fake.
type InboundStore interface {
	InsertInboundSpamMessage(e store.InboundSpamEntry, rcpts []store.InboundRecipient) error
	GetInboundDomainByName(name string) (store.InboundDomain, error)
	ForgetInboundQueueID(queueID string) error
}

// inboundSession is the inbound journal milter: the last milter on port 25,
// after the optional external filter. It decides every recipient by its own
// domain's spam filter setting (owner, 2026-12-25: «чтобы спам-фильтр работал
// так, как выставлены настройки домена») and writes one journal row per
// recipient of the message Postfix goes on to queue.
//
// The filter refuses nothing itself (its milter runs with no_action, see
// deploy/antispam): its verdict arrives here as headers, and a recipient
// whose domain keeps the filter is taken off the envelope when the filter
// would not let the message through to it - a deny entry for that domain, or
// a reject verdict. A recipient of a domain switched off takes the message as
// it arrived. The message itself is refused only when no recipient is left,
// with the deny list's reply; the copies taken off go quietly (a bounce would
// reach a sender that spam forges) and are in the journal as refusals.
//
// Postfix 3.10.13, src/milter/milter.c, milter_message(): the milters are
// asked in turn while the reply is null, so one that refuses is the last
// asked; src/milter/milter8.c:1538, SMFIR_DELRCPT takes a recipient off at
// end-of-message; milter8_comm_error(): default_action=accept gives no reply
// when this milter cannot answer - a failure here never holds up mail.
type inboundSession struct {
	milter.NoOpMilter
	rec InboundStore
	// key is what the filter signs each message with (FilterSignature), or
	// empty when no filter is attached. A verdict is read only next to a
	// signature that fits: the filter is attached so that mail flows when it is
	// down, and then the verdict headers of a message are whatever its sender
	// wrote.
	key string

	// clientIP is taken at Connect and again from {client_addr} with every
	// MAIL FROM: a session the library made after a non-continue reply never
	// sees Connect (see session.MailFrom in milter.go).
	clientIP string

	from    string
	rcpts   []rcptOne
	subject string
	action  string // X-Rspamd-Action
	result  string // X-Spamd-Result
	seen    bool   // any verdict header of the filter
	sig     string // X-SelfPost-Filter
}

// rcptOne is a recipient as Postfix logs it - the journal rows find the
// delivery lines by that spelling - and as the envelope has it: a recipient
// is taken off the envelope the way it came, quoted local part and all.
type rcptOne struct{ raw, logged string }

func (s *inboundSession) Connect(host, family string, port uint16, addr net.IP, m *milter.Modifier) (milter.Response, error) {
	if addr != nil {
		s.clientIP = addr.String()
	}
	return milter.RespContinue, nil
}

// MailFrom starts a message: a connection may carry several.
func (s *inboundSession) MailFrom(from string, m *milter.Modifier) (milter.Response, error) {
	s.reset()
	if ip := clientAddr(m); ip != "" {
		s.clientIP = ip
	}
	s.from = cleanAddress(from)
	return milter.RespContinue, nil
}

// RcptTo keeps the recipient as Postfix logs it, so that the delivery lines
// that carry the upstream's answer find the row (recipientAsLogged): a quoted
// local part that needs no quotes is written without them.
//
// A recipient given twice - in any case - is one row, as on the outbound side
// (session.RcptTo): Postfix accepts a repeated RCPT up to
// smtpd_recipient_limit and sends the milter each, and one message used to be
// a thousand rows (security audit 2026-10-17, M3).
func (s *inboundSession) RcptTo(rcpt string, m *milter.Modifier) (milter.Response, error) {
	to := recipientAsLogged(rcpt)
	for _, have := range s.rcpts {
		if strings.EqualFold(have.logged, to) {
			return milter.RespContinue, nil
		}
	}
	s.rcpts = append(s.rcpts, rcptOne{raw: rcpt, logged: to})
	return milter.RespContinue, nil
}

// Header keeps the first Subject, the filter's verdict and its signature.
// Postfix hands the message to its milters one after another at
// end-of-message, each seeing what the one before added, which is how the
// filter's headers arrive here. The filter replaces headers of these names, so
// the last one read is its own - when it is up. Whether it was is decided at
// end-of-message, by the signature.
//
// Postfix 3.10.13, src/milter/milter.c, milter_message(), hands each milter the
// queue file from the start of the content; src/milter/milter8.c,
// milter8_message(), reads it with rec_get(), which follows the pointer
// records src/cleanup/cleanup_milter.c, cleanup_add_header(), leaves after
// the last header for a header the milter before added.
// rspamd 4.2.2 (as 3.11.0), src/plugins/lua/milter_headers.lua, routines x-spamd-result
// and x-rspamd-action: remove = 0, every instance
// (src/libserver/milter.c, rspamd_milter_remove_header_safe()), and the new
// one added at the end (order -1, ADDHEADER) - when skip_wanted() does not
// skip the routine (skip_local, skip_authenticated).
func (s *inboundSession) Header(name, value string, m *milter.Modifier) (milter.Response, error) {
	switch textproto.CanonicalMIMEHeaderKey(name) {
	case "Subject":
		if s.subject == "" {
			s.subject = mailhdr.DecodeSubject(value)
		}
	case "X-Rspamd-Action":
		s.action, s.seen = value, true
	case "X-Spamd-Result":
		s.result, s.seen = value, true
	case signatureHeader:
		s.sig = strings.TrimSpace(value)
	}
	return milter.RespContinue, nil
}

// SignatureHeader is the header the filter signs a message in
// (deploy/antispam/rspamd/milter_headers.conf writes it).
const SignatureHeader = "X-SelfPost-Filter"

var signatureHeader = textproto.CanonicalMIMEHeaderKey(SignatureHeader)

// FilterSignature is what the filter writes into SignatureHeader for a message:
// the HMAC-SHA256 of its queue id under the key SelfPost shares with the
// filter, in hex. The key is used as the text it is stored as. A signature
// fits one queue id, so the header going on to the upstream with the mail
// gives nothing to whoever reads it there.
//
// Measured, not read: what rspamd 3.11 writes for a key and a queue id was
// taken in a throwaway container on 2026-10-12
// (TestFilterSignatureIsWhatTheFilterWrites); rspamd 4.2.2-0 wrote the
// HMAC-SHA256 openssl computes, on 2026-10-17 (security audit, S4).
func FilterSignature(key, queueID string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(queueID))
	return hex.EncodeToString(mac.Sum(nil))
}

// signed reports whether the message carries the filter's signature for its
// queue id. No key, no queue id or no signature is "no".
func (s *inboundSession) signed(queueID string) bool {
	if s.key == "" || queueID == "" || s.sig == "" {
		return false
	}
	return hmac.Equal([]byte(strings.ToLower(s.sig)), []byte(FilterSignature(s.key, queueID)))
}

// Body fires at end-of-message: the message is about to be queued for its
// upstream. "Continue" lets it through as "accept" would, and keeps this
// session for the connection's next message.
//
// The queue id: Postfix 3.10.13, src/global/mail_params.h, DEF_MILT_EOD_MACROS
// "i", answered by src/cleanup/cleanup_milter.c, cleanup_milter_eval(). The
// rest as session.Body in milter.go.
func (s *inboundSession) Body(m *milter.Modifier) (milter.Response, error) {
	// The queue id is known only now, and with it whether the verdict headers
	// read on the way here are the filter's. The rows keep it: the delivery
	// lines that put the upstream's answer on them name it (logtail).
	queueID := macro(m, "i")
	if !s.signed(queueID) {
		s.seen = false
	}
	resp := s.record(queueID, m)
	s.reset()
	return resp, nil
}

func (s *inboundSession) Abort(m *milter.Modifier) error {
	s.reset()
	return nil
}

func (s *inboundSession) reset() {
	s.from, s.rcpts, s.subject = "", nil, ""
	s.action, s.result, s.seen, s.sig = "", "", false, ""
}

// The reply the sender gets when no recipient may take the message. The deny
// text is the one the filter lists are recognised by in the journal
// (internal/inbound, denyReplyMark); the spam one is for a reject verdict.
const (
	denyRefusal = "Refused by this server's deny list"
	spamRefusal = "Message refused by the spam filter"
)

// envelope is the one thing this milter changes of a message: a recipient
// taken off at end-of-message (go-milter's Modifier.DeleteRecipient, one
// SMFIR_DELRCPT packet - third_party/go-milter/modifier.go). Tests record the
// calls; the interface keeps the session from reaching into the library's
// Modifier for anything else.
type envelope interface{ DeleteRecipient(string) error }

// record decides every recipient by its own domain's spam filter setting and
// writes the rows; the copies that may not take the message are taken off the
// envelope first (Postfix 3.10.13, src/milter/milter8.c:1538, SMFIR_DELRCPT),
// and the message itself is refused only when nothing is left of it.
//
// The rows: one per recipient at an inbound domain, kept and taken off alike,
// with the queue id of the message - "queued" on the ones that go on, and
// "held" when the filter's verdict had Postfix hold it (src/cleanup/
// cleanup_milter.c: a milter's HOLD puts the message in the hold queue, which
// qmgr does not schedule). Older rows of a queue id Postfix uses again are
// detached first. With no queue id (none came) the rows have no result:
// nothing could report one. Other recipients of port 25 (a DMARC report
// address at the server's own name) are not the relay's mail and get no row.
// Failures are logged, never propagated.
func (s *inboundSession) record(queueID string, m envelope) milter.Response {
	action, detail := "", ""
	var deniedAll bool
	denied := map[string]bool{}
	if s.seen {
		action, detail = rspamdVerdict(s.action, s.result)
		deniedAll, denied = listDeny(s.result)
	}
	base := store.InboundSpamEntry{
		ClientIP: s.clientIP,
		From:     s.from,
		Subject:  s.subject,
		Engine:   store.SpamEngineSelfPost,
	}
	if s.seen {
		base.Engine, base.Detail = store.SpamEngineRspamd, detail
	}
	if queueID != "" {
		if err := s.rec.ForgetInboundQueueID(queueID); err != nil {
			log.Printf("inbound-journal: detach older rows of %s: %v", queueID, err)
		}
	}

	// The refused copies are kept apart by the reason in the row: the deny
	// list's reply (which Inbound > Filter lists counts an entry's hits by,
	// internal/inbound, denyReplyMark) or the filter's verdict.
	var kept, goneDeny, goneSpam []store.InboundRecipient
	var goneRaw []string
	alive := false
	for _, to := range s.rcpts {
		domain := domainOf(to.logged)
		d, err := s.rec.GetInboundDomainByName(domain)
		if err != nil {
			// Not a relay domain - not this journal's mail and not the
			// filter's to judge; it goes on untouched.
			alive = true
			continue
		}
		if !d.InboundAntispam {
			// The domain's own setting decides: a switched-off domain's mail
			// arrives as it sent it.
			alive = true
			kept = append(kept, store.InboundRecipient{Domain: domain, To: to.logged})
			continue
		}
		// A switched-on one is refused a copy the filter would not let
		// through to it - the deny list for that domain (an entry for all of
		// them, or bound to it) or a reject verdict.
		switch {
		case deniedAll || denied[domain]:
			goneDeny = append(goneDeny, store.InboundRecipient{Domain: domain, To: to.logged})
			goneRaw = append(goneRaw, to.raw)
		case action == "reject":
			goneSpam = append(goneSpam, store.InboundRecipient{Domain: domain, To: to.logged})
			goneRaw = append(goneRaw, to.raw)
		default:
			alive = true
			kept = append(kept, store.InboundRecipient{Domain: domain, To: to.logged})
		}
	}

	if !alive && len(s.rcpts) > 0 {
		// Nothing is left of the message: the sender is told, once, rather
		// than accepted and silently emptied. The reply carries the deny
		// list's text whenever it had a say, which the journal recognises.
		reply := spamRefusal
		if len(goneDeny) > 0 {
			reply = denyRefusal
		}
		log.Printf("inbound-journal: %s -> all %d recipients refused: %s", s.from, len(goneRaw), reply)
		return milter.NewResponseStr('y', "554 5.7.1 "+reply)
	}
	for _, raw := range goneRaw {
		if err := m.DeleteRecipient(raw); err != nil {
			log.Printf("inbound-journal: take %s off the envelope: %v", raw, err)
		}
	}

	writes := []struct {
		rows     []store.InboundRecipient
		decision string
		upstream string
		detail   string
	}{
		{kept, store.SpamDecisionAccept, store.UpstreamQueued, base.Detail},
		{goneDeny, store.SpamDecisionReject, "", denyRefusal},
		{goneSpam, store.SpamDecisionReject, "", base.Detail},
	}
	for _, w := range writes {
		if len(w.rows) == 0 {
			continue
		}
		e := base
		e.Decision, e.Detail = w.decision, w.detail
		// With no queue id (none came) the rows have no result: nothing
		// could report one.
		e.QueueID, e.Upstream = queueID, w.upstream
		if queueID == "" {
			e.Upstream = ""
		}
		if s.seen && action == "quarantine" && w.decision == store.SpamDecisionAccept {
			e.Decision, e.Upstream = store.SpamDecisionQuarantine, store.UpstreamHeld
		}
		if err := s.rec.InsertInboundSpamMessage(e, w.rows); err != nil {
			log.Printf("inbound-journal: record %s -> %d recipients: %v", s.from, len(w.rows), err)
		}
	}
	return milter.RespContinue
}

// listDeny reads the filter lists' deny symbols out of the verdict: an entry
// that applies to every domain ("all=<value>", the matched bare key) and one
// bound to a single domain ("pair=<value>|<domain>", the matched key of the
// pair atom - deploy/antispam/rspamd/multimap.conf). The options are what
// milter_headers writes between brackets after a symbol's weight: routine
// x-spamd-result's '%s(%.2f)[%s]' per symbol.
var listDenySymbol = regexp.MustCompile(`SELFPOST_DENY_[A-Z]+\((-?[0-9.]+)\)\[([^\]]*)\]`)

func listDeny(result string) (all bool, domains map[string]bool) {
	domains = map[string]bool{}
	for _, m := range listDenySymbol.FindAllStringSubmatch(result, -1) {
		for _, opt := range strings.Split(m[2], ",") {
			switch {
			case strings.HasPrefix(opt, "all="):
				all = true
			case strings.HasPrefix(opt, "pair="):
				if i := strings.LastIndexByte(opt, '|'); i > 0 {
					domains[strings.ToLower(opt[i+1:])] = true
				}
			}
		}
	}
	return all, domains
}

// What the journal keeps of a verdict: enough to see why, on one line.
const (
	verdictMaxSymbols = 6
	verdictMaxBytes   = 255
)

// ListSymbolPrefix starts the names of the symbols the filter lists' rules add
// (deploy/antispam/rspamd/multimap.conf): SELFPOST_ALLOW_IP, _FROM, _DOMAIN.
const ListSymbolPrefix = "SELFPOST_"

// rspamd 4.2.2 (as 3.11.0), src/plugins/lua/milter_headers.lua, routine x-spamd-result:
// string.format('default: %s [%.2f / %.2f]', ...), then one
// '%s(%.2f)[%s]' per symbol, joined by '; '.
var (
	// "default: False [7.20 / 15.00]" - the score and the reject threshold.
	rspamdScore = regexp.MustCompile(`\[(-?[0-9]+(?:\.[0-9]+)?) / (-?[0-9]+(?:\.[0-9]+)?)\]`)
	// "BAYES_SPAM(5.10)[100.00%]" - a symbol and its weight.
	rspamdSymbol = regexp.MustCompile(`([A-Z][A-Z0-9_]{1,63})\((-?[0-9]+(?:\.[0-9]+)?)\)`)
)

// rspamdVerdict reduces the filter's headers to an action and a one-line
// summary: the action, the score against the threshold, and the first few
// symbols that carried weight. It reads only what it recognises - the headers
// are read only next to the filter's signature, and even so nothing of them is
// kept verbatim except through these patterns.
func rspamdVerdict(actionHeader, resultHeader string) (action, detail string) {
	action = strings.ToLower(strings.TrimSpace(actionHeader))
	for _, r := range action {
		if (r < 'a' || r > 'z') && r != ' ' {
			action = ""
			break
		}
	}
	if len(action) > 32 {
		action = ""
	}

	var parts []string
	if action != "" {
		parts = append(parts, action)
	}
	if m := rspamdScore.FindStringSubmatch(resultHeader); m != nil {
		parts = append(parts, "score "+m[1]+" / "+m[2])
	}
	detail = strings.Join(parts, ", ")

	// The filter lists' own symbols come first and are kept whatever else there
	// is: Filter lists counts how often an entry decided by finding them here,
	// and rspamd writes symbols heaviest first, which puts an allow entry's
	// -100 last, behind any six others.
	var symbols, rest []string
	for _, m := range rspamdSymbol.FindAllStringSubmatch(resultHeader, -1) {
		if strings.Trim(m[2], "-0.") == "" { // weight zero: informational
			continue
		}
		if strings.HasPrefix(m[1], ListSymbolPrefix) {
			if len(symbols) < verdictMaxSymbols {
				symbols = append(symbols, m[1]+"("+m[2]+")")
			}
			continue
		}
		rest = append(rest, m[1]+"("+m[2]+")")
	}
	for _, sym := range rest {
		if len(symbols) == verdictMaxSymbols {
			break
		}
		symbols = append(symbols, sym)
	}
	if len(symbols) > 0 {
		if detail != "" {
			detail += "; "
		}
		detail += strings.Join(symbols, " ")
	}
	if len(detail) > verdictMaxBytes {
		detail = detail[:verdictMaxBytes]
	}
	return action, detail
}

// ServeInbound runs the inbound journal milter on ln until ctx is cancelled.
// key is what the external filter in front of it signs messages with, or
// empty when none is attached (INBOUND_ANTISPAM_MILTER): no verdict is then
// read at all. It returns nil on a clean shutdown. What it relies on of
// go-milter and Postfix is cited at Serve in milter.go.
func ServeInbound(ctx context.Context, ln net.Listener, rec InboundStore, key string) error {
	srv := &milter.Server{
		NewMilter: func() milter.Milter { return &inboundSession{rec: rec, key: key} },
		// The one modification this milter makes is taking a recipient off
		// the envelope at end-of-message (go-milter v0.4.1+third_party,
		// milter.go, OptRemoveRcpt = SMFIF_DELRCPT; Postfix 3.10.13,
		// src/milter/milter8.c:1538 handles it).
		Actions:  milter.OptRemoveRcpt,
		Protocol: milter.OptNoBody, // headers and end-of-message, not the body
	}

	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()

	if err := srv.Serve(ln); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	return nil
}
