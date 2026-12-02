package identity

// ShownPersonName is a person's profile name as kora may show it. Identity
// fills a profile with no name and no email with the subject, and only the
// subject is hidden: the result is "" when the name is the user id.
func ShownPersonName(name, userID string) string {
	if name == userID {
		return ""
	}
	return name
}
