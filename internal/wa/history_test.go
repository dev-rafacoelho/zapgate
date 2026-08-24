package wa

import (
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func histConv(id string, tss ...int64) *waHistorySync.Conversation {
	c := &waHistorySync.Conversation{ID: proto.String(id)}
	for i, ts := range tss {
		c.Messages = append(c.Messages, &waHistorySync.HistorySyncMsg{
			Message: &waWeb.WebMessageInfo{
				MessageTimestamp: proto.Uint64(uint64(ts)),
				Key:              &waCommon.MessageKey{ID: proto.String(id + "-" + string(rune('a'+i)))},
			},
		})
	}
	return c
}

func fakeParse(chat types.JID, web *waWeb.WebMessageInfo) (*events.Message, error) {
	if web.GetKey().GetID() == "boom" {
		return nil, errors.New("parse failed")
	}
	evt := &events.Message{}
	evt.Info.ID = web.GetKey().GetID()
	evt.Info.Chat = chat
	evt.Info.Timestamp = time.Unix(int64(web.GetMessageTimestamp()), 0)
	return evt, nil
}

func TestHistoryMessagesSinceFiltraOrdenaEIgnoraStatus(t *testing.T) {
	since := time.Unix(1_000_000, 0)
	old := since.Add(-time.Hour).Unix()
	inMargin := since.Add(-time.Minute).Unix() // dentro da folga: entra
	after1 := since.Add(10 * time.Minute).Unix()
	after2 := since.Add(5 * time.Minute).Unix()
	data := &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
		histConv("5511@s.whatsapp.net", old, after1),
		histConv("5522@s.whatsapp.net", after2, inMargin),
		histConv("status@broadcast", after1),
	}}
	msgs, skipped := historyMessagesSince(data, since, fakeParse)
	if skipped != 0 {
		t.Fatalf("skipped = %d", skipped)
	}
	var got []int64
	for _, m := range msgs {
		got = append(got, m.Info.Timestamp.Unix())
	}
	want := []int64{inMargin, after2, after1}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ordem errada: got %v want %v", got, want)
		}
	}
}

func TestHistoryMessagesSinceTetoFicaComAsMaisRecentes(t *testing.T) {
	since := time.Unix(1_000_000, 0)
	var tss []int64
	for i := 0; i < historyMaxMessages+7; i++ {
		tss = append(tss, since.Add(time.Duration(i+1)*time.Second).Unix())
	}
	data := &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{histConv("5511@s.whatsapp.net", tss...)}}
	msgs, skipped := historyMessagesSince(data, since, fakeParse)
	if skipped != 7 || len(msgs) != historyMaxMessages {
		t.Fatalf("len=%d skipped=%d", len(msgs), skipped)
	}
	if msgs[len(msgs)-1].Info.Timestamp.Unix() != tss[len(tss)-1] {
		t.Fatal("deveria manter as mais recentes")
	}
}

func TestHistoryMessagesSinceParseComErroEIgnorado(t *testing.T) {
	since := time.Unix(1_000_000, 0)
	c := histConv("5511@s.whatsapp.net", since.Add(time.Minute).Unix())
	c.Messages[0].Message.Key.ID = proto.String("boom")
	data := &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{c}}
	msgs, _ := historyMessagesSince(data, since, fakeParse)
	if len(msgs) != 0 {
		t.Fatalf("esperava 0, veio %d", len(msgs))
	}
	if m, _ := historyMessagesSince(nil, since, fakeParse); m != nil {
		t.Fatal("nil data deveria devolver nil")
	}
}
