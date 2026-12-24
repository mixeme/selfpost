package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/mixeme/selfpost/internal/inbound"
	"github.com/mixeme/selfpost/internal/store"
	"github.com/mixeme/selfpost/internal/web/view"
)

// Inbound › Log and Inbound › Filter lists. The log is for everyone who reaches
// an inbound domain, with the rows of their domains only (requireInbound); the
// lists are instance-wide and so the global role's (requireInboundGlobal), and
// answer 404 to anyone else, like the rest of what only that role may do.

const inboundLogPageSize = 50

// logDay is the form of a day in the log's date filters and in <input
// type="date">.
const logDay = "2006-01-02"

// HandleInboundLog renders the Inbound log: the journal of port 25's decisions,
// filtered server-side by domain, decision and day, a page at a time. A filter
// value that is not one the page offers is dropped rather than refused, and the
// domains a domain administrator may read are decided here, before the query
// runs - the dropdown only offers them.
func (h *Handlers) HandleInboundLog(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireInbound(w, r); !ok {
		return
	}
	out, err := h.inboundLogPage(r)
	if err != nil {
		logf("panel: inbound log: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.view.Render(w, http.StatusOK, "in-log", out)
}

// HandleInboundLogRows serves the HTMX polling fragment for the Inbound log
// (the owner's rule of 2026-12-24: log pages poll by default): the table, and
// the foot under it for the page to swap in.
func (h *Handlers) HandleInboundLogRows(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireInbound(w, r); !ok {
		return
	}
	out, err := h.inboundLogPage(r)
	if err != nil {
		logf("panel: inbound log rows: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.view.RenderFragment(w, http.StatusOK, "in_log_rows", out.Fragment())
}

// inboundLogPage builds the Inbound log's data from the query: the filters it
// offers and the rows of the page asked for.
func (h *Handlers) inboundLogPage(r *http.Request) (*view.InLog, error) {
	p, ok := h.principal(r)
	if !ok {
		return nil, errors.New("no principal")
	}
	assigned, err := h.assignedInboundDomains(p)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(assigned))
	ids := make([]int64, 0, len(assigned))
	offered := make(map[string]bool, len(assigned))
	for _, d := range assigned {
		names = append(names, d.Name)
		ids = append(ids, d.ID)
		offered[d.Name] = true
	}

	q := r.URL.Query()
	form := view.InLogFilter{}
	query := store.InboundSpamFilter{}
	if d := q.Get("domain"); offered[d] {
		form.Domain, query.Domain = d, d
	}
	switch d := q.Get("decision"); d {
	case store.SpamDecisionAccept, store.SpamDecisionReject, store.SpamDecisionTempfail, store.SpamDecisionQuarantine:
		form.Decision, query.Decision = d, d
	}
	if t, err := time.Parse(logDay, q.Get("from")); err == nil {
		form.From, query.Since = t.Format(logDay), t
	}
	if t, err := time.Parse(logDay, q.Get("to")); err == nil {
		form.To, query.Until = t.Format(logDay), t
	}
	// A global administrator reads the whole journal, including rows left
	// behind by a domain that has since been deleted; anyone else only what is
	// assigned to them, however empty that is.
	if !p.IsGlobal() {
		query.DomainIDs = ids
	}

	total, err := h.store.CountInboundSpam(query)
	if err != nil {
		return nil, err
	}
	lastPage := 1
	if total > 0 {
		lastPage = int((total + inboundLogPageSize - 1) / inboundLogPageSize)
	}
	page := min(parsePage(q.Get("p")), lastPage)
	rows, err := h.store.QueryInboundSpam(query, inboundLogPageSize, (page-1)*inboundLogPageSize)
	if err != nil {
		return nil, err
	}

	out := view.NewInLog(h.shellMeta(r), h.inboundSpamLogRetentionDays(), names, form)
	table := make([]view.InLogRow, len(rows))
	for i, row := range rows {
		table[i] = out.NewRow(view.InLogRowInput{
			ID: row.ID, Listable: inbound.Listable(store.SpamEntryAddress, row.From), At: row.CreatedAt, From: row.From, Client: row.ClientIP, To: row.To, Subject: row.Subject,
			Decision: row.Decision, Engine: row.Engine, Detail: row.Detail,
			Upstream: row.Upstream, UpstreamRelay: row.UpstreamRelay, UpstreamReply: row.UpstreamReply, UpstreamAt: row.UpstreamAt,
		})
	}
	return out.WithRows(table, page, lastPage), nil
}

// inboundSpamLogRetentionDays returns the effective inbound journal retention
// window.
func (h *Handlers) inboundSpamLogRetentionDays() int {
	days, err := h.store.GetInboundSpamLogRetentionDays(h.cfg.InboundSpamLogRetentionEnvDefault)
	if err != nil {
		logf("panel: inbound log retention: %v", err)
		if err := store.ValidateInboundSpamLogRetentionDays(h.cfg.InboundSpamLogRetentionEnvDefault); err == nil {
			return h.cfg.InboundSpamLogRetentionEnvDefault
		}
		return store.InboundSpamLogRetentionDaysDefault
	}
	return days
}

// ---- Filter lists

func (h *Handlers) requireFilterLists(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := h.requireInboundGlobal(w, r); !ok {
		return false
	}
	if h.lists == nil {
		http.NotFound(w, r)
		return false
	}
	return true
}

// filterListForm is what the add form shows: the list and kind it offers (only
// values it knows are kept) and the text of the two fields.
type filterListForm struct {
	list, kind, value, note string
	allDomains              bool
	domainIDs               []int64
}

// HandleFilterLists shows the lists. The query fills the add form in - the
// Inbound log's Allow / Deny sender links lead here - and only a list and a
// kind the form offers are taken; the value is just put in the field.
func (h *Handlers) HandleFilterLists(w http.ResponseWriter, r *http.Request) {
	if !h.requireFilterLists(w, r) {
		return
	}
	q := r.URL.Query()
	form := filterListForm{value: q.Get("value")}
	switch l := q.Get("list"); l {
	case store.SpamListAllow, store.SpamListDeny:
		form.list = l
	}
	switch k := q.Get("kind"); k {
	case store.SpamEntryAddress, store.SpamEntryDomain, store.SpamEntryIP:
		form.kind = k
	}
	h.renderFilterLists(w, r, http.StatusOK, filterListsFlash(r), "", form)
}

func filterListsFlash(r *http.Request) string {
	q := r.URL.Query()
	switch {
	case q.Has("added"):
		n, _ := strconv.Atoi(q.Get("added"))
		sk, _ := strconv.Atoi(q.Get("skipped"))
		if n == 1 && sk == 0 {
			return "Entry added."
		}
		if sk == 0 {
			return "Added " + strconv.Itoa(n) + " entries."
		}
		return "Added " + strconv.Itoa(n) + " of " + strconv.Itoa(n+sk) + "; the rest were already on the list."
	case q.Has("removed"):
		return "Entry removed."
	}
	return ""
}

func (h *Handlers) renderFilterLists(w http.ResponseWriter, r *http.Request, status int, flash, formErr string, form filterListForm) {
	// The picker lists every inbound domain, and the entries name the domain
	// each applies to (owner, 2026-12-24: the lists bind to domains).
	domains, err := h.inbound.List()
	if err != nil {
		logf("panel: filter lists: list inbound domains: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	names := make(map[int64]string, len(domains))
	pick := make([]view.DomainOption, 0, len(domains))
	for _, d := range domains {
		names[d.ID] = d.Name
		pick = append(pick, view.DomainOption{ID: d.ID, Name: d.Name})
	}
	entries, err := h.lists.Entries()
	if err != nil {
		logf("panel: filter lists: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// How often each entry decided a message is counted from the journal. A
	// failure there is not a reason to hide the lists: they are shown without
	// the counts' worth - every entry "never" - and the log says why.
	usage, err := h.lists.Usage()
	if err != nil {
		logf("panel: filter lists: usage: %v", err)
	}
	on, _, _ := h.inboundFilter()
	in := make([]view.FilterEntryInput, len(entries))
	for i, e := range entries {
		in[i] = view.FilterEntryInput{ID: e.ID, List: e.List, Kind: e.Kind, Value: e.Value, Note: e.Note, Added: e.CreatedAt,
			Hits: usage[e.ID].Hits, LastHit: usage[e.ID].Last,
			Domain: e.DomainID, DomainName: names[e.DomainID]}
	}
	page := view.NewFilterLists(h.shellMeta(r), view.FilterListsInput{
		FilterOn: on, LastWritten: h.lists.LastWritten(), RetentionDays: h.inboundSpamLogRetentionDays()}).
		WithEntries(in).
		WithResult(flash, formErr)
	// A blank list or kind leaves the form on its first choice.
	if form.list == "" {
		form.list = store.SpamListDeny
	}
	if form.kind == "" {
		form.kind = store.SpamEntryAddress
	}
	h.view.Render(w, status, "in-filter-lists", page.WithForm(form.list, form.kind, form.value, form.note, view.DomainPick{
		Domains: pick, All: form.allDomains, IDs: form.domainIDs,
	}))
}

// HandleFilterListAdd adds an entry and rewrites the map files. The Applies to
// boxes pick the domains it is for: All domains, or one or more ticks - one
// entry per domain (owner, 2026-12-24). A refusal - an entry the lists do not
// take, or one already on the list - shows the page again with the message and
// what was typed.
func (h *Handlers) HandleFilterListAdd(w http.ResponseWriter, r *http.Request) {
	if !h.requireFilterLists(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		h.renderFilterLists(w, r, http.StatusBadRequest, "", "Invalid form submission.", filterListForm{})
		return
	}
	form := filterListForm{
		list: r.PostFormValue("list_type"), kind: r.PostFormValue("entry_type"),
		value: r.PostFormValue("value"), note: r.PostFormValue("note"),
		allDomains: r.PostFormValue("all_domains") != "",
	}
	for _, raw := range r.PostForm["domain_ids"] {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			h.renderFilterLists(w, r, http.StatusBadRequest, "", "Invalid form submission.", form)
			return
		}
		form.domainIDs = append(form.domainIDs, id)
	}
	picks := form.domainIDs
	if form.allDomains {
		// With All ticked the single domains are ignored.
		picks = []int64{0}
	}
	if len(picks) == 0 {
		h.renderFilterLists(w, r, http.StatusUnprocessableEntity, "",
			"Tick All domains or at least one domain.", form)
		return
	}
	domains, err := h.inbound.List()
	if err != nil {
		logf("panel: filter lists: list inbound domains: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if picks[0] != 0 {
		known := make(map[int64]bool, len(domains))
		for _, d := range domains {
			known[d.ID] = true
		}
		for _, id := range picks {
			if !known[id] {
				h.renderFilterLists(w, r, http.StatusUnprocessableEntity, "",
					"That inbound domain is not configured.", form)
				return
			}
		}
	}
	// An entry saved with several ticks becomes one entry per domain; one
	// already on the list for a domain is skipped and counted.
	var refused *inbound.ValidationError
	added, skipped := 0, 0
	for _, id := range picks {
		_, err := h.lists.Add(form.list, form.kind, form.value, form.note, id)
		switch {
		case err == nil:
			added++
		case errors.Is(err, store.ErrSpamListEntryExists):
			skipped++
		case errors.As(err, &refused):
			h.renderFilterLists(w, r, http.StatusUnprocessableEntity, "", refused.Error(), form)
			return
		default:
			logf("panel: add filter list entry: %v", err)
			h.renderFilterLists(w, r, http.StatusInternalServerError, "",
				"Could not add the entry. Check the logs and try again.", form)
			return
		}
	}
	if added == 0 {
		h.renderFilterLists(w, r, http.StatusUnprocessableEntity, "",
			"That entry is already on the list.", form)
		return
	}
	target := fmt.Sprintf("/inbound/filter-lists?added=%d", added)
	if skipped > 0 {
		target += "&skipped=" + strconv.Itoa(skipped)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// HandleFilterListDelete removes an entry and rewrites the map files.
func (h *Handlers) HandleFilterListDelete(w http.ResponseWriter, r *http.Request) {
	if !h.requireFilterLists(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	if err := h.lists.Delete(id); err != nil {
		if errors.Is(err, store.ErrSpamListEntryNotFound) {
			http.NotFound(w, r)
			return
		}
		logf("panel: delete filter list entry %d: %v", id, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/inbound/filter-lists?removed=1", http.StatusSeeOther)
}
