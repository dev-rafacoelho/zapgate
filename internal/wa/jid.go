package wa

import (
	"fmt"
	"strings"

	"go.mau.fi/whatsmeow/types"

	"github.com/zapprobr/zapgate/internal/model"
)

// minPhoneDigits is the minimum digit count a bare phone number must have to
// be considered plausible input. Shared by ToJID and CheckNumber's input
// validation so both apply the same threshold.
const minPhoneDigits = 8

// digitsOnly extracts the ASCII digits from s, discarding everything else
// (spaces, punctuation, '+', letters).
func digitsOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// hasEnoughDigits reports whether s contains at least minPhoneDigits digit
// characters — the same bare-number validity threshold ToJID applies.
func hasEnoughDigits(s string) bool {
	return len(digitsOnly(s)) >= minPhoneDigits
}

// ToJID normalizes a phone number or WhatsApp JID string into a types.JID.
//
// Accepted inputs:
//   - Bare phone numbers with optional formatting, e.g. "5511999999999" or
//     "+55 (11) 99999-9999" — digits are extracted and combined with the
//     default user server (s.whatsapp.net).
//   - Full JIDs, e.g. "5511999999999@s.whatsapp.net" or "123456@g.us" — parsed
//     as-is via types.ParseJID.
//
// Empty or garbage input returns an error wrapping model.ErrBadRequest.
func ToJID(to string) (types.JID, error) {
	to = strings.TrimSpace(to)
	if to == "" {
		return types.JID{}, fmt.Errorf("%w: empty 'to'", model.ErrBadRequest)
	}
	if strings.Contains(to, "@") {
		jid, err := types.ParseJID(to)
		if err != nil {
			return types.JID{}, fmt.Errorf("%w: %v", model.ErrBadRequest, err)
		}
		return jid, nil
	}
	digits := digitsOnly(to)
	if len(digits) < minPhoneDigits {
		return types.JID{}, fmt.Errorf("%w: invalid number %q", model.ErrBadRequest, to)
	}
	return types.NewJID(digits, types.DefaultUserServer), nil
}

// toE164 normalizes a phone number to WhatsApp's IsOnWhatsApp input format:
// a leading '+' followed by digits only. It strips spaces, parens, hyphens,
// and any pre-existing '+' before re-adding a single leading '+', so both
// "+5566997249228" and "5566997249228" yield "+5566997249228".
func toE164(number string) string {
	var b strings.Builder
	b.WriteByte('+')
	for _, r := range number {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
