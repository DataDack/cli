// Package style colours text for a terminal.
package style

import "strings"

// Style writes escape codes when it is on, and plain text when it is not.
type Style bool

func (s Style) wrap(code, text string) string {
	if !s || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// Bold is for what the eye should land on: options, commands, table headings.
func (s Style) Bold(t string) string { return s.wrap("1", t) }

// Dim is for what may be skipped.
func (s Style) Dim(t string) string { return s.wrap("2", t) }

// Title is DataDack's gold, readable on light and dark backgrounds.
func (s Style) Title(t string) string { return s.wrap("1;38;5;172", t) }

// Good, Busy and Bad are for a status.
func (s Style) Good(t string) string { return s.wrap("32", t) }
func (s Style) Busy(t string) string { return s.wrap("33", t) }
func (s Style) Bad(t string) string  { return s.wrap("31", t) }

// Error is for the word "error".
func (s Style) Error(t string) string { return s.wrap("1;31", t) }

var states = func() map[string]func(Style, string) string {
	out := map[string]func(Style, string) string{}
	for _, k := range []struct {
		look  func(Style, string) string
		words string
	}{
		{Style.Good, "running active available attached in_use paid succeeded success completed healthy enabled verified settled assigned"},
		{Style.Busy, "pending creating provisioning starting stopping rebooting updating resizing reverting attaching detaching deleting terminating processing queued pending_acceptance paused draft unpaid issued open"},
		{Style.Bad, "failed error suspended overdue rejected unhealthy blocked expired"},
		{Style.Dim, "stopped terminated deleted cancelled closed inactive disabled detached void"},
	} {
		for _, w := range strings.Fields(k.words) {
			out[w] = k.look
		}
	}
	return out
}()

// Status colours text, which may be padded, by the status it shows.
func (s Style) Status(text string) string {
	if look := states[strings.ToLower(strings.TrimSpace(text))]; look != nil {
		return look(s, text)
	}
	return text
}
