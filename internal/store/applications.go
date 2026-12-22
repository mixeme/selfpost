package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// ErrLoginExists is returned when an application login is already taken. The
// login is globally unique because it is the SASL identity Postfix
// authenticates (one sasldb2 across all domains, architecture.md § Mail path).
// It is unique without regard to case too (migration 0008's NOCASE index):
// Postfix 3.10.13, src/smtpd/smtpd_check.c reject_auth_sender_login_mismatch()
// compares the SASL login with the map's owners by strcasecmp_utf8.
var ErrLoginExists = errors.New("application login already exists")

// ErrApplicationNotFound is returned when an application id does not exist.
var ErrApplicationNotFound = errors.New("application not found")

// Address modes (product.md § Multi-domain model). Kept in sync with the CHECK
// constraint in the schema.
const (
	AddressModeWildcard = "wildcard" // any address within the application's domain
	AddressModeList     = "list"     // only the explicitly listed addresses
)

// Application is a SASL account bound to a single domain (product.md §
// Multi-domain model). The password is never stored here — only in sasldb2,
// which Cyrus keeps in the clear (PLAIN and LOGIN need it; security.md) — so
// it can be shown exactly once at creation/regeneration. Addresses is populated only in 'list' mode.
type Application struct {
	ID             int64
	DomainID       int64
	Login          string
	AddressMode    string
	CreatedAt      time.Time
	Addresses      []string
	AuthIPRestrict bool     // when true, only AuthAllowedIPs may submit as this login
	AuthAllowedIPs []string // client IPs permitted when AuthIPRestrict is set
	// DomainName is the name of DomainID, filled by ApplicationByLogin only.
	DomainName string
}

// AllowsAuthFromIP reports whether a client at ip may submit mail authenticated
// as this application. When AuthIPRestrict is false, every IP is allowed.
func (a Application) AllowsAuthFromIP(ip string) bool {
	if !a.AuthIPRestrict {
		return true
	}
	c := net.ParseIP(ip)
	if c == nil {
		return false
	}
	for _, allowed := range a.AuthAllowedIPs {
		if p := net.ParseIP(allowed); p != nil && p.Equal(c) {
			return true
		}
	}
	return false
}

// Binding is one sender-address → login pair, as consumed by the
// smtpd_sender_login_maps generator (architecture.md § Mail path). For a
// wildcard application the Address is the domain wildcard "@example.com"; for
// a list application there is one Binding per listed address.
type Binding struct {
	Address string
	Login   string
}

// AddApplication inserts an application and, in list mode, its addresses, in a
// single transaction. The caller must have validated login and every address
// (security.md) beforehand; the query is parameterised regardless. A duplicate
// login maps to ErrLoginExists.
func (s *Store) AddApplication(domainID int64, login, mode string, addresses []string) (Application, error) {
	now := time.Now().UTC()
	// The first statement is a write (see UpdateStatus).
	tx, err := s.db.Begin()
	if err != nil {
		return Application{}, fmt.Errorf("begin add application: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.Exec(
		"INSERT INTO applications (domain_id, login, address_mode, created_at) VALUES (?, ?, ?, ?)",
		domainID, login, mode, now.Format(time.RFC3339),
	)
	if err != nil {
		if isUniqueViolation(err) {
			return Application{}, ErrLoginExists
		}
		return Application{}, fmt.Errorf("insert application: %w", err)
	}
	// sqlite3_last_insert_rowid() of this connection, the transaction's own
	// (https://sqlite.org/c3ref/last_insert_rowid.html).
	id, err := res.LastInsertId()
	if err != nil {
		return Application{}, fmt.Errorf("application id: %w", err)
	}
	if err := insertAddresses(tx, id, mode, addresses); err != nil {
		return Application{}, err
	}
	if err := tx.Commit(); err != nil {
		return Application{}, fmt.Errorf("commit add application: %w", err)
	}
	return Application{
		ID: id, DomainID: domainID, Login: login, AddressMode: mode,
		CreatedAt: now, Addresses: normalizedList(mode, addresses),
	}, nil
}

// UpdateApplicationMode switches an application's address mode and replaces its
// address list atomically (product.md). The login and password are untouched.
// Returns ErrApplicationNotFound if the id does not exist.
func (s *Store) UpdateApplicationMode(id int64, mode string, addresses []string) error {
	// The first statement is a write (see UpdateStatus).
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin update application: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.Exec("UPDATE applications SET address_mode = ? WHERE id = ?", mode, id)
	if err != nil {
		return fmt.Errorf("update application mode: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update application rows: %w", err)
	}
	if n == 0 {
		return ErrApplicationNotFound
	}
	if _, err := tx.Exec("DELETE FROM application_addresses WHERE application_id = ?", id); err != nil {
		return fmt.Errorf("clear addresses: %w", err)
	}
	if err := insertAddresses(tx, id, mode, addresses); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit update application: %w", err)
	}
	return nil
}

// insertAddresses writes the address rows for a list-mode application. In
// wildcard mode no address rows are stored (the wildcard is derived from the
// domain at map-generation time).
func insertAddresses(tx *sql.Tx, appID int64, mode string, addresses []string) error {
	if mode != AddressModeList {
		return nil
	}
	for _, addr := range addresses {
		if _, err := tx.Exec(
			"INSERT INTO application_addresses (application_id, address) VALUES (?, ?)",
			appID, addr,
		); err != nil {
			if isUniqueViolation(err) {
				continue // a repeated address in the same submission is harmless
			}
			return fmt.Errorf("insert address %q: %w", addr, err)
		}
	}
	return nil
}

func normalizedList(mode string, addresses []string) []string {
	if mode != AddressModeList {
		return nil
	}
	return addresses
}

// GetApplication returns one application (with its addresses) by id, or
// ErrApplicationNotFound.
func (s *Store) GetApplication(id int64) (Application, error) {
	row := s.db.QueryRow(
		"SELECT id, domain_id, login, address_mode, created_at, auth_ip_restrict, auth_allowed_ips FROM applications WHERE id = ?", id)
	a, err := scanApplication(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Application{}, ErrApplicationNotFound
	}
	if err != nil {
		return Application{}, err
	}
	addrs, err := s.applicationAddresses(a.ID)
	if err != nil {
		return Application{}, err
	}
	a.Addresses = addrs
	return a, nil
}

// GetApplicationByLogin returns one application by its globally unique SASL login.
func (s *Store) GetApplicationByLogin(login string) (Application, error) {
	row := s.db.QueryRow(
		"SELECT id, domain_id, login, address_mode, created_at, auth_ip_restrict, auth_allowed_ips FROM applications WHERE login = ?", login)
	a, err := scanApplication(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Application{}, ErrApplicationNotFound
	}
	if err != nil {
		return Application{}, err
	}
	addrs, err := s.applicationAddresses(a.ID)
	if err != nil {
		return Application{}, err
	}
	a.Addresses = addrs
	return a, nil
}

// ApplicationByLogin is the milter-facing alias for GetApplicationByLogin.
//
// DomainName is filled too: the milter holds a message with an empty
// envelope sender to the limit of its login's domain.
func (s *Store) ApplicationByLogin(login string) (Application, error) {
	a, err := s.GetApplicationByLogin(login)
	if err != nil {
		return a, err
	}
	err = s.db.QueryRow("SELECT name FROM domains WHERE id = ?", a.DomainID).Scan(&a.DomainName)
	return a, err
}

// ListApplicationsByDomain returns a domain's applications ordered by login,
// each with its address list populated (product.md).
func (s *Store) ListApplicationsByDomain(domainID int64) ([]Application, error) {
	rows, err := s.db.Query(
		"SELECT id, domain_id, login, address_mode, created_at, auth_ip_restrict, auth_allowed_ips FROM applications WHERE domain_id = ? ORDER BY login",
		domainID)
	if err != nil {
		return nil, fmt.Errorf("list applications: %w", err)
	}
	defer rows.Close()

	var out []Application
	for rows.Next() {
		a, err := scanApplication(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Fill address lists after the first query is drained (MaxOpenConns is 1).
	for i := range out {
		addrs, err := s.applicationAddresses(out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Addresses = addrs
	}
	return out, nil
}

// ListApplicationLogins returns every application login across all domains,
// ordered, for the send-log monitoring screen's filter dropdown (product.md).
// Logins are globally unique (architecture.md § Mail path), so no domain
// qualifier is needed.
func (s *Store) ListApplicationLogins() ([]string, error) {
	rows, err := s.db.Query("SELECT login FROM applications ORDER BY login")
	if err != nil {
		return nil, fmt.Errorf("list application logins: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var login string
		if err := rows.Scan(&login); err != nil {
			return nil, err
		}
		out = append(out, login)
	}
	return out, rows.Err()
}

// ListApplicationLoginsByDomains returns the application logins of the given
// domains, ordered, in one statement. The send-log screen's filter dropdown
// asks for this on every poll of the page, on the single connection the
// journal-milter's per-message count also queues on, so it is one statement —
// not one query per domain plus one per application, which is what going
// through ListApplicationsByDomain cost (review 2026-11-05, FT5 / L2). The
// dropdown needs the logins alone; the address lists are the message page's.
// An empty scope is not "no restriction": it answers nothing, as the log's
// own query does (sendLogWhere).
func (s *Store) ListApplicationLoginsByDomains(domainIDs []int64) ([]string, error) {
	if len(domainIDs) == 0 {
		return nil, nil
	}
	marks := make([]string, len(domainIDs))
	args := make([]any, len(domainIDs))
	for i, id := range domainIDs {
		marks[i] = "?"
		args[i] = id
	}
	rows, err := s.db.Query("SELECT login FROM applications WHERE domain_id IN ("+strings.Join(marks, ", ")+") ORDER BY login", args...)
	if err != nil {
		return nil, fmt.Errorf("list application logins by domain: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var login string
		if err := rows.Scan(&login); err != nil {
			return nil, err
		}
		out = append(out, login)
	}
	return out, rows.Err()
}

// ListLoginsByDomain returns the SASL logins of a domain's applications. Used to
// purge sasldb2 entries before a domain (and its applications via cascade) is
// deleted, while the logins are still known (product.md).
func (s *Store) ListLoginsByDomain(domainID int64) ([]string, error) {
	rows, err := s.db.Query("SELECT login FROM applications WHERE domain_id = ? ORDER BY login", domainID)
	if err != nil {
		return nil, fmt.Errorf("list logins: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var login string
		if err := rows.Scan(&login); err != nil {
			return nil, err
		}
		out = append(out, login)
	}
	return out, rows.Err()
}

// ListBindings returns every sender-address → login pair across all domains,
// the raw material for the smtpd_sender_login_maps file (architecture.md §
// Mail path). Wildcard applications yield a single "@domain" binding; list
// applications yield one binding per address. Ordered deterministically so the
// generated map is stable.
func (s *Store) ListBindings() ([]Binding, error) {
	rows, err := s.db.Query(`
		SELECT '@' || d.name, a.login
		FROM applications a
		JOIN domains d ON d.id = a.domain_id
		WHERE a.address_mode = 'wildcard'
		UNION ALL
		SELECT aa.address, a.login
		FROM application_addresses aa
		JOIN applications a ON a.id = aa.application_id
		WHERE a.address_mode = 'list'
		ORDER BY 1, 2`)
	if err != nil {
		return nil, fmt.Errorf("list bindings: %w", err)
	}
	defer rows.Close()

	var out []Binding
	for rows.Next() {
		var b Binding
		if err := rows.Scan(&b.Address, &b.Login); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// UpdateApplicationAuthIPs sets whether client IP restriction is active for an
// application and, when active, the permitted client addresses. The caller has
// already validated the IPs (security.md). Returns ErrApplicationNotFound when
// the id does not exist.
func (s *Store) UpdateApplicationAuthIPs(id int64, restrict bool, ips []string) error {
	if !restrict {
		ips = nil
	}
	res, err := s.db.Exec(
		"UPDATE applications SET auth_ip_restrict = ?, auth_allowed_ips = ? WHERE id = ?",
		boolToInt(restrict), strings.Join(ips, ","), id,
	)
	if err != nil {
		return fmt.Errorf("update application auth IPs: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update application auth IPs rows: %w", err)
	}
	if n == 0 {
		return ErrApplicationNotFound
	}
	return nil
}

// DeleteApplication removes an application and its addresses (via cascade, see
// DeleteDomain), returning the deleted application so the caller can drop its
// sasldb2 entry (product.md). Its rate limit goes in the same transaction:
// rate_limits has no cascade, and a cleanup that failed after the row was gone
// left a limit nobody could reach or remove (review 2026-12-22, RV-M6).
// Returns ErrApplicationNotFound if no such row existed.
func (s *Store) DeleteApplication(id int64) (Application, error) {
	a, err := s.GetApplication(id)
	if err != nil {
		return Application{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Application{}, fmt.Errorf("delete application: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.Exec(`DELETE FROM rate_limits WHERE scope = 'application' AND ref_id = ?`, id); err != nil {
		return Application{}, fmt.Errorf("delete application: its rate limit: %w", err)
	}
	res, err := tx.Exec("DELETE FROM applications WHERE id = ?", id)
	if err != nil {
		return Application{}, fmt.Errorf("delete application: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Application{}, fmt.Errorf("delete application rows: %w", err)
	}
	if n == 0 {
		return Application{}, ErrApplicationNotFound
	}
	if err := tx.Commit(); err != nil {
		return Application{}, fmt.Errorf("delete application: commit: %w", err)
	}
	return a, nil
}

func (s *Store) applicationAddresses(appID int64) ([]string, error) {
	rows, err := s.db.Query(
		"SELECT address FROM application_addresses WHERE application_id = ? ORDER BY address", appID)
	if err != nil {
		return nil, fmt.Errorf("application addresses: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func scanApplication(r scanRow) (Application, error) {
	var (
		a         Application
		createdAt string
		restrict  int
		ips       sql.NullString
	)
	if err := r.Scan(&a.ID, &a.DomainID, &a.Login, &a.AddressMode, &createdAt, &restrict, &ips); err != nil {
		return Application{}, err
	}
	a.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
	a.AuthIPRestrict = restrict != 0
	a.AuthAllowedIPs = splitIPs(ips.String)
	return a, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
