// Package testmail is the panel's test message: the scenario that was written
// inside the HTTP handler (review 2026-12-22, § Architecture, item 1: the
// handlers had become a second service layer). What it does is one order of
// steps with a rollback, and it belongs beside the mail path it exercises,
// not beside the form that asks for it.
package testmail

import (
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/mixeme/selfpost/internal/logtail"
	"github.com/mixeme/selfpost/internal/notify"
	"github.com/mixeme/selfpost/internal/store"
)

// PerHour is how many test messages the panel sends in an hour, whoever asks
// (the form, Server › Health; review 2026-12-22, RV-M3 counts them and writes
// the row in one transaction).
const PerHour = 10

// From is the address a test message comes from: postmaster@ the hostname, as
// the panel's notifications go.
func From(hostname string) string { return notify.From(hostname) }

// Subject is the test message's subject, and the shape a row of it is
// recognised by in the send log.
const Subject = "SelfPost test message"

// Body is the message as its recipient reads it: where it came from, what it
// proves and where the panel follows it.
func Body(hostname string, now time.Time) string {
	return "A test message from SelfPost at " + hostname + ", sent from Server › Health on " +
		now.Format("2006-01-02 at 15:04 MST") + ".\n\nIt came from this server, signed with the DKIM key of its own name. " +
		"Its page in the panel's Outbound log shows what this mail server answered.\n"
}

// Sender hands the message to the mail system: notify.Mailer's SendWithID,
// which gives the panel the Message-ID it awaits in the log.
type Sender interface {
	SendWithID(to, subject, body, id string) error
}

// Errors a caller tells apart: a send that timed out is not a failure, and a
// refused message leaves nothing behind. Any other error is the store's and
// is returned as it came.
var (
	// ErrLimit is PerHour reached: no row was written and nothing was sent.
	ErrLimit = errors.New("the test message limit is reached")
	// ErrNoAddress is a recipient that is not one address.
	ErrNoAddress = errors.New("not one e-mail address")
	// ErrRefused is Postfix not taking the message: its row is gone again.
	ErrRefused = errors.New("postfix did not take the message")
	// ErrTimeout is a send whose outcome is unknown: the row and the awaited
	// Message-ID stay, and the row's page (or the reconcile sweep) settles it.
	ErrTimeout = errors.New("the send timed out, the message may have gone")
)

// Result is what the panel opens: the send-log row the message was given.
type Result struct {
	Row int64
}

// Send runs the test message to to: validates the address, writes the row
// under the hour's limit in one transaction, hands the message to Postfix,
// and, when Postfix did not take it, drops the row and the awaited id again.
// The caller renders Result.Row as the message's page.
func Send(st *store.Store, sender Sender, hostname, to string, now time.Time) (Result, error) {
	if to == "" {
		return Result{}, ErrNoAddress
	}
	id, err := notify.NewMessageID(hostname)
	if err != nil {
		return Result{}, fmt.Errorf("message id: %w", err)
	}
	from := From(hostname)
	row, err := st.InsertTestMessageIfUnderAtMost(hostname, from, to, Subject, now.Add(-time.Hour), PerHour)
	if errors.Is(err, store.ErrTestMessageLimit) {
		return Result{}, ErrLimit
	}
	if err != nil {
		return Result{}, err
	}
	logtail.AwaitMessageID(id, row)
	err = sender.SendWithID(to, Subject, Body(hostname, now), id)
	switch {
	case errors.Is(err, notify.ErrTimeout):
		// postdrop may have queued it after all: the row and the awaited id
		// stay, and the row's page shows what became of it - or the sweep
		// closes the row once the id is no longer awaited.
		log.Printf("test message to %s (send log %d): %v", to, row, err)
		return Result{Row: row}, fmt.Errorf("%w: %v", ErrTimeout, err)
	case err != nil:
		logtail.ForgetMessageID(id)
		if derr := st.DeleteSendLogRow(row); derr != nil {
			log.Printf("test message: %v", derr)
		}
		log.Printf("test message to %s: %v", to, err)
		return Result{}, fmt.Errorf("%w: %v", ErrRefused, err)
	}
	return Result{Row: row}, nil
}

// RowPath is the panel path of the message a Send wrote: its page in the
// Outbound log.
func (r Result) RowPath() string { return "/outbound/log/" + strconv.FormatInt(r.Row, 10) }
