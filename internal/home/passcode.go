package home

import (
	"errors"
	"unicode"
	"unicode/utf8"
)

// The passcode of extension spec §44.2. bcrypt reads no more than 72 bytes.
const (
	passcodeMin   = 6
	passcodeBytes = 72
)

// CheckPasscode says what is wrong with a new passcode, in a sentence for the
// owner, or nil.
func CheckPasscode(passcode string) error {
	switch {
	case utf8.RuneCountInString(passcode) < passcodeMin:
		return errors.New("Use at least 6 characters.") //nolint:staticcheck // ST1005: shown as it is
	case len(passcode) > passcodeBytes:
		return errors.New("That is too long. Use at most 72 characters.") //nolint:staticcheck // ST1005: shown as it is
	case !utf8.ValidString(passcode) || containsControl(passcode):
		return errors.New("Use characters that you can type.") //nolint:staticcheck // ST1005: shown as it is
	case simple(passcode):
		return errors.New("That one is easy to guess. Avoid a repeated character or a run such as 123456.") //nolint:staticcheck // ST1005: shown as it is
	}
	return nil
}

func containsControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// simple says that every character is as far from the one before it: none for a
// repeated character, one up or down for a run.
func simple(passcode string) bool {
	runes := []rune(passcode)
	step := runes[1] - runes[0]
	if step < -1 || step > 1 {
		return false
	}
	for i := 2; i < len(runes); i++ {
		if runes[i]-runes[i-1] != step {
			return false
		}
	}
	return true
}
