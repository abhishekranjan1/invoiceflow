package domain

import (
	"bytes"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"strings"
	texttemplate "text/template"
)

//go:embed templates/*.tmpl
var templateFS embed.FS

// Each step file defines three templates: "subject", "text" and "html". The file is parsed
// twice, so the text parts go through text/template (no escaping) and the html part goes
// through html/template (every field escaped).
var steps = map[int]string{
	1: "templates/step1.tmpl",
	2: "templates/step2.tmpl",
	3: "templates/step3.tmpl",
}

// Render builds the message for a ladder step (1, 2 or 3). An unknown step is an error.
func Render(step int, d Data) (Message, error) {
	file, ok := steps[step]
	if !ok {
		return Message{}, fmt.Errorf("render: unknown reminder step %d", step)
	}
	src, err := templateFS.ReadFile(file)
	if err != nil {
		return Message{}, fmt.Errorf("render: read %s: %w", file, err)
	}
	tt, err := texttemplate.New(file).Parse(string(src))
	if err != nil {
		return Message{}, fmt.Errorf("render: parse %s as text: %w", file, err)
	}
	ht, err := htmltemplate.New(file).Parse(string(src))
	if err != nil {
		return Message{}, fmt.Errorf("render: parse %s as html: %w", file, err)
	}
	var subject, text, html bytes.Buffer
	if err := tt.ExecuteTemplate(&subject, "subject", d); err != nil {
		return Message{}, fmt.Errorf("render: subject: %w", err)
	}
	if err := tt.ExecuteTemplate(&text, "text", d); err != nil {
		return Message{}, fmt.Errorf("render: text: %w", err)
	}
	if err := ht.ExecuteTemplate(&html, "html", d); err != nil {
		return Message{}, fmt.Errorf("render: html: %w", err)
	}
	return Message{Subject: oneLine(subject.String()), Text: text.String(), HTML: html.String()}, nil
}

// oneLine keeps a field value from injecting extra mail headers through the subject.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r", " ", "\n", " ").Replace(s)), " ")
}
