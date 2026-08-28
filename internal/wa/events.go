package wa

import (
	"regexp"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/zapprobr/zapgate/internal/model"
)

// preferPN returns the phone-number (PN) form of a user JID when the event
// carries both addressing forms: primary @lid + alt @s.whatsapp.net → alt.
// Anything else passes through untouched. The backend stores contacts by
// phone number, so webhooks must never leak a LID when the PN is known.
func preferPN(primary, alt types.JID) types.JID {
	if primary.Server == types.HiddenUserServer && alt.Server == types.DefaultUserServer {
		return alt
	}
	return primary
}

// pnSender resolves the message sender to its PN form when available.
func pnSender(src *types.MessageSource) types.JID {
	return preferPN(src.Sender, src.SenderAlt)
}

// pnChat resolves a LID-addressed DM chat to the peer's PN. whatsmeow puts
// the PN in RecipientAlt for outgoing messages and in SenderAlt for incoming
// ones (where chat == sender). Groups and already-PN chats pass through.
func pnChat(src *types.MessageSource) types.JID {
	if src.Chat.Server != types.HiddenUserServer {
		return src.Chat
	}
	if src.IsFromMe {
		return preferPN(src.Chat, src.RecipientAlt)
	}
	return preferPN(src.Chat, src.SenderAlt)
}

// MapMessage converts a whatsmeow incoming/outgoing message event into a clean
// webhook Event. The event name is "message.received" or "message.sent"
// depending on evt.Info.IsFromMe. When the message carries downloadable
// media, the returned *model.MediaKeys is non-nil and holds everything
// needed to download it later; otherwise it is nil.
func MapMessage(instance string, evt *events.Message) (model.Event, *model.MediaKeys) {
	info := evt.Info
	d := model.MessageData{
		ID:         info.ID,
		From:       pnSender(&info.MessageSource).ToNonAD().String(),
		To:         pnChat(&info.MessageSource).ToNonAD().String(),
		IsGroup:    info.Chat.Server == types.GroupServer,
		SenderName: info.PushName,
		Timestamp:  info.Timestamp.Unix(),
	}
	var mk *model.MediaKeys
	msg := evt.Message
	if dsm := msg.GetDeviceSentMessage(); dsm.GetMessage() != nil {
		msg = dsm.GetMessage()
	}

	name := "message.received"
	if info.IsFromMe {
		name = "message.sent"
	}

	if r := msg.GetReactionMessage(); r != nil {
		return model.Event{Event: "message.reaction", Instance: instance, Timestamp: info.Timestamp.Unix(),
			Data: model.ReactionData{
				ID:         r.GetKey().GetID(),
				From:       pnSender(&info.MessageSource).ToNonAD().String(),
				SenderName: info.PushName,
				Emoji:      r.GetText(),
				FromMe:     info.IsFromMe,
			}}, nil
	}
	if p := msg.GetProtocolMessage(); p != nil && p.Type != nil {
		switch p.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			return model.Event{Event: "message.deleted", Instance: instance, Timestamp: info.Timestamp.Unix(),
				Data: model.DeletedData{ID: p.GetKey().GetID(), From: pnSender(&info.MessageSource).ToNonAD().String()}}, nil
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			editedText := extractText(p.GetEditedMessage())
			return model.Event{Event: "message.edited", Instance: instance, Timestamp: info.Timestamp.Unix(),
				Data: model.EditedData{ID: p.GetKey().GetID(), From: pnSender(&info.MessageSource).ToNonAD().String(), Text: editedText}}, nil
		}
	}

	switch {
	case msg.GetConversation() != "":
		d.Type, d.Text = "text", extractText(msg)
	case msg.GetExtendedTextMessage() != nil:
		ext := msg.GetExtendedTextMessage()
		d.Type, d.Text = "text", extractText(msg)
		d.QuotedID = ext.GetContextInfo().GetStanzaID()
		d.Forwarded = isForwarded(ext.GetContextInfo())
		d.Referral = referralFrom(ext.GetContextInfo())
	case msg.GetImageMessage() != nil:
		m := msg.GetImageMessage()
		d.Type, d.Text = "image", m.GetCaption()
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Forwarded = isForwarded(m.GetContextInfo())
		d.Referral = referralFrom(m.GetContextInfo())
		d.Media, mk = mediaParts(instance, info.ID, "image", m.GetMimetype(), "", m)
	case msg.GetVideoMessage() != nil:
		m := msg.GetVideoMessage()
		d.Type, d.Text = "video", m.GetCaption()
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Forwarded = isForwarded(m.GetContextInfo())
		d.Referral = referralFrom(m.GetContextInfo())
		d.Media, mk = mediaParts(instance, info.ID, "video", m.GetMimetype(), "", m)
	case msg.GetAudioMessage() != nil:
		m := msg.GetAudioMessage()
		d.Type = "audio"
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Forwarded = isForwarded(m.GetContextInfo())
		d.Media, mk = mediaParts(instance, info.ID, "audio", m.GetMimetype(), "", m)
	case msg.GetDocumentMessage() != nil:
		m := msg.GetDocumentMessage()
		d.Type, d.Text = "document", m.GetCaption()
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Forwarded = isForwarded(m.GetContextInfo())
		d.Media, mk = mediaParts(instance, info.ID, "document", m.GetMimetype(), m.GetFileName(), m)
	case msg.GetStickerMessage() != nil:
		m := msg.GetStickerMessage()
		d.Type = "sticker"
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Forwarded = isForwarded(m.GetContextInfo())
		d.Media, mk = mediaParts(instance, info.ID, "sticker", m.GetMimetype(), "", m)
	case msg.GetContactMessage() != nil:
		m := msg.GetContactMessage()
		d.Type = "contact"
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Forwarded = isForwarded(m.GetContextInfo())
		d.Contact = &model.ContactCard{
			DisplayName: m.GetDisplayName(),
			Phone:       phoneFromVCard(m.GetVcard()),
		}
	case msg.GetContactsArrayMessage() != nil:
		arr := msg.GetContactsArrayMessage()
		d.Type = "contact"
		d.QuotedID = arr.GetContextInfo().GetStanzaID()
		d.Forwarded = isForwarded(arr.GetContextInfo())
		if cs := arr.GetContacts(); len(cs) > 0 {
			card := &model.ContactCard{
				DisplayName: cs[0].GetDisplayName(),
				Phone:       phoneFromVCard(cs[0].GetVcard()),
			}
			if card.DisplayName == "" {
				card.DisplayName = arr.GetDisplayName()
			}
			d.Contact = card
		}
	case msg.GetLocationMessage() != nil:
		m := msg.GetLocationMessage()
		d.Type = "location"
		d.QuotedID = m.GetContextInfo().GetStanzaID()
		d.Forwarded = isForwarded(m.GetContextInfo())
		d.Location = &model.LocationInfo{
			Latitude:  m.GetDegreesLatitude(),
			Longitude: m.GetDegreesLongitude(),
			Name:      m.GetName(),
			Address:   m.GetAddress(),
		}
	default:
		d.Type = "other"
	}
	return model.Event{Event: name, Instance: instance, Timestamp: info.Timestamp.Unix(), Data: d}, mk
}

// isForwarded reports whether the message's context info marks it as
// forwarded (either the boolean flag or a positive forwarding score).
func isForwarded(ci *waE2E.ContextInfo) bool {
	return ci.GetIsForwarded() || ci.GetForwardingScore() > 0
}

// referralFrom maps ContextInfo.ExternalAdReply (the click-to-WhatsApp ad
// context WhatsApp attaches to the first message sent from an ad) into the
// webhook payload. Nil when the message did not come from an ad — the JSON
// field is omitted entirely in that case.
func referralFrom(ci *waE2E.ContextInfo) *model.ReferralInfo {
	ad := ci.GetExternalAdReply()
	if ad == nil {
		return nil
	}
	r := &model.ReferralInfo{
		Title:      ad.GetTitle(),
		Body:       ad.GetBody(),
		SourceURL:  ad.GetSourceURL(),
		SourceID:   ad.GetSourceID(),
		SourceType: ad.GetSourceType(),
	}
	if *r == (model.ReferralInfo{}) {
		return nil
	}
	return r
}

var (
	vcardWaidRE = regexp.MustCompile(`(?i)waid=(\d+)`)
	vcardTelRE  = regexp.MustCompile(`(?im)^(?:item\d+\.)?TEL[^:]*:(.+?)\s*$`)
)

// phoneFromVCard extracts the contact's phone number (digits only) from a
// vCard 3.0 payload. The waid= parameter is preferred because it carries the
// canonical WhatsApp id; the first TEL line is the fallback.
func phoneFromVCard(vcard string) string {
	if m := vcardWaidRE.FindStringSubmatch(vcard); m != nil {
		return m[1]
	}
	if m := vcardTelRE.FindStringSubmatch(vcard); m != nil {
		return digitsOnly(m[1])
	}
	return ""
}

// extractText pulls the plain-text content out of a *waE2E.Message using the
// same conversation/extended-text precedence as the normal message path.
// Used for edited-message payloads, whose new content arrives as a nested
// *waE2E.Message on ProtocolMessage.EditedMessage.
func extractText(msg *waE2E.Message) string {
	if msg == nil {
		return ""
	}
	if c := msg.GetConversation(); c != "" {
		return c
	}
	return msg.GetExtendedTextMessage().GetText()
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
			Data: model.StatusData{ID: string(id), To: pnChat(&evt.MessageSource).ToNonAD().String(), Status: status},
		})
	}
	return out
}

// jidStrings converts a slice of types.JID into their string representations,
// for use in webhook payloads. Always returns a non-nil (possibly empty)
// slice so the "omitempty" json tag can suppress it cleanly when unused.
func jidStrings(jids []types.JID) []string {
	if len(jids) == 0 {
		return nil
	}
	out := make([]string, len(jids))
	for i, j := range jids {
		out[i] = j.String()
	}
	return out
}

// MapGroupInfo converts a whatsmeow group metadata/membership change event
// into a "group.update" webhook Event. Only the fields that actually changed
// in this update are populated; the backend should re-fetch full group info
// via GET /groups/{jid} for anything not covered here.
func MapGroupInfo(instance string, evt *events.GroupInfo) model.Event {
	d := model.GroupUpdateData{
		JID:     evt.JID.String(),
		Join:    jidStrings(evt.Join),
		Leave:   jidStrings(evt.Leave),
		Promote: jidStrings(evt.Promote),
		Demote:  jidStrings(evt.Demote),
	}
	if evt.Name != nil {
		d.Name = evt.Name.Name
	}
	if evt.Topic != nil {
		d.Topic = evt.Topic.Topic
	}
	return model.Event{Event: "group.update", Instance: instance, Timestamp: evt.Timestamp.Unix(), Data: d}
}

// MapLabelEdit converte a edição de etiqueta do WhatsApp Business num evento
// "label.edit" de webhook.
func MapLabelEdit(instance string, evt *events.LabelEdit) model.Event {
	d := model.LabelEditData{LabelID: evt.LabelID, FromFullSync: evt.FromFullSync}
	if a := evt.Action; a != nil {
		d.Name = a.GetName()
		d.Color = a.GetColor()
		d.Deleted = a.GetDeleted()
	}
	return model.Event{Event: "label.edit", Instance: instance, Timestamp: evt.Timestamp.Unix(), Data: d}
}

// MapChatLabel converte a (des)etiquetagem de um chat num evento "chat.label".
// chatJID chega JÁ resolvido de LID para telefone pelo caller (handleEvent) —
// mesma razão do fillLIDAlts: @lid no webhook não casa contato no backend.
// MapChatArchive converte o (des)arquivamento de um chat num evento
// "chat.archive". chatJID chega já resolvido de LID (ver MapChatLabel).
func MapChatArchive(instance string, chatJID string, evt *events.Archive) model.Event {
	archived := false
	var lastTS int64
	if a := evt.Action; a != nil {
		archived = a.GetArchived()
		if r := a.GetMessageRange(); r != nil {
			lastTS = r.GetLastMessageTimestamp()
		}
	}
	lid := ""
	if evt.JID.Server == types.HiddenUserServer {
		lid = evt.JID.String()
	}
	return model.Event{Event: "chat.archive", Instance: instance, Timestamp: evt.Timestamp.Unix(),
		Data: model.ChatArchiveData{ChatJID: chatJID, Archived: archived, FromFullSync: evt.FromFullSync, ChatLID: lid, LastMessageTS: lastTS}}
}

// MapArchiveSetting converte a configuração "desarquivar ao receber
// mensagem" num evento "chat.archive_setting".
func MapArchiveSetting(instance string, evt *events.UnarchiveChatsSetting) model.Event {
	on := true // padrão do WhatsApp
	if a := evt.Action; a != nil {
		on = a.GetUnarchiveChats()
	}
	return model.Event{Event: "chat.archive_setting", Instance: instance, Timestamp: evt.Timestamp.Unix(),
		Data: model.ArchiveSettingData{UnarchiveOnMessage: on, FromFullSync: evt.FromFullSync}}
}

func MapChatLabel(instance string, chatJID string, evt *events.LabelAssociationChat) model.Event {
	labeled := false
	if a := evt.Action; a != nil {
		labeled = a.GetLabeled()
	}
	return model.Event{Event: "chat.label", Instance: instance, Timestamp: evt.Timestamp.Unix(),
		Data: model.ChatLabelData{ChatJID: chatJID, LabelID: evt.LabelID, Labeled: labeled, FromFullSync: evt.FromFullSync}}
}
