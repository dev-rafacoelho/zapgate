package model

import (
	"errors"
	"time"
)

type Status string

const (
	StatusDisconnected Status = "disconnected"
	StatusConnecting   Status = "connecting"
	StatusQRPending    Status = "qr_pending"
	StatusConnected    Status = "connected"
)

type Instance struct {
	Name        string     `json:"name"`
	WebhookURL  string     `json:"webhookUrl"`
	Status      Status     `json:"status"`
	Phone       string     `json:"phone,omitempty"`
	ConnectedAt *time.Time `json:"connectedAt,omitempty"`
}

type SendResult struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
}

type Event struct {
	Event     string `json:"event"`
	Instance  string `json:"instance"`
	Timestamp int64  `json:"timestamp"`
	Data      any    `json:"data"`
}

type MediaInfo struct {
	MimeType string `json:"mimeType"`
	FileName string `json:"fileName,omitempty"`
	Size     uint64 `json:"size"`
}

type MessageData struct {
	ID         string     `json:"id"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	IsGroup    bool       `json:"isGroup"`
	SenderName string     `json:"senderName,omitempty"`
	Type       string     `json:"type"`
	Text       string     `json:"text,omitempty"`
	Media      *MediaInfo `json:"media,omitempty"`
	QuotedID   string     `json:"quotedId,omitempty"`
	Timestamp  int64      `json:"timestamp"`
}

type StatusData struct {
	ID     string `json:"id"`
	To     string `json:"to"`
	Status string `json:"status"` // delivered | read
}

type ConnectionData struct {
	Status Status `json:"status"`
	Phone  string `json:"phone,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type QRData struct {
	QR  string `json:"qr"`
	PNG string `json:"png"` // base64
}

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

var (
	ErrNotFound        = errors.New("not found")
	ErrAlreadyExists   = errors.New("already exists")
	ErrNotConnected    = errors.New("instance not connected")
	ErrNoQR            = errors.New("no qr pending")
	ErrAudioConversion = errors.New("audio conversion failed")
	ErrBadRequest      = errors.New("bad request")
)
