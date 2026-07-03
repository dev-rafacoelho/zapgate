package model

import (
	"encoding/json"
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
