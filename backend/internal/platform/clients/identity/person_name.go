package identity

import "strings"

// ShownPersonName is a person's profile name as kora may show it, or "" when
// the profile has no name of its own. Identity fills an unnamed profile with
// the email or the subject, and people UI and agents show neither.
func ShownPersonName(name, userID string) string {
	if name == userID || strings.Contains(name, "@") {
		return ""
	}
	return name
}
