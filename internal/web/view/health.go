package view

import (
	"strconv"
	"strings"
	"time"
)

// The data of Server › Health (templates/health.html, mockup health.html):
// every check behind the cards of Overview, as tables, and the home of the two
// server actions, Re-check DNS and Reload configuration.
//
// The page is two stacks of boxes numbered by importance (the `cards` layout),
// and all but the Configuration box are polled (templates/health_body.html):
// the handler builds the same Health for the page and for its fragment, and
// AsFragment marks what the fragment swaps in out of band.

// Health is the data of the Health page.
type Health struct {
	Meta
	Head         Head
	Flash        *Flash
	Processes    Box
	ProcessRows  []ProcessRow
	ProcessError bool

	// SenderCheck is what the strict check of the From: line has cost: for how
	// long the panel did not answer while Postfix was running, how many
	// connections Postfix turned away and how many messages it deferred in
	// the middle for it. SenderNote is the line under its table.
	SenderCheck Box
	SenderRows  []SenderCheckRow
	SenderNote  Text

	// LogTailer is what the tailer reading Postfix's mail.log has cost: the
	// time it could not read the file, and whether it reads it now. Its rows
	// are the same periods as the Sender check's, and TailerNote is the line
	// under them (review 2026-12-22, RV-M12).
	LogTailer  Box
	TailerRows []TailerRow
	TailerNote Text

	Machine     Box
	MachineRows []MachineRow

	Certificate Box
	CertFacts   []Fact
	CertDetail  string
	CertProblem bool

	Sockets    Box
	SocketRows []SocketRow
	Hostname   Box
	HostFacts  []Fact
	// HostDetail is the DNS check's sentence when it is not ok, in red
	// (HostProblem) when mail from the host is refused for it: no address,
	// no PTR, none that matches (owner, 2026-10-26).
	HostDetail  string
	HostProblem bool

	// NotifyMail is the card of the DNS records notifications are signed and
	// authorised with (their values are under Server › Settings); NotifyNote
	// is the line under its table.
	NotifyMail Box
	NotifyRows []MailRow
	NotifyNote Text

	Configuration Box
	Reload        Action
	// ConfigFacts is the address the panel sees the viewer at
	// (WithClientAddress); ConfigProblem says what to do when it is the
	// reverse proxy's own.
	ConfigFacts   []Fact
	ConfigProblem Text

	// Version is card 10: the running version, the newest one published on
	// the image registry and when that was asked (update.Checker), and the
	// line under them - the CHANGELOG when there is a newer one, else why the
	// card says what it does.
	Version      Box
	VersionFacts []Fact
	VersionNote  Text
	// VersionUpdate is set alongside VersionNote only when a newer release
	// is published: the command to run on the host and the help line naming
	// where to get update.sh (owner-accepted mockup of 2026-12-27). Nil in
	// every other state keeps the single VersionNote paragraph.
	VersionUpdate *VersionCommand

	// TestMessage is the card that sends the panel's test message
	// (test-email): TestFrom is its sender, TestTo the address typed and
	// TestErr why it was not sent, both kept when the form comes back.
	TestMessage Box
	TestAction  string
	TestFrom    string
	TestTo      string
	TestErr     string
}

// TestMessageAction is where the Test message card posts.
const TestMessageAction = "/server/health/test-message"

// WithTestMessage fills the Test message card: from is the sender, to and
// problem what the form comes back with when it was refused.
func (h *Health) WithTestMessage(from, to, problem string) *Health {
	h.TestFrom, h.TestTo, h.TestErr = from, to, problem
	return h
}

// WithClientAddress says where the panel sees the viewer's request from:
// client is the address it counts sign-ins against, peer the connection's,
// fromHeader that client came from X-Forwarded-For of a trusted proxy, and
// ignored that the header was there but peer is no trusted proxy - then
// every visitor has the proxy's address and shares one sign-in limit, which
// nothing else shows (auth.Module.Seen; guide § TRUSTED_PROXY_CIDR).
func (h *Health) WithClientAddress(client, peer string, fromHeader, ignored bool) *Health {
	f := Fact{Label: "Your address", Value: Plain(client), Mono: true}
	switch {
	case fromHeader:
		f.Note = Plain("From X-Forwarded-For, which the trusted proxy " + peer + " set")
	case ignored:
		f.Note = Plain("The proxy's own: its X-Forwarded-For is not read")
		mask := "/32"
		if strings.Contains(peer, ":") {
			mask = "/128"
		}
		h.ConfigProblem = Rich("Every visitor reaches the panel as ", Mono(peer),
			", the reverse proxy, and they all share one sign-in limit. Set ", Code("TRUSTED_PROXY_CIDR"),
			" to ", Code(peer+mask), " - or the proxy's network - and restart the container.")
	default:
		f.Note = Plain("The connection's own; no proxy in between said otherwise")
	}
	h.ConfigFacts = []Fact{f}
	return h
}

// SenderCheckRow is one period of the Sender check table.
type SenderCheckRow struct {
	Period   string
	Down     string // with "≈ " in front when the period holds an estimate
	Deferred string // connections turned away
	Messages string // messages deferred in the middle
}

// TailerRow is one period of the Log tailer table: its name and how long the
// tailer could not read mail.log in it.
type TailerRow struct {
	Period string
	Blind  string
}

// MachineRow is one line of the Machine table. A row that is a level (CPU,
// memory) carries a Gauge; one that is a rate (network) carries Usage text; a
// reading that could not be taken carries neither and shows a dash. Detail is
// the supporting text, one line each.
type MachineRow struct {
	Resource string
	Gauge    *Gauge
	Usage    string
	Detail   []string
}

// Gauge is a reading shown as a bar and its figure: Percent fills the bar, Text
// is the figure printed beside it, and Level (ok, warn or fail) colours it.
type Gauge struct {
	Percent int
	Text    string
	Level   string
}

// Bar is the Bulma class that colours the gauge's progress bar.
func (g Gauge) Bar() string {
	switch g.Level {
	case LevelFail:
		return "is-danger"
	case LevelWarn:
		return "is-warning"
	}
	return "is-success"
}

// ProcessRow is one supervised program: its name, its state as a tag and what
// supervisord said about it.
type ProcessRow struct {
	Name   string
	State  Tag
	Detail string
}

// SocketRow is one milter socket. Note qualifies the name ("inbound spam
// filter"); Detail is shown only when the socket is not fine, since "Listening"
// says nothing the tag does not.
type SocketRow struct {
	Name   string
	Note   string
	Path   string
	State  Tag
	Detail string
}

// MailRow is one record of the Notification mail table: its name, the host it
// is published at and its state as a tag.
type MailRow struct {
	Name  string
	Host  string
	State Tag
}

// NewMailRow is the row of one record of the server's own name, from what the
// DNS check found. A record that is not in place is a warning, as on Settings.
func NewMailRow(name, host string, c DNSCheck) MailRow {
	return MailRow{Name: name, Host: host, State: mailTag(c)}
}

// NewHealth builds the page around its content. The handler fills the tables;
// the boxes, the head and the reload action are the page's own.
func NewHealth(m Meta, flash string) *Health {
	m.Title, m.Section, m.Page = "Health", "server", "health"
	h := &Health{
		Meta: m,
		Head: Head{
			Kicker:  "Server",
			Title:   "Health",
			Lead:    Plain("Everything behind the verdict on Overview. Refreshes automatically."),
			Actions: []Action{{Label: "Re-check DNS", Icon: "ti-refresh", Post: "/server/health/recheck"}},
		},
		// Numbered by importance; the odd ones are the left stack.
		Processes: Box{No: "01", InCards: true, Title: "Processes", ID: "processes"},
		Sockets:   Box{No: "02", InCards: true, Title: "Milter sockets", ID: "sockets"},
		SenderCheck: Box{No: "03", InCards: true, Title: "Sender check", ID: "sender-check",
			Help: topicLink(HelpSenderCheck, "What is checked and what these numbers are for")},
		LogTailer: Box{No: "04", InCards: true, Title: "Log tailer", ID: "log-tailer",
			Help: topicLink(HelpLogTailer, "What the tailer reads and what it costs when it cannot")},
		Certificate: Box{No: "05", InCards: true, Title: "TLS certificate", ID: "certificate", Help: topicLink(HelpCertificate, "When it warns and what to do")},
		Hostname:    Box{No: "06", InCards: true, Title: "Hostname and reverse DNS", ID: "hostname", Help: topicLink(HelpRDNS, "Forward and reverse DNS")},
		NotifyMail: Box{No: "07", InCards: true, Title: "Notification mail", ID: "notification-mail",
			Help: topicLink(HelpNotifications, "What the panel sends and what makes it arrive")},
		Machine: Box{No: "08", InCards: true, Title: "Machine", ID: "machine", Help: topicLink(HelpChecks, "What these readings mean")},
		Configuration: Box{No: "09", InCards: true, Title: "Configuration", ID: "configuration",
			End: Plain("Safe to run at any time")},
		Reload: Action{Label: "Reload configuration", Icon: "ti-reload", Post: "/server/health/reload"},
		TestMessage: Box{No: "10", InCards: true, Title: "Test message", ID: "test-message",
			End: Plain("Shows what the receiving server answers"), Help: topicLink(HelpTestMessage, "What the test proves")},
		TestAction: TestMessageAction,
		Version:    Box{No: "11", InCards: true, Title: "Version", ID: "version"},
	}
	if flash != "" {
		h.Flash = &Flash{Text: Plain(flash)}
	}
	return h
}

// WithNotificationMail fills the Notification mail card: from is the address
// notifications come from, rows the state of each record, and status the
// card's verdict for its head.
func (h *Health) WithNotificationMail(from string, rows []MailRow, status string) *Health {
	h.NotifyMail.End = Verdict(status)
	h.NotifyRows = rows
	h.NotifyNote = Rich("Sent from ", Mono(from), ". What to publish is under ",
		Link("/server/settings#notification-mail", "Settings"), ".")
	return h
}

// WithSenderCheck fills the Sender check card: its three periods, the first
// day counted ("" before any was) and the card's verdict.
func (h *Health) WithSenderCheck(rows []SenderCheckRow, since, status string) *Health {
	h.SenderCheck.End = Verdict(status)
	h.SenderRows = rows
	h.SenderNote = Rich("The panel holds each message's ", Code("From:"),
		" against the application that sends it. While the panel does not answer, Postfix answers the sending application with a temporary error instead of accepting mail unchecked, and the application tries again later. Time is counted only while Postfix itself was running; ≈ marks a period with a start at which that could not be asked, and its time is at most what is shown.")
	if since != "" {
		h.SenderNote = append(h.SenderNote, Rich(" Counted since ", Mono(since), ".")...)
	}
	return h
}

// WithLogTailer fills the Log tailer card: its periods, the first day counted
// ("" before any was), its verdict, and whether the tailer reads mail.log now
// (live, with reason the last tick's error when it does not).
func (h *Health) WithLogTailer(rows []TailerRow, since, status string, live TailerReading) *Health {
	h.LogTailer.End = Verdict(status)
	h.TailerRows = rows
	h.TailerNote = Rich("The tailer reads Postfix's ", Code("mail.log"),
		" and puts each delivery on its message. While it cannot read the file, messages stay queued on their pages and nothing is lost - the lines are read once it can, from where it stopped. One short gap is a log rotation and is not counted; a longer one is, and the card warns once the tailer has stopped reading, for five minutes or more.")
	if !live.Started {
		h.TailerNote = append(h.TailerNote, Rich(" The tailer has not started yet.")...)
	} else if live.Blind {
		note := " It is not reading now"
		if live.Reason != "" {
			note += " (" + live.Reason + ")"
		}
		h.TailerNote = append(h.TailerNote, Rich(note+", since "+live.For+" ago.")...)
	}
	if since != "" {
		h.TailerNote = append(h.TailerNote, Rich(" Counted since ", Mono(since), ".")...)
	}
	return h
}

// TailerReading is the tailer's own last report, as the card shows it: whether
// it has started, whether its last tick could not read the file, the reason
// when it could not and how long that has lasted, as text.
type TailerReading struct {
	Started bool
	Blind   bool
	Reason  string
	For     string
}

// VersionCommand is the update command hint of Health › Version when a newer
// release is published: Command is the one-line command in <code> (rendered
// through the inline partial) and Help is the sentence below it with the link
// to the guide's one-line launcher fetch.
type VersionCommand struct {
	Command Text
	Help    Text
}

// WithVersion fills the Version card: its verdict tag, the facts and the line
// under them.
func (h *Health) WithVersion(verdict Tag, facts []Fact, note Text) *Health {
	h.Version.End = Text{Inline{Tag: &verdict}}
	h.VersionFacts, h.VersionNote = facts, note
	h.VersionUpdate = nil
	return h
}

// WithVersionCommand adds the host update command and help line under the
// Version card's VersionNote (the update-available state only).
func (h *Health) WithVersionCommand(command, help Text) *Health {
	h.VersionUpdate = &VersionCommand{Command: command, Help: help}
	return h
}

// AsFragment makes the page its polled fragment: the left stack replaces the
// element that polls, and the three readings of the right stack are marked to
// be swapped into place by their ids.
func (h *Health) AsFragment() *Health {
	h.Sockets.OOB, h.Certificate.OOB, h.NotifyMail.OOB = true, true, true
	return h
}

// Downtime prints a length of time the way the Sender check table does: whole
// seconds while they say something, then minutes, then hours.
func Downtime(d time.Duration) string {
	secs := int64(d / time.Second)
	switch {
	case secs < 60:
		return strconv.FormatInt(secs, 10) + " s"
	case secs < 3600:
		return strconv.FormatInt(secs/60, 10) + " min " + strconv.FormatInt(secs%60, 10) + " s"
	}
	return strconv.FormatInt(secs/3600, 10) + " h " + strconv.FormatInt(secs%3600/60, 10) + " min"
}

// Verdict puts a check's status in the end slot of its box, as the mockup does.
func Verdict(status string) Text { return Text{TagOf(status, "")} }
