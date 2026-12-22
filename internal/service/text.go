package service

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bus-tracker/api/internal/domain"
	"golang.org/x/text/unicode/norm"
)

// SanitizeText normalizes input to Unicode NFC, rejects control characters, and enforces rune length bounds.
func SanitizeText(raw string, minLen, maxLen int) (display string, normalized string, err error) {
	nfc := strings.TrimSpace(norm.NFC.String(raw))
	for _, r := range nfc {
		if unicode.IsControl(r) {
			return "", "", fmt.Errorf("%w: control characters are not allowed", domain.ErrValidation)
		}
	}
	cleaned := strings.Join(strings.Fields(nfc), " ")
	n := utf8.RuneCountInString(cleaned)
	if n < minLen || n > maxLen {
		return "", "", fmt.Errorf("%w: length must be between %d and %d characters", domain.ErrValidation, minLen, maxLen)
	}
	return cleaned, strings.ToLower(cleaned), nil
}