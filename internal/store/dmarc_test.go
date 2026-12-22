package store

import (
	"errors"
	"testing"
	"time"
)

func TestDMARCReportRoundTrip(t *testing.T) {
	st, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := st.AddDomain("example.com", "sel"); err != nil {
		t.Fatal(err)
	}
	_, err = st.InsertDMARCReport(DMARCReport{
		Domain:      "example.com",
		Reporter:    "google.com",
		ReportID:    "abc",
		PeriodBegin: now.Add(-24 * time.Hour),
		PeriodEnd:   now,
		ReceivedAt:  now,
		PassCount:   5,
		FailCount:   1,
		Records: []DMARCReportRecord{{
			SourceIP: "203.0.113.1", Count: 5, SPFResult: "pass", DKIMResult: "pass",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := st.ListDMARCReports(DMARCReportScope{Domains: []string{"example.com"}}, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v err=%v", list, err)
	}
	got, err := st.GetDMARCReport(list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PassCount != 5 || len(got.Records) != 1 {
		t.Fatalf("got %+v", got)
	}
}

// A report for a domain that is not there - deleted between the sender's
// check and the insert - is refused, not stored under the name's next owner
// (review 2026-12-22, RV-M4).
func TestInsertDMARCReportRefusesAMissingDomain(t *testing.T) {
	st := openTestStore(t)
	now := time.Now().UTC()
	if _, err := st.InsertDMARCReport(DMARCReport{
		Domain: "gone.example", Reporter: "r", ReportID: "1", PeriodBegin: now, PeriodEnd: now, ReceivedAt: now,
	}); !errors.Is(err, ErrNoSuchReportDomain) {
		t.Fatalf("err = %v, want ErrNoSuchReportDomain", err)
	}
	if list, _ := st.ListDMARCReports(DMARCReportScope{AllDomains: true}, 10); len(list) != 0 {
		t.Errorf("%d report(s) stored for a missing domain", len(list))
	}
	d, _ := st.AddDomain("gone.example", "sel")
	if _, err := st.InsertDMARCReport(DMARCReport{
		Domain: "gone.example", Reporter: "r", ReportID: "2", PeriodBegin: now, PeriodEnd: now, ReceivedAt: now,
	}); err != nil {
		t.Fatalf("with the domain added: %v", err)
	}
	if err := st.DeleteDomain(d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertDMARCReport(DMARCReport{
		Domain: "gone.example", Reporter: "r", ReportID: "3", PeriodBegin: now, PeriodEnd: now, ReceivedAt: now,
	}); !errors.Is(err, ErrNoSuchReportDomain) {
		t.Fatalf("after the domain was deleted: err = %v, want ErrNoSuchReportDomain", err)
	}
}

func TestPruneDMARCReports(t *testing.T) {
	st, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	old := time.Now().UTC().AddDate(0, 0, -120)
	if _, err := st.AddDomain("example.com", "sel"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := st.InsertDMARCReport(DMARCReport{
			Domain: "example.com", Reporter: "r", ReportID: string(rune('a' + i)),
			PeriodBegin: old, PeriodEnd: old, ReceivedAt: old,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PruneDMARCReports("example.com"); err != nil {
		t.Fatal(err)
	}
	list, _ := st.ListDMARCReports(DMARCReportScope{AllDomains: true}, 100)
	if len(list) != 0 {
		t.Fatalf("expected prune by age, got %d", len(list))
	}
}

// The domains a list is limited to are the whole answer: an empty list is a
// viewer who reaches nothing, never a viewer who reaches everything.
func TestListDMARCReportsEmptyListIsNoRows(t *testing.T) {
	st := openTestStore(t)
	now := time.Now().UTC()
	for _, domain := range []string{"a.example", "b.example"} {
		if _, err := st.AddDomain(domain, "sel"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.InsertDMARCReport(DMARCReport{
			Domain: domain, Reporter: "r", ReportID: domain,
			PeriodBegin: now.Add(-24 * time.Hour), PeriodEnd: now, ReceivedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	for name, scope := range map[string]DMARCReportScope{
		"an empty list":   {Domains: []string{}},
		"no scope at all": {},
	} {
		list, err := st.ListDMARCReports(scope, 10)
		if err != nil {
			t.Fatalf("%s is an error: %v", name, err)
		}
		if len(list) != 0 {
			t.Errorf("%s returned %d report(s), want none", name, len(list))
		}
	}
	list, err := st.ListDMARCReports(DMARCReportScope{Domains: []string{"a.example"}}, 10)
	if err != nil || len(list) != 1 || list[0].Domain != "a.example" {
		t.Errorf("one domain = %+v, %v; want only a.example", list, err)
	}
	list, err = st.ListDMARCReports(DMARCReportScope{AllDomains: true}, 10)
	if err != nil || len(list) != 2 {
		t.Errorf("all domains = %d report(s), %v; want both", len(list), err)
	}
	list, err = st.ListDMARCReports(DMARCReportScope{AllDomains: true, Domains: []string{"a.example"}}, 10)
	if err != nil || len(list) != 2 {
		t.Errorf("all domains with a list = %d report(s), %v; want both (AllDomains wins)", len(list), err)
	}
}

// A domain's DMARC reports go when the domain does, records included, and
// another domain's stay: a domain added again under the old name starts with
// none (security audit 2026-10-17, A5/W2).
func TestDeletingADomainDeletesItsReports(t *testing.T) {
	st := openTestStore(t)
	gone, _ := st.AddDomain("gone.example", "sel")
	if _, err := st.AddDomain("kept.example", "sel"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, d := range []string{"gone.example", "kept.example"} {
		if _, err := st.InsertDMARCReport(DMARCReport{
			Domain: d, Reporter: "google.com", ReportID: "r-" + d, PeriodBegin: now.Add(-24 * time.Hour), PeriodEnd: now, ReceivedAt: now,
			Records: []DMARCReportRecord{{SourceIP: "203.0.113.1", Count: 1, SPFResult: "pass", DKIMResult: "pass"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.DeleteDomain(gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDomain("gone.example", "sel"); err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListDMARCReports(DMARCReportScope{Domains: []string{"gone.example"}}, 10); err != nil || len(list) != 0 {
		t.Errorf("the domain added again has %d old reports (%v)", len(list), err)
	}
	if list, err := st.ListDMARCReports(DMARCReportScope{Domains: []string{"kept.example"}}, 10); err != nil || len(list) != 1 {
		t.Errorf("the other domain has %d reports (%v), want 1", len(list), err)
	}
	var records int
	if err := st.db.QueryRow("SELECT COUNT(*) FROM dmarc_report_records").Scan(&records); err != nil || records != 1 {
		t.Errorf("%d report records left (%v), want the kept domain's one", records, err)
	}
	if err := st.DeleteDomain(gone.ID); err != ErrDomainNotFound {
		t.Errorf("deleting it again = %v, want ErrDomainNotFound", err)
	}
}
