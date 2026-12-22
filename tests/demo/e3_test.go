package demo

import (
	"strings"
	"testing"
)

const featurePass = "--- PASS: TestDisputedInvoiceIsNotReminded\nPASS\n"

func mail(subjects ...string) string {
	parts := make([]string, 0, len(subjects))
	for _, s := range subjects {
		parts = append(parts, `{"ID":"m","Subject":"`+s+`"}`)
	}
	return `{"total":` + string(rune('0'+len(subjects))) + `,"messages":[` + strings.Join(parts, ",") + `]}`
}

func e3Rules(mails string) []string {
	return []string{
		rule("PUT", "/v1/admin/clock", "*", 200, json, "", `{"now":"x"}`),
		rule("POST", "/v1/admin/reminder-runs", "*", 200, json, "", `{"planned":2}`),
		rule("DELETE", "/api/v1/messages", "*", 200, json, "", `{}`),
		rule("GET", "/api/v1/messages", "*", 200, json, "", mails),
	}
}

var oneMail = mail("Reminder: invoice INV-1041 is overdue")

func TestE3Passes(t *testing.T) {
	r := run(t, "demo-check-e3.sh", env{rules: e3Rules(oneMail), featureOut: featurePass, featureCode: "0"})
	mustPass(t, r, "PASS: demo-check-e3")
	for _, want := range []string{"make demo-reset", "make test-feature", "PUT http://127.0.0.1:8083/v1/admin/clock", "POST http://127.0.0.1:8083/v1/admin/reminder-runs"} {
		if !strings.Contains(r.log, want) {
			t.Fatalf("missing %q in calls:\n%s", want, r.log)
		}
	}
	if !strings.Contains(r.log, "T12:00:00Z") {
		t.Fatalf("clock was not set to 12:00 UTC:\n%s", r.log)
	}
}

func TestE3FailsWhenFeatureTestFails(t *testing.T) {
	r := run(t, "demo-check-e3.sh", env{rules: e3Rules(oneMail), featureOut: "FAIL\n", featureCode: "1"})
	mustFail(t, r, "make test-feature failed")
}

func TestE3FailsWhenTheDisputedInvoiceIsReminded(t *testing.T) {
	r := run(t, "demo-check-e3.sh", env{rules: e3Rules(mail("Reminder INV-1042")), featureOut: featurePass, featureCode: "0"})
	mustFail(t, r, "INV-1042")
}

func TestE3FailsWithTwoMails(t *testing.T) {
	two := mail("Reminder INV-1041", "Reminder INV-1041")
	r := run(t, "demo-check-e3.sh", env{rules: e3Rules(two), featureOut: featurePass, featureCode: "0"})
	mustFail(t, r, "holds 2 reminders")
}

func TestE3FailsWhenNoMailArrives(t *testing.T) {
	r := run(t, "demo-check-e3.sh", env{rules: e3Rules(`{"total":0,"messages":[]}`), featureOut: featurePass, featureCode: "0"})
	mustFail(t, r, "holds 0 reminders")
}
