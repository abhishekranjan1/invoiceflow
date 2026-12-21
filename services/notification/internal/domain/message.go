// Package domain holds the notification service's pure rules: what a reminder message says.
// It does no I/O and imports no platform package.
package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// Message is one rendered email: a subject and the two body parts.
type Message struct {
	Subject string
	Text    string
	HTML    string
}

// Data is what a reminder template may show. Amount is already formatted (see FormatAmount)
// and DueDate is YYYY-MM-DD, so templates never do arithmetic or locale work.
type Data struct {
	Number       string
	CustomerName string
	Amount       string
	DueDate      string
	DaysOverdue  int
}

// FormatAmount renders whole minor units as "USD 1,250.00". It assumes two minor-unit digits,
// which holds for every currency the demo uses.
func FormatAmount(minor int64, currency string) string {
	sign := ""
	if minor < 0 {
		sign = "-"
		minor = -minor
	}
	whole := strconv.FormatInt(minor/100, 10)
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%s %s%s.%02d", currency, sign, b.String(), minor%100)
}
