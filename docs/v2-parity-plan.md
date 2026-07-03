# ZapGate V2 — Paridade com Evolution (plano de implementação)

**Objetivo:** cobrir tudo que o backend do ZapPro chama no Evolution hoje e que o MVP ainda não faz, para poder desligar o Evolution.

**Método:** 5 lotes sequenciais (agrupados por arquivo para evitar conflito entre subagentes), cada um com implementação TDD + review + fix, no padrão do MVP. whatsmeow pinado em v0.0.0-20260630180629 (não mudar). Todas as assinaturas do whatsmeow abaixo foram verificadas com `go doc`.

Convenções mantidas do MVP: header `X-Api-Key`; envelope de erro `{"error":{"code","message"}}`; `ToJID` para normalizar `to`; `connectedClient` guard (ErrNotConnected/ErrNotFound); commits conventional + footer Co-Authored-By.

---

## Lote A — Operações de mensagem (reaction, edit, revoke, contato)

Arquivos: `internal/wa/build.go` (+contato vCard), `internal/wa/manager.go`, `internal/server/server.go`, testes.

Rotas:
- `POST /instances/{name}/messages/reaction` — body `{to, messageId, fromMe, participant?, emoji}`. emoji vazio remove a reação. Usa `client.BuildReaction(chat, sender, id, emoji)` + SendMessage. `chat=ToJID(to)`; `sender` = próprio JID se fromMe, senão `participant` (grupos) ou o próprio chat (1:1).
- `POST /instances/{name}/messages/{messageId}/revoke` — body `{to, fromMe, participant?}`. `client.BuildRevoke(chat, sender, id)` + SendMessage. Apagar para todos.
- `PATCH /instances/{name}/messages/{messageId}` — body `{to, text}`. `client.BuildEdit(chat, id, BuildText(text,""))` + SendMessage.
- `POST /instances/{name}/messages/contact` — body `{to, contactName, contactPhone}`. Monta `waE2E.ContactMessage{DisplayName, Vcard}` (vCard 3.0 com FN + TEL) + SendMessage.

Manager: `SendReaction(ctx, name, to, messageId string, fromMe bool, participant, emoji string)`, `RevokeMessage(ctx, name, to, messageId string, fromMe bool, participant string)`, `EditMessage(ctx, name, to, messageId, text string)`, `SendContact(ctx, name, to, contactName, contactPhone string)`. Todos retornam `model.SendResult`.

---

## Lote B — Presença e marcar como lida

Arquivos: `internal/wa/manager.go`, `internal/server/server.go`, testes.

Rotas:
- `POST /instances/{name}/presence` — body `{to, state}`. state ∈ `composing|recording|paused` → `client.SendChatPresence(jid, state, media)`; `available|unavailable` → `client.SendPresence(state)` (presença global, ignora `to`). Validar state; 422 se inválido.
- `POST /instances/{name}/messages/read` — body `{to, messageIds:[], participant?}`. `client.MarkRead(ids, time.Now(), chat, sender)`. 200 `{"status":"read"}`.

Manager: `SendPresence(ctx, name, to, state string)`, `MarkRead(ctx, name, to string, messageIds []string, participant string)`.

Nota: verificar tipos `types.ChatPresence` (ChatPresenceComposing/Paused) e `types.ChatPresenceMedia` (Text/Audio) e `types.Presence` (Available/Unavailable) com go doc.

---

## Lote C — Consultas (foto de perfil, contatos, checar número)

Arquivos: `internal/model/model.go` (DTOs de resposta), `internal/wa/manager.go`, `internal/server/server.go`, testes.

Rotas:
- `GET /instances/{name}/contacts/{jid}/picture` — `client.GetProfilePictureInfo(jid, nil)` → `{url, id}`. 404 se sem foto.
- `GET /instances/{name}/contacts` — `client.Store.Contacts.GetAllContacts(ctx)` → `[{jid, fullName, pushName, businessName}]`.
- `GET /instances/{name}/check/{number}` — `client.IsOnWhatsApp([number])` → `{query, exists, jid}`. **Resolve o problema do número BR** — o backend pode chamar isso antes de enviar, ou usar o `jid` retornado. Documentar no README como a forma correta de lidar com números BR.

Manager: `ProfilePicture(ctx, name, jid string) (url, id string, err error)`, `Contacts(ctx, name string) ([]model.Contact, error)`, `CheckNumber(ctx, name, number string) (model.NumberCheck, error)`.

Model novos: `Contact{JID, FullName, PushName, BusinessName}`, `NumberCheck{Query, Exists bool, JID string}`, `ProfilePic` inline.

---

## Lote D — Grupos

Arquivos: `internal/model/model.go` (DTOs de grupo), `internal/wa/manager.go`, `internal/server/server.go`, testes.

Rotas:
- `GET /instances/{name}/groups` — `client.GetJoinedGroups(ctx)` → lista de grupos com participantes.
- `GET /instances/{name}/groups/{jid}` — `client.GetGroupInfo(jid)` → info de um grupo com participantes.

Model: `Group{JID, Name, Topic, Owner, Participants:[]GroupParticipant, Created}`, `GroupParticipant{JID, IsAdmin, IsSuperAdmin}`. Mapear de `types.GroupInfo`/`types.GroupParticipant` (verificar campos com go doc).

Manager: `Groups(ctx, name string) ([]model.Group, error)`, `GroupInfo(ctx, name, jid string) (model.Group, error)`.

---

## Lote E — Webhooks de entrada (reação, edição, exclusão, grupo, presença)

Arquivos: `internal/wa/events.go`, `internal/wa/manager.go` (handleEvent), `internal/model/model.go`, testes.

O whatsmeow entrega no mesmo `events.Message`:
- `msg.ReactionMessage` → evento `message.reaction` `{id: reação-target, from, emoji, senderName}`.
- `msg.ProtocolMessage` com `Type == REVOKE` → evento `message.deleted` `{id: msg apagada, from}`.
- `msg.EditedMessage` (ou ProtocolMessage MESSAGE_EDIT) → evento `message.edited` `{id, from, text}`. Verificar como a versão pinada expõe edição (`ProtocolMessage.EditedMessage`).

Eventos separados do whatsmeow:
- `events.GroupInfo` → `group.update` `{jid, ...campos alterados}`.
- `events.Presence` / `events.ChatPresence` → `presence.update` `{from, state}` (opcional; incluir se simples).

Em `MapMessage`, tratar esses subtipos ANTES do switch de mídia (senão caem em "other"). Adicionar novos nomes de evento ao contrato. Atualizar README §webhooks.

---

## Ordem e verificação

Cada lote: subagente implementa TDD → `go vet`/`go test ./... -count=1` (TEST_DATABASE_URL num banco separado, ex. `zapgate_test`, para NÃO apagar instâncias vivas) → review por subagente → fix → próximo lote.

Ao final: review da branch V2 inteira + atualizar README com todas as rotas novas + rodar E2E das principais (reação, grupo, presença) contra número real.
