package model

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestEventJSONShape(t *testing.T) {
	e := Event{Event: "message.received", Instance: "a", Timestamp: 1, Data: MessageData{ID: "x", Type: "text"}}
	b, _ := json.Marshal(e)
	s := string(b)
	for _, want := range []string{`"event":"message.received"`, `"instance":"a"`, `"timestamp":1`, `"id":"x"`, `"type":"text"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
	if strings.Contains(s, `"media"`) {
		t.Fatalf("nil media must be omitted: %s", s)
	}
}

func TestContactJSONShape(t *testing.T) {
	c := Contact{JID: "5511999999999@s.whatsapp.net", FullName: "Jane Doe"}
	b, _ := json.Marshal(c)
	s := string(b)
	for _, want := range []string{`"jid":"5511999999999@s.whatsapp.net"`, `"fullName":"Jane Doe"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
	for _, absent := range []string{`"pushName"`, `"businessName"`} {
		if strings.Contains(s, absent) {
			t.Fatalf("empty %s must be omitted: %s", absent, s)
		}
	}
}

func TestGroupJSONShape(t *testing.T) {
	g := Group{
		JID:  "123456@g.us",
		Name: "Familia",
		Participants: []GroupParticipant{
			{JID: "5511999999999@s.whatsapp.net", IsAdmin: true},
		},
	}
	b, _ := json.Marshal(g)
	s := string(b)
	for _, want := range []string{
		`"jid":"123456@g.us"`, `"name":"Familia"`, `"participants":[{`,
		`"jid":"5511999999999@s.whatsapp.net"`, `"isAdmin":true`, `"isSuperAdmin":false`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
	for _, absent := range []string{`"topic"`, `"owner"`, `"created"`} {
		if strings.Contains(s, absent) {
			t.Fatalf("empty %s must be omitted: %s", absent, s)
		}
	}
}

func TestGroupJSONParticipantsAlwaysArray(t *testing.T) {
	g := Group{JID: "123456@g.us", Participants: []GroupParticipant{}}
	b, _ := json.Marshal(g)
	s := string(b)
	if !strings.Contains(s, `"participants":[]`) {
		t.Fatalf("want participants as empty array, got %s", s)
	}
}

func TestStatusConstantValues(t *testing.T) {
	tests := []struct {
		name string
		got  Status
		want string
	}{
		{"disconnected", StatusDisconnected, "disconnected"},
		{"connecting", StatusConnecting, "connecting"},
		{"qr_pending", StatusQRPending, "qr_pending"},
		{"connected", StatusConnected, "connected"},
	}
	for _, tt := range tests {
		if string(tt.got) != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, tt.got, tt.want)
		}
	}
}

func TestSentinelErrorsAreDistinct(t *testing.T) {
	errs := []error{ErrNotFound, ErrAlreadyExists, ErrNotConnected, ErrNoQR, ErrAudioConversion, ErrBadRequest}
	for i := range errs {
		for j := range errs {
			if i == j {
				continue
			}
			if errors.Is(errs[i], errs[j]) {
				t.Fatalf("errs[%d] (%v) unexpectedly matches errs[%d] (%v)", i, errs[i], j, errs[j])
			}
		}
	}
}
