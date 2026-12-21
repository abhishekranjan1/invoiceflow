package domain

import (
	"strings"
	"testing"
)

func sample() Data {
	return Data{
		Number:       "INV-1001",
		CustomerName: "Acme Ltd",
		Amount:       "USD 1,250.00",
		DueDate:      "2026-11-01",
		DaysOverdue:  7,
	}
}

func TestRenderSubjectsPerStep(t *testing.T) {
	cases := []struct {
		step int
		want string
	}{
		{1, "Friendly reminder: invoice INV-1001 is overdue"},
		{2, "Payment overdue: invoice INV-1001"},
		{3, "Final notice: invoice INV-1001"},
	}
	for _, c := range cases {
		m, err := Render(c.step, sample())
		if err != nil {
			t.Fatalf("step %d: %v", c.step, err)
		}
		if m.Subject != c.want {
			t.Errorf("step %d subject = %q, want %q", c.step, m.Subject, c.want)
		}
	}
}

func TestRenderBodiesCarryTheData(t *testing.T) {
	for step := 1; step <= 3; step++ {
		m, err := Render(step, sample())
		if err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		for _, part := range []struct{ name, body string }{{"text", m.Text}, {"html", m.HTML}} {
			for _, want := range []string{"INV-1001", "Acme Ltd", "USD 1,250.00", "2026-11-01", "7"} {
				if !strings.Contains(part.body, want) {
					t.Errorf("step %d %s body lacks %q", step, part.name, want)
				}
			}
		}
		if !strings.Contains(m.HTML, "<html") {
			t.Errorf("step %d html body is not an HTML document", step)
		}
	}
}

func TestRenderHTMLEscapesEveryField(t *testing.T) {
	evil := "<script>alert(1)</script>"
	d := Data{Number: evil, CustomerName: evil, Amount: evil, DueDate: evil, DaysOverdue: 3}
	for step := 1; step <= 3; step++ {
		m, err := Render(step, d)
		if err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		if strings.Contains(m.HTML, "<script>") {
			t.Errorf("step %d html contains an unescaped tag", step)
		}
		if !strings.Contains(m.HTML, "&lt;script&gt;") {
			t.Errorf("step %d html does not show the escaped value", step)
		}
		// The text part is plain text: values are not HTML-escaped there.
		if !strings.Contains(m.Text, evil) {
			t.Errorf("step %d text body altered the value", step)
		}
	}
}

func TestRenderSubjectHasNoLineBreaks(t *testing.T) {
	d := sample()
	d.Number = "INV-1\r\nBcc: attacker@example.com"
	m, err := Render(1, d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		t.Errorf("subject has a line break: %q", m.Subject)
	}
}

func TestRenderUnknownStep(t *testing.T) {
	for _, step := range []int{0, -1, 4, 99} {
		if _, err := Render(step, sample()); err == nil {
			t.Errorf("step %d: expected an error", step)
		}
	}
}

func TestFormatAmount(t *testing.T) {
	cases := []struct {
		minor    int64
		currency string
		want     string
	}{
		{125000, "USD", "USD 1,250.00"},
		{5, "USD", "USD 0.05"},
		{0, "EUR", "EUR 0.00"},
		{100000000, "GBP", "GBP 1,000,000.00"},
		{-1999, "USD", "USD -19.99"},
	}
	for _, c := range cases {
		if got := FormatAmount(c.minor, c.currency); got != c.want {
			t.Errorf("FormatAmount(%d,%q) = %q, want %q", c.minor, c.currency, got, c.want)
		}
	}
}
