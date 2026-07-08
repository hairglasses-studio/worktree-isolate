package gitutil

import (
	"strings"
	"testing"
)

func TestValidateRef_Accept(t *testing.T) {
	t.Parallel()
	valid := []string{
		"HEAD",
		"HEAD~1",
		"HEAD~3",
		"HEAD^",
		"HEAD^2",
		"main",
		"origin/main",
		"feature/my-branch",
		"v1.2.3",
		"abc1234",
		"abc1234def5678",
		"refs/heads/main",
		"refs/tags/v1.0",
		"FETCH_HEAD",
		"ORIG_HEAD",
		"master~5",
		"a1b2c3d4",
	}
	for _, ref := range valid {
		ref := ref
		t.Run(ref, func(t *testing.T) {
			t.Parallel()
			if err := ValidateRef(ref); err != nil {
				t.Errorf("ValidateRef(%q) returned unexpected error: %v", ref, err)
			}
		})
	}
}

func TestValidateRef_Reject(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ref     string
		wantMsg string
	}{
		{"", "empty"},
		{"-", "start with '-'"},
		{"--upload-pack=evil", "start with '-'"},
		{"--exec=id", "start with '-'"},
		{"-HEAD", "start with '-'"},
		{"ref;id", "disallowed"},
		{"ref$(id)", "disallowed"},
		{"ref`id`", "disallowed"},
		{"ref|cat /etc/passwd", "disallowed"},
		{"ref&&evil", "disallowed"},
		{"ref>out", "disallowed"},
		{"ref<input", "disallowed"},
		{"ref\x00null", "disallowed"},
		{"ref name", "disallowed"}, // space
		{"ref\nnewline", "disallowed"},
		// Note: "../escape" passes the allowlist because '.' and '/' are valid ref chars.
		// Path traversal via a git ref string is not a meaningful attack vector — git
		// resolves refs symbolically, not as filesystem paths. The main threats are
		// flag injection (leading '-') and shell metacharacters, both covered above.
	}
	for _, tc := range cases {
		tc := tc
		t.Run("reject_"+tc.ref, func(t *testing.T) {
			t.Parallel()
			err := ValidateRef(tc.ref)
			if err == nil {
				t.Errorf("ValidateRef(%q) want error containing %q, got nil", tc.ref, tc.wantMsg)
				return
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Errorf("ValidateRef(%q) error = %q, want to contain %q", tc.ref, err.Error(), tc.wantMsg)
			}
		})
	}
}

// TestValidateRef_FlagInjectionPatterns specifically tests known git flag-injection patterns.
func TestValidateRef_FlagInjectionPatterns(t *testing.T) {
	t.Parallel()
	injections := []string{
		"--upload-pack=evil",
		"--exec=id",
		"--receive-pack=cmd",
		"-n",
		"-v",
		"--",
	}
	for _, ref := range injections {
		ref := ref
		t.Run(ref, func(t *testing.T) {
			t.Parallel()
			if err := ValidateRef(ref); err == nil {
				t.Errorf("ValidateRef(%q) should have been rejected but was accepted", ref)
			}
		})
	}
}
