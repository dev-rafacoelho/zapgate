package model

import (
	"errors"
	"time"
)

// Status is the connection lifecycle state of a WhatsApp instance.
type Status string

const (
	// StatusDisconnected means the instance has no active connection and no
	// reconnect attempt in progress.
	StatusDisconnected Status = "disconnected"
	// StatusConnecting means a connect or reconnect attempt is in progress.
	StatusConnecting Status = "connecting"
	// StatusQRPending means the instance is waiting for a QR code to be scanned.
	StatusQRPending Status = "qr_pending"
	// StatusConnected means the instance has an active, authenticated session.
	StatusConnected Status = "connected"
)

// Instance is the public representation of a WhatsApp session returned by the HTTP API.
type Instance struct {
	Name        string     `json:"name"`
	WebhookURL  string     `json:"webhookUrl"`
	Status      Status     `json:"status"`
	Phone       string     `json:"phone,omitempty"`
	ConnectedAt *time.Time `json:"connectedAt,omitempty"`
}

// SendResult is returned after a message has been accepted for sending.
type SendResult struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
}

// Event is the envelope delivered to an instance's webhook URL for every notable occurrence.
type Event struct {
	Event     string `json:"event"`
	Instance  string `json:"instance"`
	Timestamp int64  `json:"timestamp"`
	Data      any    `json:"data"`
}

// MediaInfo describes the media attachment carried by a MessageData event.
type MediaInfo struct {
	MimeType string `json:"mimeType"`
	FileName string `json:"fileName,omitempty"`
	Size     uint64 `json:"size"`
}

// MessageData is the event payload for an incoming or outgoing WhatsApp message.
type MessageData struct {
	ID         string        `json:"id"`
	From       string        `json:"from"`
	To         string        `json:"to"`
	IsGroup    bool          `json:"isGroup"`
	SenderName string        `json:"senderName,omitempty"`
	Type       string        `json:"type"`
	Text       string        `json:"text,omitempty"`
	Media      *MediaInfo    `json:"media,omitempty"`
	QuotedID   string        `json:"quotedId,omitempty"`
	Forwarded  bool          `json:"forwarded,omitempty"`
	Contact    *ContactCard  `json:"contact,omitempty"`
	Location   *LocationInfo `json:"location,omitempty"`
	Referral   *ReferralInfo `json:"referral,omitempty"`
	Timestamp  int64         `json:"timestamp"`
	// FromHistory marks a message recovered from the phone's history sync
	// after re-pairing (sent/received while the device was logged out), as
	// opposed to a real-time event. Same shape and ordering guarantees.
	FromHistory bool `json:"fromHistory,omitempty"`
}

// ReferralInfo carries the click-to-WhatsApp ad context attached to the first
// message a customer sends after tapping an ad (ContextInfo.ExternalAdReply).
// Consumers use it to route the conversation by campaign.
type ReferralInfo struct {
	Title      string `json:"title,omitempty"`
	Body       string `json:"body,omitempty"`
	SourceURL  string `json:"sourceUrl,omitempty"`
	SourceID   string `json:"sourceId,omitempty"`
	SourceType string `json:"sourceType,omitempty"`
}

// ContactCard is the parsed payload of a received contact (vCard) message.
// Phone holds only digits, extracted from the vCard's waid= parameter or,
// failing that, its first TEL line.
type ContactCard struct {
	DisplayName string `json:"displayName,omitempty"`
	Phone       string `json:"phone,omitempty"`
}

// LocationInfo is the payload of a received location message.
type LocationInfo struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Name      string  `json:"name,omitempty"`
	Address   string  `json:"address,omitempty"`
}

// ReactionData is the event payload for a reaction added to (or removed from)
// a message. Emoji is empty when the reaction was removed.
type ReactionData struct {
	ID         string `json:"id"`
	From       string `json:"from"`
	SenderName string `json:"senderName,omitempty"`
	Emoji      string `json:"emoji"`
	FromMe     bool   `json:"fromMe"`
}

// DeletedData is the event payload for a message deleted for everyone
// (WhatsApp's "revoke" protocol message).
type DeletedData struct {
	ID   string `json:"id"`
	From string `json:"from"`
}

// EditedData is the event payload for a message edited after being sent.
type EditedData struct {
	ID   string `json:"id"`
	From string `json:"from"`
	Text string `json:"text"`
}

// StatusData is the event payload for a message delivery or read receipt update.
type StatusData struct {
	ID     string `json:"id"`
	To     string `json:"to"`
	Status string `json:"status"` // delivered | read
}

// ConnectionData is the event payload for a connection state change.
type ConnectionData struct {
	Status Status `json:"status"`
	Phone  string `json:"phone,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// QRData carries the pairing QR code as raw text plus a base64-encoded PNG rendering.
type QRData struct {
	QR  string `json:"qr"`
	PNG string `json:"png"` // base64
}

// MediaKeys holds the decryption material needed to download a received message's media later.
type MediaKeys struct {
	MessageID     string
	Instance      string
	DirectPath    string
	MediaKey      []byte
	FileEncSHA256 []byte
	FileSHA256    []byte
	FileLength    uint64
	MediaType     string // image|video|audio|document|sticker
	MimeType      string
	FileName      string
}

// Contact is a single entry from a WhatsApp account's cached contact list.
type Contact struct {
	JID          string `json:"jid"`
	FullName     string `json:"fullName,omitempty"`
	PushName     string `json:"pushName,omitempty"`
	BusinessName string `json:"businessName,omitempty"`
}

// NumberCheck is the result of checking whether a phone number is registered
// on WhatsApp. JID is only populated when Exists is true.
type NumberCheck struct {
	Query  string `json:"query"`
	Exists bool   `json:"exists"`
	JID    string `json:"jid,omitempty"`
}

// ProfilePicture describes the current profile picture of a WhatsApp user or group.
type ProfilePicture struct {
	URL string `json:"url"`
	ID  string `json:"id,omitempty"`
}

// GroupParticipant is a single member of a WhatsApp group chat.
type GroupParticipant struct {
	JID          string `json:"jid"`
	IsAdmin      bool   `json:"isAdmin"`
	IsSuperAdmin bool   `json:"isSuperAdmin"`
}

// GroupUpdateData is the event payload for a change in a group's metadata or
// membership. Fields other than JID are only populated when that particular
// aspect changed in this update; the backend should re-fetch full group info
// via GET /groups/{jid} for anything not covered here.
type GroupUpdateData struct {
	JID     string   `json:"jid"`
	Name    string   `json:"name,omitempty"`
	Topic   string   `json:"topic,omitempty"`
	Join    []string `json:"join,omitempty"`
	Leave   []string `json:"leave,omitempty"`
	Promote []string `json:"promote,omitempty"`
	Demote  []string `json:"demote,omitempty"`
}

// LabelEditData é o payload de "label.edit" — etiqueta do WhatsApp Business
// criada/renomeada/recolorida/apagada no celular. É a ÚNICA fonte do nome e
// da cor; as associações (chat.label) referenciam a etiqueta só pelo id.
type LabelEditData struct {
	LabelID      string `json:"labelId"`
	Name         string `json:"name,omitempty"`
	Color        int32  `json:"color"`
	Deleted      bool   `json:"deleted,omitempty"`
	FromFullSync bool   `json:"fromFullSync,omitempty"`
}

// ChatLabelData é o payload de "chat.label" — um chat ganhou/perdeu etiqueta.
type ChatLabelData struct {
	ChatJID      string `json:"chatJid"`
	LabelID      string `json:"labelId"`
	Labeled      bool   `json:"labeled"`
	FromFullSync bool   `json:"fromFullSync,omitempty"`
}

// ChatArchiveData é o payload do evento "chat.archive": o dono arquivou ou
// desarquivou o chat no WhatsApp (app state). FromFullSync marca o sync
// inicial, que reemite o estado de TODOS os chats.
type ChatArchiveData struct {
	ChatJID      string `json:"chatJid"`
	Archived     bool   `json:"archived"`
	FromFullSync bool   `json:"fromFullSync,omitempty"`
	// ChatLID é o JID @lid original quando o chat veio indexado por LID no
	// app state (diagnóstico: se ChatJID ainda estiver @lid, o mapa LID→PN
	// não tinha o par).
	ChatLID string `json:"chatLid,omitempty"`
	// LastMessageTS (unix s) é o MessageRange do arquivamento: o WhatsApp
	// arquiva "até esta mensagem". Com "desarquivar ao receber mensagem"
	// ligado, mensagem do contato posterior a isto = chat exibido fora das
	// arquivadas, embora o app state continue dizendo archived=true.
	LastMessageTS int64 `json:"lastMessageTs,omitempty"`
}

// ArchiveSettingData é o payload do evento "chat.archive_setting": a opção
// "desarquivar quando receber mensagem" do WhatsApp do dono (app state
// setting_unarchiveChats). O aparelho aplica essa regra localmente e NÃO
// emite Archive(false) ao desarquivar por mensagem nova — quem quer
// acompanhar precisa da configuração e aplicar a mesma regra.
type ArchiveSettingData struct {
	UnarchiveOnMessage bool `json:"unarchiveOnMessage"`
	FromFullSync       bool `json:"fromFullSync,omitempty"`
}

// Group describes a WhatsApp group chat: its identity, metadata, and current
// member list. Participants is always a non-nil array, even when empty.
type Group struct {
	JID          string             `json:"jid"`
	Name         string             `json:"name,omitempty"`
	Topic        string             `json:"topic,omitempty"`
	Owner        string             `json:"owner,omitempty"`
	Created      int64              `json:"created,omitempty"` // unix seconds
	Participants []GroupParticipant `json:"participants"`
}

var (
	// ErrNotFound indicates the requested instance or resource does not exist.
	ErrNotFound = errors.New("not found")
	// ErrAlreadyExists indicates an instance with the given name already exists.
	ErrAlreadyExists = errors.New("already exists")
	// ErrNotConnected indicates the instance has no active WhatsApp connection.
	ErrNotConnected = errors.New("instance not connected")
	// ErrNoQR indicates no QR code is currently pending for the instance.
	ErrNoQR = errors.New("no qr pending")
	// ErrAudioConversion indicates the audio payload could not be converted to ogg/opus.
	ErrAudioConversion = errors.New("audio conversion failed")
	// ErrBadRequest indicates the caller-supplied input was invalid.
	ErrBadRequest = errors.New("bad request")
)
