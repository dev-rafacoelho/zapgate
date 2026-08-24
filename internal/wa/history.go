package wa

// Recuperacao do periodo deslogado.
//
// Quando o aparelho vinculado e removido (pelo celular ou por Logout na
// API), o WhatsApp descarta a identidade e a fila daquele aparelho: nada do
// que aconteceu ate o proximo pareamento chega por evento em tempo real.
// O que chega, logo depois de ler o QR, e o history sync — as conversas
// recentes com as mensagens dos dois lados. Este arquivo filtra dele apenas
// o que pertence ao intervalo deslogado, para o consumidor (Birdly) saber
// quem respondeu e quem foi atendido pelo celular nesse meio-tempo.

import (
	"sort"
	"time"

	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// historyMaxMessages limita o que reemitimos de um sync (a fila do webhook
// por instancia tem 1024 vagas; um estouro descartaria eventos em tempo
// real). Quando passa, ficam as MAIS RECENTES — sao as que descrevem o
// estado atual de cada conversa.
const historyMaxMessages = 500

// historyMargin: o instante do logout e registrado quando o ZapGate percebe
// (pode ser depois do fato, ex.: gateway estava fora). Dois minutos de folga
// para nao perder a mensagem que chegou no mesmo segundo.
const historyMargin = 2 * time.Minute

// webMessageParser e a assinatura de whatsmeow.Client.ParseWebMessage;
// injetada para o filtro ser testavel sem cliente.
type webMessageParser func(chat types.JID, web *waWeb.WebMessageInfo) (*events.Message, error)

// historyMessagesSince devolve, em ordem cronologica, as mensagens do sync
// com timestamp posterior a `since` (menos a folga), fora status@broadcast.
// `skipped` conta as que ficaram de fora pelo teto.
func historyMessagesSince(data *waHistorySync.HistorySync, since time.Time, parse webMessageParser) (msgs []*events.Message, skipped int) {
	if data == nil || parse == nil {
		return nil, 0
	}
	cut := since.Add(-historyMargin)
	for _, conv := range data.GetConversations() {
		chat, err := types.ParseJID(conv.GetID())
		if err != nil || chat.Server == types.BroadcastServer {
			continue
		}
		for _, hm := range conv.GetMessages() {
			web := hm.GetMessage()
			if web == nil {
				continue
			}
			ts := time.Unix(int64(web.GetMessageTimestamp()), 0)
			if !ts.After(cut) {
				continue
			}
			evt, err := parse(chat, web)
			if err != nil || evt == nil {
				continue
			}
			msgs = append(msgs, evt)
		}
	}
	sort.SliceStable(msgs, func(i, j int) bool {
		return msgs[i].Info.Timestamp.Before(msgs[j].Info.Timestamp)
	})
	if len(msgs) > historyMaxMessages {
		skipped = len(msgs) - historyMaxMessages
		msgs = msgs[skipped:]
	}
	return msgs, skipped
}
