// Package harness drives the running InvoiceFlow Compose stack for the cross-service scenario
// tests: it moves the collections clock, starts reminder runs, reads the mail catcher and
// changes invoices and disputes through the public APIs. It uses only the standard library.
package harness

import (
	"os"
	"strings"
	"time"
)

// Environment variables that point the harness at the stack. Every one has a default for the
// local Compose project, so a plain `make up` stack needs no setting.
const (
	EnvInvoiceURL     = "SCENARIO_INVOICE_URL"
	EnvDisputeURL     = "SCENARIO_DISPUTE_URL"
	EnvCollectionsURL = "SCENARIO_COLLECTIONS_URL"
	EnvMailURL        = "SCENARIO_MAIL_URL"
	EnvTenant         = "SCENARIO_TENANT"
	EnvUser           = "SCENARIO_USER"
	EnvResetScript    = "SCENARIO_RESET_SCRIPT"
)

// Stack says where the services are and who the harness acts as.
type Stack struct {
	InvoiceURL     string
	DisputeURL     string
	CollectionsURL string
	MailURL        string // the mail catcher (Mailpit) web and API address
	Tenant         string
	User           string
}

// StackFromEnv reads the Stack from the environment, falling back to the local defaults.
func StackFromEnv() Stack {
	return Stack{
		InvoiceURL:     envOr(EnvInvoiceURL, "http://127.0.0.1:8081"),
		DisputeURL:     envOr(EnvDisputeURL, "http://127.0.0.1:8082"),
		CollectionsURL: envOr(EnvCollectionsURL, "http://127.0.0.1:8083"),
		MailURL:        envOr(EnvMailURL, "http://127.0.0.1:8025"),
		Tenant:         envOr(EnvTenant, "default"),
		User:           envOr(EnvUser, "scenario"),
	}
}

func envOr(key, def string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		v = def
	}
	return strings.TrimRight(v, "/")
}

// BusinessHourToday is 12:00 UTC on today's UTC date, which is inside the default 09:00 to
// 17:00 UTC reminder window. The seed measures "days overdue" from the same UTC date.
func BusinessHourToday(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
}
