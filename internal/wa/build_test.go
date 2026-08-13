package wa

import (
	"strings"
	"testing"

	"go.mau.fi/whatsmeow"

	"github.com/zapprobr/zapgate/internal/linkpreview"
)

func TestBuildTextPlain(t *testing.T) {
	m := BuildText("oi", "")
	if m.GetConversation() != "oi" {
		t.Fatalf("bad: %v", m)
	}
}

func TestBuildTextQuoted(t *testing.T) {
	m := BuildText("oi", "MSGID")
	ext := m.GetExtendedTextMessage()
	if ext.GetText() != "oi" || ext.GetContextInfo().GetStanzaID() != "MSGID" {
		t.Fatalf("bad quoted: %v", m)
	}
}

func TestBuildTextPreview(t *testing.T) {
	p := &linkpreview.Preview{
		URL: "https://maps.app.goo.gl/x", CanonicalURL: "https://google.com/maps/place/y",
		Title: "Gran Canario", Description: "Bairro planejado", Thumbnail: []byte{0xff, 0xd8},
	}
	m := BuildTextPreview("Segue https://maps.app.goo.gl/x", "", p)
	ext := m.GetExtendedTextMessage()
	if ext.GetText() != "Segue https://maps.app.goo.gl/x" || ext.GetMatchedText() != p.URL ||
		ext.GetTitle() != "Gran Canario" ||
		ext.GetDescription() != "Bairro planejado" || string(ext.GetJPEGThumbnail()) != "\xff\xd8" {
		t.Fatalf("bad preview: %v", m)
	}
	if ext.GetContextInfo().GetStanzaID() != "" {
		t.Fatalf("sem quote não deve ter ContextInfo: %v", m)
	}
}

func TestBuildTextPreviewQuoted(t *testing.T) {
	p := &linkpreview.Preview{URL: "https://x.com", CanonicalURL: "https://x.com", Title: "X"}
	m := BuildTextPreview("https://x.com", "MSGID", p)
	ext := m.GetExtendedTextMessage()
	if ext.GetTitle() != "X" || ext.GetContextInfo().GetStanzaID() != "MSGID" {
		t.Fatalf("bad quoted preview: %v", m)
	}
}

func TestBuildMediaImage(t *testing.T) {
	up := whatsmeow.UploadResponse{URL: "u", DirectPath: "d", MediaKey: []byte{1, 2}, FileEncSHA256: []byte{3, 4},
		FileSHA256: []byte{5, 6}, FileLength: 5}
	m, err := BuildMedia(up, "image", "image/jpeg", "legenda", "")
	if err != nil {
		t.Fatal(err)
	}
	img := m.GetImageMessage()
	if img.GetURL() != "u" || img.GetDirectPath() != "d" || string(img.GetMediaKey()) != "\x01\x02" ||
		string(img.GetFileEncSHA256()) != "\x03\x04" || string(img.GetFileSHA256()) != "\x05\x06" ||
		img.GetFileLength() != 5 {
		t.Fatalf("bad image upload fields: %v", m)
	}
	if img.GetMimetype() != "image/jpeg" || img.GetCaption() != "legenda" {
		t.Fatalf("bad image: %v", m)
	}
}

func TestBuildMediaVideo(t *testing.T) {
	up := whatsmeow.UploadResponse{URL: "u", DirectPath: "d", MediaKey: []byte{1, 2}, FileEncSHA256: []byte{3, 4},
		FileSHA256: []byte{5, 6}, FileLength: 7}
	m, err := BuildMedia(up, "video", "video/mp4", "legenda", "")
	if err != nil {
		t.Fatal(err)
	}
	v := m.GetVideoMessage()
	if v.GetURL() != "u" || v.GetDirectPath() != "d" || string(v.GetMediaKey()) != "\x01\x02" ||
		string(v.GetFileEncSHA256()) != "\x03\x04" || string(v.GetFileSHA256()) != "\x05\x06" ||
		v.GetFileLength() != 7 {
		t.Fatalf("bad video upload fields: %v", m)
	}
	if v.GetMimetype() != "video/mp4" || v.GetCaption() != "legenda" {
		t.Fatalf("bad video: %v", m)
	}
}

func TestBuildMediaDocument(t *testing.T) {
	up := whatsmeow.UploadResponse{URL: "u", DirectPath: "d", MediaKey: []byte{1, 2}, FileEncSHA256: []byte{3, 4},
		FileSHA256: []byte{5, 6}, FileLength: 9}
	m, err := BuildMedia(up, "document", "application/pdf", "legenda", "doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	doc := m.GetDocumentMessage()
	if doc.GetURL() != "u" || doc.GetDirectPath() != "d" || string(doc.GetMediaKey()) != "\x01\x02" ||
		string(doc.GetFileEncSHA256()) != "\x03\x04" || string(doc.GetFileSHA256()) != "\x05\x06" ||
		doc.GetFileLength() != 9 {
		t.Fatalf("bad document upload fields: %v", m)
	}
	if doc.GetMimetype() != "application/pdf" || doc.GetCaption() != "legenda" || doc.GetFileName() != "doc.pdf" {
		t.Fatalf("bad document: %v", m)
	}
}

func TestBuildMediaBadType(t *testing.T) {
	if _, err := BuildMedia(whatsmeow.UploadResponse{}, "gif", "x", "", ""); err == nil {
		t.Fatal("expected error")
	}
}

func TestBuildAudioIsPTT(t *testing.T) {
	wave := make([]byte, 64)
	m := BuildAudio(whatsmeow.UploadResponse{URL: "u"}, 4, wave)
	a := m.GetAudioMessage()
	if !a.GetPTT() || a.GetMimetype() != "audio/ogg; codecs=opus" {
		t.Fatalf("bad audio: %v", m)
	}
	// Sem Seconds o WhatsApp mobile mostra duração aleatória e recusa tocar
	// (whatsmeow #517); waveform ausente vira linha chapada.
	if a.GetSeconds() != 4 {
		t.Fatalf("expected seconds=4, got %d", a.GetSeconds())
	}
	if len(a.GetWaveform()) != 64 {
		t.Fatalf("expected 64-byte waveform, got %d", len(a.GetWaveform()))
	}
}

func TestBuildAudioOmitsEmptyWaveform(t *testing.T) {
	m := BuildAudio(whatsmeow.UploadResponse{URL: "u"}, 4, nil)
	if m.GetAudioMessage().GetWaveform() != nil {
		t.Fatalf("expected nil waveform: %v", m)
	}
}

func TestBuildContact(t *testing.T) {
	m := BuildContact("Jane Doe", "+55 (11) 99999-9999")
	c := m.GetContactMessage()
	if c.GetDisplayName() != "Jane Doe" {
		t.Fatalf("bad display name: %v", m)
	}
	if !strings.Contains(c.GetVcard(), "FN:Jane Doe") {
		t.Fatalf("bad vcard: %q", c.GetVcard())
	}
	if !strings.Contains(c.GetVcard(), "TEL;type=CELL;waid=5511999999999:+5511999999999") {
		t.Fatalf("TEL not normalized to +digits: %q", c.GetVcard())
	}
}

func TestBuildContactEscapesNewline(t *testing.T) {
	m := BuildContact("Jane\nTEL;waid=999:+999", "+55 (11) 99999-9999")
	c := m.GetContactMessage()
	vcard := c.GetVcard()
	if !strings.Contains(vcard, "TEL;type=CELL;waid=5511999999999:+5511999999999") {
		t.Fatalf("expected legitimate TEL line intact: %q", vcard)
	}
	// The only real TEL line must be the legitimate one built from `phone`;
	// the injected "TEL;waid=999:+999" from displayName must not appear as
	// its own line (i.e. not preceded by a newline).
	if strings.Contains(vcard, "\nTEL;waid=999:+999") {
		t.Fatalf("newline injection produced a second TEL line: %q", vcard)
	}
	lines := strings.Split(vcard, "\n")
	telLines := 0
	for _, l := range lines {
		if strings.HasPrefix(l, "TEL") {
			telLines++
		}
	}
	if telLines != 1 {
		t.Fatalf("want exactly 1 TEL line, got %d: %q", telLines, vcard)
	}
	if strings.Contains(vcard, "\n") == false {
		t.Fatalf("vcard should still contain its normal structural newlines: %q", vcard)
	}
	// The injected content must appear inline within the FN line, not as a
	// separate line.
	fnLine := lines[2]
	if !strings.HasPrefix(fnLine, "FN:") || !strings.Contains(fnLine, `TEL\;waid=999:+999`) {
		t.Fatalf("expected injected (escaped) content folded into FN line, got lines: %q", lines)
	}
}

func TestBuildContactEscapesSpecials(t *testing.T) {
	m := BuildContact(`Jane; Doe, Inc\`, "+55 (11) 99999-9999")
	vcard := m.GetContactMessage().GetVcard()
	if !strings.Contains(vcard, `FN:Jane\; Doe\, Inc\\`) {
		t.Fatalf("expected escaped specials in FN: %q", vcard)
	}
}

func TestBuildSticker(t *testing.T) {
	up := whatsmeow.UploadResponse{URL: "u", DirectPath: "d", MediaKey: []byte{1, 2}, FileEncSHA256: []byte{3, 4},
		FileSHA256: []byte{5, 6}, FileLength: 11}
	m := BuildSticker(up)
	st := m.GetStickerMessage()
	if st.GetURL() != "u" || st.GetDirectPath() != "d" || string(st.GetMediaKey()) != "\x01\x02" ||
		string(st.GetFileEncSHA256()) != "\x03\x04" || string(st.GetFileSHA256()) != "\x05\x06" ||
		st.GetFileLength() != 11 {
		t.Fatalf("bad sticker upload fields: %v", m)
	}
	if st.GetMimetype() != "image/webp" {
		t.Fatalf("bad sticker mimetype: %v", m)
	}
}
