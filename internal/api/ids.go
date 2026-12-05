package api

import "strings"

// maxIDLength is the longest IntegrationId of the contract.
const maxIDLength = 40

// ValidID reports whether id is an IntegrationId of the contract: a DNS
// label of lowercase letters, digits and hyphens that starts with a letter
// and ends with a letter or digit, at most 40 characters.
func ValidID(id string) bool {
	if len(id) == 0 || len(id) > maxIDLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		switch c := id[i]; {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9', c == '-':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return id[len(id)-1] != '-'
}

// deriveID makes an IntegrationId of a name: lowercase, every run of other
// characters one hyphen, then cut to what the pattern allows. It returns ""
// when nothing of the name is left, as for a name without a letter.
func deriveID(name string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(name) {
		letter, digit := r >= 'a' && r <= 'z', r >= '0' && r <= '9'
		switch {
		case letter, digit && b.Len() > 0:
			if hyphen {
				b.WriteByte('-')
				hyphen = false
			}
			b.WriteRune(r)
		case digit:
			// a digit cannot start an id
		default:
			hyphen = b.Len() > 0
		}
	}
	id := b.String()
	if len(id) > maxIDLength {
		id = id[:maxIDLength]
	}
	return strings.TrimRight(id, "-")
}
