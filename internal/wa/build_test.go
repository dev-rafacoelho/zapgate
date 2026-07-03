package wa

import (
	"testing"

	"go.mau.fi/whatsmeow"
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

func TestBuildMediaImage(t *testing.T) {
	up := whatsmeow.UploadResponse{URL: "u", DirectPath: "d", FileLength: 5}
	m, err := BuildMedia(up, "image", "image/jpeg", "legenda", "")
	if err != nil {
		t.Fatal(err)
	}
	img := m.GetImageMessage()
	if img.GetURL() != "u" || img.GetMimetype() != "image/jpeg" || img.GetCaption() != "legenda" {
		t.Fatalf("bad image: %v", m)
	}
}

func TestBuildMediaBadType(t *testing.T) {
	if _, err := BuildMedia(whatsmeow.UploadResponse{}, "gif", "x", "", ""); err == nil {
		t.Fatal("expected error")
	}
}

func TestBuildAudioIsPTT(t *testing.T) {
	m := BuildAudio(whatsmeow.UploadResponse{URL: "u"})
	if !m.GetAudioMessage().GetPTT() || m.GetAudioMessage().GetMimetype() != "audio/ogg; codecs=opus" {
		t.Fatalf("bad audio: %v", m)
	}
}
