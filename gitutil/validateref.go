package gitutil

import (
	"fmt"
	"regexp"
	"strings"
)

// gitRefPattern accepts safe git rev characters: branch/tag names, SHA hex,
// HEAD~N notation, parent refs (^), reflog (@), and slashes for namespacing.
var gitRefPattern = regexp.MustCompile(`^[A-Za-z0-9_./~^@-]+$`)

// ValidateRef rejects git ref strings that could inject git flags, contain
// shell metacharacters, or otherwise escape the expected rev-parse grammar.
//
// Blocked inputs include:
//   - empty string
//   - refs starting with "-" (flag injection, e.g. "--upload-pack=evil")
//   - refs containing characters outside the allowlist
//
// Note: the allowlist intentionally permits "." so that refs like
// "origin/HEAD" and relative refs like "HEAD~1" are accepted.
func ValidateRef(ref string) error {
	if ref == "" {
		return fmt.Errorf("git ref must not be empty")
	}
	if strings.HasPrefix(ref, "-") {
		return fmt.Errorf("git ref must not start with '-' (flag injection)")
	}
	if !gitRefPattern.MatchString(ref) {
		return fmt.Errorf("git ref contains disallowed characters")
	}
	return nil
}
