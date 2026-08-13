package wa

import (
	"fmt"
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"github.com/zapprobr/zapgate/internal/linkpreview"
	"github.com/zapprobr/zapgate/internal/model"
)

// BuildText builds a plain text message, or a quoted (extended) text message
// when quotedID is non-empty.
func BuildText(text, quotedID string) *waE2E.Message {
	if quotedID == "" {
		return &waE2E.Message{Conversation: proto.String(text)}
	}
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String(text),
		ContextInfo: &waE2E.ContextInfo{
			StanzaID:      proto.String(quotedID),
			QuotedMessage: &waE2E.Message{Conversation: proto.String("")},
		},
	}}
}

// BuildTextPreview builds an extended text message carrying a link-preview
// card (title/description/thumbnail) — o que o celular monta sozinho ao
// colar um link. `p` é obrigatório aqui; quem decide degradar para BuildText
// é o caller (Manager.SendText), quando o fetch do preview falha.
func BuildTextPreview(text, quotedID string, p *linkpreview.Preview) *waE2E.Message {
	// Obs.: o proto desta versão do whatsmeow não expõe canonicalURL no
	// ExtendedTextMessage — MatchedText (a URL como digitada) é o que o
	// app usa para casar o cartão com o link do texto.
	ext := &waE2E.ExtendedTextMessage{
		Text:        proto.String(text),
		MatchedText: proto.String(p.URL),
		Title:       proto.String(p.Title),
	}
	if p.Description != "" {
		ext.Description = proto.String(p.Description)
	}
	if len(p.Thumbnail) > 0 {
		ext.JPEGThumbnail = p.Thumbnail
	}
	if quotedID != "" {
		ext.ContextInfo = &waE2E.ContextInfo{
			StanzaID:      proto.String(quotedID),
			QuotedMessage: &waE2E.Message{Conversation: proto.String("")},
		}
	}
	return &waE2E.Message{ExtendedTextMessage: ext}
}

// UploadKind maps a mediaType string to the whatsmeow.MediaType used for upload.
func UploadKind(mediaType string) (whatsmeow.MediaType, error) {
	switch mediaType {
	case "image":
		return whatsmeow.MediaImage, nil
	case "video":
		return whatsmeow.MediaVideo, nil
	case "document":
		return whatsmeow.MediaDocument, nil
	default:
		return "", fmt.Errorf("%w: mediaType must be image|video|document", model.ErrBadRequest)
	}
}

// BuildMedia builds an image, video or document message from an upload response.
func BuildMedia(up whatsmeow.UploadResponse, mediaType, mimeType, caption, fileName string) (*waE2E.Message, error) {
	switch mediaType {
	case "image":
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
			FileLength: proto.Uint64(up.FileLength), Mimetype: proto.String(mimeType),
			Caption: proto.String(caption),
		}}, nil
	case "video":
		return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
			FileLength: proto.Uint64(up.FileLength), Mimetype: proto.String(mimeType),
			Caption: proto.String(caption),
		}}, nil
	case "document":
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
			FileLength: proto.Uint64(up.FileLength), Mimetype: proto.String(mimeType),
			FileName: proto.String(fileName), Caption: proto.String(caption),
		}}, nil
	default:
		return nil, fmt.Errorf("%w: mediaType must be image|video|document", model.ErrBadRequest)
	}
}

// BuildAudio builds a PTT (push-to-talk) voice note message encoded as ogg/opus.
// Seconds é obrigatório na prática: sem ele o WhatsApp mobile mostra duração
// aleatória e pode recusar tocar o áudio (whatsmeow #517). Waveform (64
// buckets 0-100) é opcional — sem ele a bolha fica com a linha chapada.
func BuildAudio(up whatsmeow.UploadResponse, seconds uint32, waveform []byte) *waE2E.Message {
	audio := &waE2E.AudioMessage{
		URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
		MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
		FileLength: proto.Uint64(up.FileLength),
		Mimetype:   proto.String("audio/ogg; codecs=opus"),
		PTT:        proto.Bool(true),
		Seconds:    proto.Uint32(seconds),
	}
	if len(waveform) > 0 {
		audio.Waveform = waveform
	}
	return &waE2E.Message{AudioMessage: audio}
}

// escapeVCard escapes a value for safe embedding inside a single vCard 3.0
// text-value line: it strips CR/LF (a raw newline would let the value inject
// arbitrary extra vCard lines, e.g. a bogus second TEL) and backslash-escapes
// the characters vCard reserves as structural (backslash, semicolon, comma).
// Backslash must be escaped first so the escaping of the other characters
// isn't itself re-escaped.
func escapeVCard(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, ";", "\\;")
	s = strings.ReplaceAll(s, ",", "\\,")
	return s
}

// BuildContact builds a contact-card (vCard 3.0) message.
func BuildContact(displayName, phone string) *waE2E.Message {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
	normalizedPhone := "+" + digits
	// Only the FN value is attacker-controllable free text; digits/
	// normalizedPhone are already digit-only/'+'-prefixed above, so they
	// cannot carry vCard line-injection characters, but escapeVCard is a
	// no-op on pure digit strings so applying it there too would be harmless.
	vcard := fmt.Sprintf("BEGIN:VCARD\nVERSION:3.0\nFN:%s\nTEL;type=CELL;waid=%s:%s\nEND:VCARD",
		escapeVCard(displayName), digits, normalizedPhone)
	return &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
		DisplayName: proto.String(displayName),
		Vcard:       proto.String(vcard),
	}}
}

// BuildSticker builds a sticker message from an already-uploaded WebP.
func BuildSticker(up whatsmeow.UploadResponse) *waE2E.Message {
	return &waE2E.Message{StickerMessage: &waE2E.StickerMessage{
		URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
		MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
		FileLength: proto.Uint64(up.FileLength), Mimetype: proto.String("image/webp"),
	}}
}
