package sessionmanager

import (
	"strings"
	"unicode"
)

// maxFromFieldLen caps each field of a message header.
const maxFromFieldLen = 200

// MessageFrom is who sent a message, as kora-agents reports it.
// Kind is "person", "agent" or "trigger".
type MessageFrom struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	DeliveryID string `json:"delivery_id"`
	// Sender is who caused a trigger's delivery, when its source belongs to an integration.
	Sender *MessageFromSender `json:"sender"`
}

// MessageFromSender is the sender of a trigger's delivery: the matched person's
// display name, or the outside account's name and provider. Match is link, email or none.
type MessageFromSender struct {
	Name     string `json:"name"`
	Account  string `json:"account"`
	Provider string `json:"provider"`
	Match    string `json:"match"`
}

// header is the line, led by the product name, the agent reads before the message, ending in a blank line.
// It is empty when there is no sender. Fields are cleaned so a display name
// cannot end the line or forge a second header.
func (f *MessageFrom) header(product string) string {
	if f == nil {
		return ""
	}
	id, name, email := cleanFromField(f.ID), cleanFromField(f.Name), cleanFromField(f.Email)
	var b strings.Builder
	b.WriteString("[" + product + ": from ")
	switch f.Kind {
	case "person":
		b.WriteString(name)
		if email != "" {
			b.WriteString(" <" + email + ">")
		}
		b.WriteString(" (user id " + id + ")")
	case "agent":
		b.WriteString("agent " + name + " (id " + id + ")")
	case "trigger":
		if id == "" && name == "" {
			b.WriteString("trigger (unidentified)")
			break
		}
		b.WriteString("trigger " + name + " (id " + id + ")")
		if d := cleanFromField(f.DeliveryID); d != "" {
			b.WriteString(", delivery " + d)
		}
		if who := f.Sender.text(); who != "" {
			b.WriteString(", sent by " + who)
		}
	default:
		return ""
	}
	b.WriteString("]\n\n")
	return b.String()
}

// text is the sender as the header names it, "" when it has no name to show.
func (s *MessageFromSender) text() string {
	if s == nil {
		return ""
	}
	link := map[string]string{"link": "linked account", "email": "linked by email"}[s.Match]
	if name := cleanFromField(s.Name); name != "" && link != "" {
		return name + " (" + link + ")"
	}
	account := cleanFromField(s.Account)
	if account == "" {
		return ""
	}
	if link == "" {
		link = "not linked to a person"
	}
	provider := cleanFromField(s.Provider)
	if label, ok := providerLabels[provider]; ok {
		provider = label
	} else if provider == "" {
		provider = "outside"
	}
	return provider + " account " + account + " (" + link + ")"
}

// providerLabels spells the providers the header names.
var providerLabels = map[string]string{"github": "GitHub", "slack": "Slack"}

// cleanFromField drops control, format and line or paragraph separator characters and the
// delimiters the header uses (brackets, parentheses, angle brackets and commas), trims the
// result and cuts it to maxFromFieldLen runes.
func cleanFromField(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune("[]()<>,", r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxFromFieldLen {
		s = string(r[:maxFromFieldLen])
	}
	return s
}
