package identity

import "testing"

func TestShownPersonName(t *testing.T) {
	tests := []struct{ name, userID, want string }{
		{"Dana Lee", "usr-dana", "Dana Lee"},
		{"dana", "usr-dana", "dana"},
		{"dana.lee@example.org", "usr-dana", "dana.lee@example.org"},
		{"usr-dana", "usr-dana", ""},
		{"", "usr-dana", ""},
	}
	for _, tt := range tests {
		if got := ShownPersonName(tt.name, tt.userID); got != tt.want {
			t.Errorf("ShownPersonName(%q, %q) = %q, want %q", tt.name, tt.userID, got, tt.want)
		}
	}
}
