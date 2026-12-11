package gitblob

import "testing"

// SHA matches `git hash-object`, and ID admits only a 40-hex lowercase SHA.
func TestSHA(t *testing.T) {
	// printf 'hello\n' | git hash-object --stdin
	if got := SHA([]byte("hello\n")); got != "ce013625030ba8dba906f756967f9e9ca394464a" {
		t.Errorf("SHA = %s", got)
	}
	for sha, want := range map[string]bool{
		"ce013625030ba8dba906f756967f9e9ca394464a": true,
		"CE013625030BA8DBA906F756967F9E9CA394464A": false,
		"../../etc/passwd":                         false,
		"":                                         false,
	} {
		if ID.MatchString(sha) != want {
			t.Errorf("ID.MatchString(%q) = %v, want %v", sha, !want, want)
		}
	}
}
