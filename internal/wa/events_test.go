package wa

import (
	"bytes"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	waSyncAction "go.mau.fi/whatsmeow/proto/waSyncAction"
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

func TestMapMessageLIDChatFromMeUsesRecipientAlt(t *testing.T) {
	// DM enviado por mim para um chat endereçado por LID: o telefone real
	// chega em RecipientAlt e é ele que deve ir no webhook, nunca o @lid.
	info := msgInfo(true)
	info.Chat = types.NewJID("7434672304142", types.HiddenUserServer)
	info.RecipientAlt = types.NewJID("5511888888888", types.DefaultUserServer)
	evt := &events.Message{Info: info, Message: &waE2E.Message{Conversation: proto.String("oi")}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.To != "5511888888888@s.whatsapp.net" {
		t.Fatalf("to must be the PN jid, got %q", d.To)
	}
}

func TestMapMessageLIDSenderUsesSenderAlt(t *testing.T) {
	// DM recebido de contato endereçado por LID: chat == sender == @lid e o
	// telefone real chega em SenderAlt.
	info := msgInfo(false)
	lid := types.NewJID("7434672304142", types.HiddenUserServer)
	info.Chat, info.Sender = lid.ToNonAD(), lid
	info.SenderAlt = types.NewJID("5511999999999", types.DefaultUserServer)
	evt := &events.Message{Info: info, Message: &waE2E.Message{Conversation: proto.String("oi")}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.From != "5511999999999@s.whatsapp.net" || d.To != "5511999999999@s.whatsapp.net" {
		t.Fatalf("from/to must be the PN jid, got from=%q to=%q", d.From, d.To)
	}
}

func TestMapMessageLIDGroupParticipantUsesSenderAlt(t *testing.T) {
	// Mensagem de grupo com participante endereçado por LID: o chat continua
	// sendo o grupo e o From vira o telefone real do participante.
	info := msgInfo(false)
	info.Chat = types.NewJID("120363000000000000", types.GroupServer)
	info.Sender = types.NewJID("7434672304142", types.HiddenUserServer)
	info.SenderAlt = types.NewJID("5511999999999", types.DefaultUserServer)
	evt := &events.Message{Info: info, Message: &waE2E.Message{Conversation: proto.String("oi")}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if !d.IsGroup || d.To != "120363000000000000@g.us" || d.From != "5511999999999@s.whatsapp.net" {
		t.Fatalf("group lid participant: %+v", d)
	}
}

func TestMapMessageLIDWithoutAltKeepsLID(t *testing.T) {
	// Sem mapeamento disponível não há o que resolver: mantém o @lid em vez
	// de inventar um número (o fallback via store fica no manager).
	info := msgInfo(false)
	lid := types.NewJID("7434672304142", types.HiddenUserServer)
	info.Chat, info.Sender = lid.ToNonAD(), lid
	evt := &events.Message{Info: info, Message: &waE2E.Message{Conversation: proto.String("oi")}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.To != "7434672304142@lid" {
		t.Fatalf("to: %q", d.To)
	}
}

func TestMapReactionLIDSenderUsesSenderAlt(t *testing.T) {
	info := msgInfo(false)
	lid := types.NewJID("7434672304142", types.HiddenUserServer)
	info.Chat, info.Sender = lid.ToNonAD(), lid
	info.SenderAlt = types.NewJID("5511999999999", types.DefaultUserServer)
	evt := &events.Message{Info: info, Message: &waE2E.Message{
		ReactionMessage: &waE2E.ReactionMessage{
			Key:  &waCommon.MessageKey{ID: proto.String("MSG1")},
			Text: proto.String("👍"),
		},
	}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.ReactionData)
	if d.From != "5511999999999@s.whatsapp.net" {
		t.Fatalf("from: %q", d.From)
	}
}

func TestMapReceiptLIDChatUsesSenderAlt(t *testing.T) {
	// Recibo de leitura vindo de contato LID: o To do message.status precisa
	// ser o telefone real para o backend achar a conversa.
	evt := &events.Receipt{
		MessageSource: types.MessageSource{
			Chat:      types.NewJID("7434672304142", types.HiddenUserServer),
			Sender:    types.NewJID("7434672304142", types.HiddenUserServer),
			SenderAlt: types.NewJID("5511888888888", types.DefaultUserServer),
		},
		MessageIDs: []types.MessageID{"A"},
		Type:       types.ReceiptTypeRead,
	}
	evs := MapReceipt("inst", evt)
	if len(evs) != 1 || evs[0].Data.(model.StatusData).To != "5511888888888@s.whatsapp.net" {
		t.Fatalf("evs: %+v", evs)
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

func TestMapReactionMessage(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ReactionMessage: &waE2E.ReactionMessage{
			Key:  &waCommon.MessageKey{ID: proto.String("MSG1")},
			Text: proto.String("👍"),
		},
	}}
	e, mk := MapMessage("inst", evt)
	if e.Event != "message.reaction" || e.Instance != "inst" {
		t.Fatalf("envelope: %+v", e)
	}
	d := e.Data.(model.ReactionData)
	if d.ID != "MSG1" || d.Emoji != "👍" || d.FromMe || d.SenderName != "Rafael" {
		t.Fatalf("data: %+v", d)
	}
	if mk != nil {
		t.Fatal("reaction must not produce media keys")
	}
}

func TestMapReactionMessageRemovedEmojiStillEmits(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ReactionMessage: &waE2E.ReactionMessage{
			Key:  &waCommon.MessageKey{ID: proto.String("MSG1")},
			Text: proto.String(""),
		},
	}}
	e, _ := MapMessage("inst", evt)
	if e.Event != "message.reaction" {
		t.Fatalf("want message.reaction, got %s", e.Event)
	}
	d := e.Data.(model.ReactionData)
	if d.Emoji != "" {
		t.Fatalf("expected empty emoji (removed reaction), got %+v", d)
	}
}

func TestMapRevokedMessage(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_REVOKE.Enum(),
			Key:  &waCommon.MessageKey{ID: proto.String("MSG1")},
		},
	}}
	e, mk := MapMessage("inst", evt)
	if e.Event != "message.deleted" {
		t.Fatalf("want message.deleted, got %s", e.Event)
	}
	d := e.Data.(model.DeletedData)
	if d.ID != "MSG1" {
		t.Fatalf("data: %+v", d)
	}
	if mk != nil {
		t.Fatal("revoke must not produce media keys")
	}
}

func TestMapEditedMessage(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key:  &waCommon.MessageKey{ID: proto.String("MSG1")},
			EditedMessage: &waE2E.Message{
				Conversation: proto.String("texto editado"),
			},
		},
	}}
	e, mk := MapMessage("inst", evt)
	if e.Event != "message.edited" {
		t.Fatalf("want message.edited, got %s", e.Event)
	}
	d := e.Data.(model.EditedData)
	if d.ID != "MSG1" || d.Text != "texto editado" {
		t.Fatalf("data: %+v", d)
	}
	if mk != nil {
		t.Fatal("edit must not produce media keys")
	}
}

func TestMapProtocolMessageNilTypeNotDeleted(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Key: &waCommon.MessageKey{ID: proto.String("MSG1")},
		},
	}}
	e, mk := MapMessage("inst", evt)
	if e.Event == "message.deleted" {
		t.Fatalf("protocol message with nil Type must not be classified as message.deleted: %+v", e)
	}
	d, ok := e.Data.(model.MessageData)
	if !ok || d.Type != "other" {
		t.Fatalf("want fall-through to type other, got event=%s data=%+v", e.Event, e.Data)
	}
	if mk != nil {
		t.Fatal("nil-type protocol message must not produce media keys")
	}
}

func TestMapGroupInfo(t *testing.T) {
	evt := &events.GroupInfo{
		JID:       types.NewJID("123456", types.GroupServer),
		Timestamp: time.Unix(1751545200, 0),
		Name:      &types.GroupName{Name: "Novo Nome"},
		Topic:     &types.GroupTopic{Topic: "Novo Topico"},
		Join:      []types.JID{types.NewJID("5511999999999", types.DefaultUserServer)},
		Leave:     []types.JID{types.NewJID("5511888888888", types.DefaultUserServer)},
	}
	e := MapGroupInfo("inst", evt)
	if e.Event != "group.update" || e.Instance != "inst" {
		t.Fatalf("envelope: %+v", e)
	}
	d := e.Data.(model.GroupUpdateData)
	if d.JID != "123456@g.us" || d.Name != "Novo Nome" || d.Topic != "Novo Topico" {
		t.Fatalf("data: %+v", d)
	}
	if len(d.Join) != 1 || d.Join[0] != "5511999999999@s.whatsapp.net" {
		t.Fatalf("join: %+v", d.Join)
	}
	if len(d.Leave) != 1 || d.Leave[0] != "5511888888888@s.whatsapp.net" {
		t.Fatalf("leave: %+v", d.Leave)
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

func TestMapContactMessage(t *testing.T) {
	vcard := "BEGIN:VCARD\nVERSION:3.0\nFN:Jane Doe\nTEL;type=CELL;waid=5511777777777:+55 11 77777-7777\nEND:VCARD"
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Jane Doe"),
			Vcard:       proto.String(vcard),
		},
	}}
	e, mk := MapMessage("inst", evt)
	if e.Event != "message.received" {
		t.Fatalf("envelope: %+v", e)
	}
	d := e.Data.(model.MessageData)
	if d.Type != "contact" || d.Contact == nil {
		t.Fatalf("data: %+v", d)
	}
	if d.Contact.DisplayName != "Jane Doe" || d.Contact.Phone != "5511777777777" {
		t.Fatalf("contact: %+v", d.Contact)
	}
	if mk != nil {
		t.Fatal("contact message must not produce media keys")
	}
}

func TestMapContactMessagePhoneFromTELWithoutWaid(t *testing.T) {
	vcard := "BEGIN:VCARD\nVERSION:3.0\nFN:Jane\nitem1.TEL:+55 (11) 66666-6666\nEND:VCARD"
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Jane"),
			Vcard:       proto.String(vcard),
		},
	}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.Contact == nil || d.Contact.Phone != "5511666666666" {
		t.Fatalf("contact: %+v", d.Contact)
	}
}

func TestMapContactsArrayMessageUsesFirstContact(t *testing.T) {
	vcard := "BEGIN:VCARD\nVERSION:3.0\nFN:Primeiro\nTEL;waid=5511555555555:+55 11 55555-5555\nEND:VCARD"
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ContactsArrayMessage: &waE2E.ContactsArrayMessage{
			DisplayName: proto.String("2 contatos"),
			Contacts: []*waE2E.ContactMessage{
				{DisplayName: proto.String("Primeiro"), Vcard: proto.String(vcard)},
				{DisplayName: proto.String("Segundo")},
			},
		},
	}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.Type != "contact" || d.Contact == nil {
		t.Fatalf("data: %+v", d)
	}
	if d.Contact.DisplayName != "Primeiro" || d.Contact.Phone != "5511555555555" {
		t.Fatalf("contact: %+v", d.Contact)
	}
}

func TestMapLocationMessage(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		LocationMessage: &waE2E.LocationMessage{
			DegreesLatitude:  proto.Float64(-23.55052),
			DegreesLongitude: proto.Float64(-46.633308),
			Name:             proto.String("Praça da Sé"),
			Address:          proto.String("Sé, São Paulo"),
		},
	}}
	e, mk := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.Type != "location" || d.Location == nil {
		t.Fatalf("data: %+v", d)
	}
	if d.Location.Latitude != -23.55052 || d.Location.Longitude != -46.633308 ||
		d.Location.Name != "Praça da Sé" || d.Location.Address != "Sé, São Paulo" {
		t.Fatalf("location: %+v", d.Location)
	}
	if mk != nil {
		t.Fatal("location message must not produce media keys")
	}
}

func TestMapForwardedFlag(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text:        proto.String("fwd"),
			ContextInfo: &waE2E.ContextInfo{IsForwarded: proto.Bool(true), ForwardingScore: proto.Uint32(1)},
		},
	}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if !d.Forwarded {
		t.Fatalf("want forwarded=true, got %+v", d)
	}
}

func TestMapNotForwardedByDefault(t *testing.T) {
	evt := &events.Message{Info: msgInfo(false), Message: &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("normal")},
	}}
	e, _ := MapMessage("inst", evt)
	d := e.Data.(model.MessageData)
	if d.Forwarded {
		t.Fatalf("want forwarded=false, got %+v", d)
	}
}

func TestMapLabelEdit(t *testing.T) {
	evt := &events.LabelEdit{
		LabelID:   "7",
		Timestamp: time.Unix(1751545200, 0),
		Action:    &waSyncAction.LabelEditAction{Name: proto.String("VIP"), Color: proto.Int32(3)},
	}
	e := MapLabelEdit("inst", evt)
	if e.Event != "label.edit" || e.Instance != "inst" || e.Timestamp != 1751545200 {
		t.Fatalf("envelope: %+v", e)
	}
	d := e.Data.(model.LabelEditData)
	if d.LabelID != "7" || d.Name != "VIP" || d.Color != 3 || d.Deleted {
		t.Fatalf("data: %+v", d)
	}
}

func TestMapLabelEditDeleted(t *testing.T) {
	evt := &events.LabelEdit{
		LabelID: "7", Timestamp: time.Unix(1751545200, 0),
		Action: &waSyncAction.LabelEditAction{Name: proto.String("VIP"), Deleted: proto.Bool(true)},
	}
	d := MapLabelEdit("inst", evt).Data.(model.LabelEditData)
	if !d.Deleted {
		t.Fatalf("data: %+v", d)
	}
}

func TestMapChatLabel(t *testing.T) {
	evt := &events.LabelAssociationChat{
		JID:       types.NewJID("5566999562005", types.DefaultUserServer),
		Timestamp: time.Unix(1751545200, 0), LabelID: "7",
		Action: &waSyncAction.LabelAssociationAction{Labeled: proto.Bool(true)},
	}
	e := MapChatLabel("inst", "5566999562005@s.whatsapp.net", evt)
	if e.Event != "chat.label" {
		t.Fatalf("envelope: %+v", e)
	}
	d := e.Data.(model.ChatLabelData)
	if d.ChatJID != "5566999562005@s.whatsapp.net" || d.LabelID != "7" || !d.Labeled {
		t.Fatalf("data: %+v", d)
	}
}

func TestMapChatLabelUnlabeled(t *testing.T) {
	evt := &events.LabelAssociationChat{
		JID:       types.NewJID("5566999562005", types.DefaultUserServer),
		Timestamp: time.Unix(1751545200, 0), LabelID: "7",
		Action: &waSyncAction.LabelAssociationAction{Labeled: proto.Bool(false)},
	}
	if d := MapChatLabel("inst", "x@s.whatsapp.net", evt).Data.(model.ChatLabelData); d.Labeled {
		t.Fatalf("data: %+v", d)
	}
}
