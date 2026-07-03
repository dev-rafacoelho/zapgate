package wa

import (
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/zapprobr/zapgate/internal/model"
)

// MapMessage converts a whatsmeow incoming/outgoing message event into a clean
// webhook Event. The event name is "message.received" or "message.sent"
// depending on evt.Info.IsFromMe. When the message carries downloadable
// media, the returned *model.MediaKeys is non-nil and holds everything
// needed to download it later; otherwise it is nil.
func MapMessage(instance string, evt *events.Message) (model.Event, *model.MediaKeys) {
	info := evt.Info
	d := model.MessageData{
		ID:         info.ID,
		From:       info.Sender.ToNonAD().String(),
		To:         info.Chat.ToNonAD().String(),
		IsGroup:    info.Chat.Server == types.GroupServer,
		SenderName: info.PushName,
		Timestamp:  info.Timestamp.Unix(),
	}
	var mk *model.MediaKeys
	msg := evt.Message
	if dsm := msg.GetDeviceSentMessage(); dsm.GetMessage() != nil {
		msg = dsm.GetMessage()
	}
	switch {
	case msg.GetConversation() != "":
		d.Type, d.Text = "text", msg.GetConversation()
	case msg.GetExtendedTextMessage() != nil:
		ext := msg.GetExtendedTextMessage()
		d.Type, d.Text = "text", ext.GetText()
		d.QuotedID = ext.GetContextInfo().GetStanzaID()
	case msg.GetImageMessage() != nil:
		m := msg.GetImageMessage()
		d.Type, d.Text = "image", m.GetCaption()
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Media, mk = mediaParts(instance, info.ID, "image", m.GetMimetype(), "", m)
	case msg.GetVideoMessage() != nil:
		m := msg.GetVideoMessage()
		d.Type, d.Text = "video", m.GetCaption()
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Media, mk = mediaParts(instance, info.ID, "video", m.GetMimetype(), "", m)
	case msg.GetAudioMessage() != nil:
		m := msg.GetAudioMessage()
		d.Type = "audio"
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Media, mk = mediaParts(instance, info.ID, "audio", m.GetMimetype(), "", m)
	case msg.GetDocumentMessage() != nil:
		m := msg.GetDocumentMessage()
		d.Type, d.Text = "document", m.GetCaption()
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Media, mk = mediaParts(instance, info.ID, "document", m.GetMimetype(), m.GetFileName(), m)
	case msg.GetStickerMessage() != nil:
		m := msg.GetStickerMessage()
		d.Type = "sticker"
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Media, mk = mediaParts(instance, info.ID, "sticker", m.GetMimetype(), "", m)
	default:
		d.Type = "other"
	}
	name := "message.received"
	if info.IsFromMe {
		name = "message.sent"
	}
	return model.Event{Event: name, Instance: instance, Timestamp: info.Timestamp.Unix(), Data: d}, mk
}

// downloadable is the subset of getters shared by whatsmeow's media message
// types (image/video/audio/document/sticker), used to build model.MediaKeys
// without repeating the same five-field extraction for each type.
type downloadable interface {
	GetDirectPath() string
	GetMediaKey() []byte
	GetFileEncSHA256() []byte
	GetFileSHA256() []byte
	GetFileLength() uint64
}

var (
	_ downloadable = (*waE2E.ImageMessage)(nil)
	_ downloadable = (*waE2E.VideoMessage)(nil)
	_ downloadable = (*waE2E.AudioMessage)(nil)
	_ downloadable = (*waE2E.DocumentMessage)(nil)
	_ downloadable = (*waE2E.StickerMessage)(nil)
)

func mediaParts(instance, msgID, mediaType, mime, fileName string, m downloadable) (*model.MediaInfo, *model.MediaKeys) {
	info := &model.MediaInfo{MimeType: mime, FileName: fileName, Size: m.GetFileLength()}
	mk := &model.MediaKeys{
		MessageID: msgID, Instance: instance, DirectPath: m.GetDirectPath(),
		MediaKey: m.GetMediaKey(), FileEncSHA256: m.GetFileEncSHA256(), FileSHA256: m.GetFileSHA256(),
		FileLength: m.GetFileLength(), MediaType: mediaType, MimeType: mime, FileName: fileName,
	}
	return info, mk
}

// MapReceipt converts a whatsmeow delivery/read receipt event into zero or
// more "message.status" Events, one per message ID acknowledged by the
// receipt. Receipt types other than delivered/read (sender echoes, retries,
// played, etc.) are not surfaced and yield an empty slice.
func MapReceipt(instance string, evt *events.Receipt) []model.Event {
	var status string
	switch evt.Type {
	case types.ReceiptTypeDelivered:
		status = "delivered"
	case types.ReceiptTypeRead:
		status = "read"
	default:
		return nil
	}
	out := make([]model.Event, 0, len(evt.MessageIDs))
	for _, id := range evt.MessageIDs {
		out = append(out, model.Event{
			Event: "message.status", Instance: instance, Timestamp: evt.Timestamp.Unix(),
			Data: model.StatusData{ID: string(id), To: evt.Chat.ToNonAD().String(), Status: status},
		})
	}
	return out
}
