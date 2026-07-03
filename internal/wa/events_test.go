package wa

import (
	"bytes"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/zapprobr/zapgate/internal/model"
)

func msgInfo(fromMe bool) types.MessageInfo {
	return types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat:     types.NewJID("5511888888888", types.DefaultUserServer),
			Sender:   types.NewJID("5511999999999", types.DefaultUserServer),
			IsFromMe: fromMe,
		},
		ID:        "MSG1",
		PushName:  "Rafael",
		Timestamp: time.Unix(1751545200, 0),
	}
}

func TestMapTextMessage(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false),
		Message: &waE2E.Message{Conversation: proto.String("olá")}}
	e, mk := MapMessage("inst", evt)
	if e.Event != "message.received" || e.Instance != "inst" {
		t.Fatalf("envelope: %+v", e)
	}
	d := e.Data.(model.MessageData)
	if d.Text != "olá" || d.Type != "text" || d.ID != "MSG1" || d.SenderName != "Rafael" || d.IsGroup {
		t.Fatalf("data: %+v", d)
	}
	if mk != nil {
		t.Fatal("text message must not produce media keys")
	}
}

func TestMapFromMeIsMessageSent(t *testing.T) {
	evt := &events.Message{Info: msgInfo(true),
		Message: &waE2E.Message{Conversation: proto.String("x")}}
	e, _ := MapMessage("inst", evt)
	if e.Event != "message.sent" {
		t.Fatalf("want message.sent, got %s", e.Event)
	}
}

func TestMapImageMessageProducesMediaKeys(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{
			URL: proto.String("u"), DirectPath: proto.String("/dp"),
			MediaKey: []byte{1}, FileEncSHA256: []byte{2}, FileSHA256: []byte{3},
			FileLength: proto.Uint64(99), Mimetype: proto.String("image/jpeg"),
			Caption: proto.String("legenda"),
		}}}
	e, mk := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.Type != "image" || d.Text != "legenda" || d.Media == nil || d.Media.MimeType != "image/jpeg" {
		t.Fatalf("data: %+v", d)
	}
	if mk == nil || mk.DirectPath != "/dp" || mk.MediaType != "image" || mk.FileLength != 99 {
		t.Fatalf("mk: %+v", mk)
	}
	if !bytes.Equal(mk.MediaKey, []byte{1}) || !bytes.Equal(mk.FileEncSHA256, []byte{2}) || !bytes.Equal(mk.FileSHA256, []byte{3}) {
		t.Fatalf("mk keys: %+v", mk)
	}
}

func TestMapImageReplyCarriesQuotedID(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{
			URL: proto.String("u"), DirectPath: proto.String("/dp"),
			MediaKey: []byte{1}, FileEncSHA256: []byte{2}, FileSHA256: []byte{3},
			FileLength: proto.Uint64(99), Mimetype: proto.String("image/jpeg"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("Q1")},
		}}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.QuotedID != "Q1" {
		t.Fatalf("quotedId: %+v", d)
	}
}

func TestMapDeviceSentMessageUnwrapped(t *testing.T) {
	evt := &events.Message{Info: msgInfo(true), Message: &waE2E.Message{
		DeviceSentMessage: &waE2E.DeviceSentMessage{
			Message: &waE2E.Message{Conversation: proto.String("eco")},
		},
	}}
	e, _ := MapMessage("inst", evt)
	if e.Event != "message.sent" {
		t.Fatalf("want message.sent, got %s", e.Event)
	}
	d := e.Data.(model.MessageData)
	if d.Type != "text" || d.Text != "eco" {
		t.Fatalf("data: %+v", d)
	}
}

func TestMapReceiptRead(t *testing.T) {
	evt := &events.Receipt{
		MessageSource: types.MessageSource{Chat: types.NewJID("5511888888888", types.DefaultUserServer)},
		MessageIDs:    []types.MessageID{"A", "B"},
		Type:          types.ReceiptTypeRead,
	}
	evs := MapReceipt("inst", evt)
	if len(evs) != 2 || evs[0].Event != "message.status" {
		t.Fatalf("evs: %+v", evs)
	}
	if evs[0].Data.(model.StatusData).Status != "read" {
		t.Fatalf("status: %+v", evs[0].Data)
	}
	if evs[1].Data.(model.StatusData).ID != "B" || evs[1].Data.(model.StatusData).Status != "read" {
		t.Fatalf("evs[1]: %+v", evs[1].Data)
	}
}

func TestMapReceiptUnsupportedTypeReturnsNil(t *testing.T) {
	evt := &events.Receipt{
		MessageSource: types.MessageSource{Chat: types.NewJID("5511888888888", types.DefaultUserServer)},
		MessageIDs:    []types.MessageID{"A"},
		Type:          types.ReceiptTypeSender,
	}
	evs := MapReceipt("inst", evt)
	if len(evs) != 0 {
		t.Fatalf("evs: %+v", evs)
	}
}
