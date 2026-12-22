# ZapGate

ZapGate é um gateway WhatsApp mínimo e rápido, escrito em Go com a biblioteca [whatsmeow](https://github.com/tulir/whatsmeow), criado para substituir o Evolution API como ponte de WhatsApp do ZapPro BR. Ele expõe uma API REST própria (instâncias, envio de texto/mídia/áudio, recebimento via webhook) com estado de sessão persistido no PostgreSQL, processo único e caminho de envio que não depende do banco nem de cache externo — o objetivo nº 1 é latência de resposta consistente. Não é uma reimplementação do protocolo do WhatsApp (usa whatsmeow) nem busca paridade total com o Evolution na v1: cobre apenas o que o ZapPro consome hoje.

## Aviso importante: protocolo não-oficial / risco de banimento

O WhatsApp não oferece uma API pública gratuita para automação de contas pessoais/business comuns. O ZapGate, assim como o Evolution API/WAHA que ele substitui, usa a biblioteca não-oficial `whatsmeow`, que se conecta ao WhatsApp Web/Multi-Device emulando um cliente legítimo. Isso **não elimina o risco de banimento** da conta conectada — o risco é o mesmo que já existe hoje com o Evolution. Mitigações (delays entre disparos, evitar spam, não automatizar em excesso) continuam sendo responsabilidade do backend ZapPro, não do gateway. Use apenas números de teste/dedicados para desenvolvimento e siga as práticas de anti-ban já adotadas em produção.

## Variáveis de ambiente

| Variável | Obrigatória | Default | Descrição |
|---|---|---|---|
| `DATABASE_URL` | sim | — | DSN do PostgreSQL (ex: `postgres://user:pass@host:5432/zapgate?sslmode=disable`). Usado para sessões whatsmeow, registro de instâncias e chaves de mídia. Se a conexão falhar no boot, o processo aborta (fail-fast). |
| `API_KEY` | sim | — | Chave estática exigida no header `X-Api-Key` em todas as rotas exceto `/health`. Também enviada nos POSTs de webhook para o backend validar a origem. |
| `PORT` | não | `8080` | Porta HTTP do servidor. |
| `LOG_LEVEL` | não | `info` | Nível de log (`info` ou `debug`). Logs estruturados em JSON no stdout. |
| `DEVICE_NAME` | não | `Birdly` | Nome exibido em Aparelhos conectados do WhatsApp; só vale para novos pareamentos. |

Veja `.env.example` para um modelo local.

## Rotas da API

Todas as rotas (exceto `/health`) exigem o header `X-Api-Key: <API_KEY>`. Erros seguem o envelope `{"error": {"code": "...", "message": "..."}}` com status HTTP coerente (400/401/404/409/422/502).

### `GET /health`
Sem autenticação. Status do processo e contagem de instâncias.

```bash
curl -s http://localhost:8080/health
# {"status":"ok","instances":{"connected":1,"total":2}}
```

### `POST /instances`
Cria o registro da instância e inicia a sessão. 409 se o nome já existir.

```bash
curl -s -X POST http://localhost:8080/instances \
  -H "X-Api-Key: $API_KEY" -H "Content-Type: application/json" \
  -d '{"name":"cliente-abc","webhookUrl":"https://backend.zapprobr.com/hooks/zapgate"}'
```

### `GET /instances`
Lista todas as instâncias com status.

```bash
curl -s http://localhost:8080/instances -H "X-Api-Key: $API_KEY"
```

### `GET /instances/{name}`
Detalhe de uma instância: `{name, status, phone?, connectedAt?}` (`status` ∈ `disconnected | connecting | qr_pending | connected`).

```bash
curl -s http://localhost:8080/instances/cliente-abc -H "X-Api-Key: $API_KEY"
```

### `GET /instances/{name}/qr`
QR code pendente para escanear. 404 se não houver QR pendente no momento.

```bash
curl -s http://localhost:8080/instances/cliente-abc/qr -H "X-Api-Key: $API_KEY"
# {"qr":"2@abcd...","png":"iVBORw0KGgo..."}
```

### `POST /instances/{name}/logout`
Desloga a sessão mantendo o registro (permite reconectar com novo QR).

```bash
curl -s -X POST http://localhost:8080/instances/cliente-abc/logout -H "X-Api-Key: $API_KEY"
```

### `DELETE /instances/{name}`
Desloga e apaga sessão, registro e chaves de mídia associadas.

```bash
curl -s -X DELETE http://localhost:8080/instances/cliente-abc -H "X-Api-Key: $API_KEY"
```

### `PATCH /instances/{name}/webhook`
Atualiza a URL de webhook da instância.

```bash
curl -s -X PATCH http://localhost:8080/instances/cliente-abc/webhook \
  -H "X-Api-Key: $API_KEY" -H "Content-Type: application/json" \
  -d '{"webhookUrl":"https://backend.zapprobr.com/hooks/zapgate-v2"}'
```

### `POST /instances/{name}/connect`
Reinicia o fluxo de conexão de uma instância desconectada, gerando um QR novo se não houver dispositivo salvo. 422 se a instância já estiver `connecting`, `qr_pending` ou `connected`.

```bash
curl -s -X POST http://localhost:8080/instances/cliente-abc/connect -H "X-Api-Key: $API_KEY"
# {"status":"connecting"}
```

### `POST /instances/{name}/messages/text`
Envia texto. `to` aceita número E.164 (`5511999999999`) ou JID completo. Retorna `{id, timestamp}`.

```bash
curl -s -X POST http://localhost:8080/instances/cliente-abc/messages/text \
  -H "X-Api-Key: $API_KEY" -H "Content-Type: application/json" \
  -d '{"to":"5511999999999","text":"Olá!","quotedId":""}'
```

### `POST /instances/{name}/messages/media`
Envia imagem/vídeo/documento. Exatamente um entre `base64` e `url`.

```bash
curl -s -X POST http://localhost:8080/instances/cliente-abc/messages/media \
  -H "X-Api-Key: $API_KEY" -H "Content-Type: application/json" \
  -d '{"to":"5511999999999","mediaType":"image","base64":"<base64 do arquivo>","caption":"Foto"}'
```

### `POST /instances/{name}/messages/audio`
Converte o áudio (via ffmpeg embutido) para ogg/opus e envia como PTT (mensagem de voz). Exatamente um entre `base64` e `url`.

```bash
curl -s -X POST http://localhost:8080/instances/cliente-abc/messages/audio \
  -H "X-Api-Key: $API_KEY" -H "Content-Type: application/json" \
  -d '{"to":"5511999999999","url":"https://exemplo.com/audio.mp3"}'
```

### `POST /instances/{name}/messages/sticker`
Envia uma figurinha (sticker). Exatamente um entre `base64` e `url`. O arquivo deve ser um **WebP pronto** (512x512, fundo transparente) — o gateway não converte, apenas faz upload e envia como `StickerMessage`. A conversão de imagem/vídeo para WebP fica a cargo do backend ZapPro.

```bash
curl -s -X POST http://localhost:8080/instances/cliente-abc/messages/sticker \
  -H "X-Api-Key: $API_KEY" -H "Content-Type: application/json" \
  -d '{"to":"5511999999999","base64":"<base64 do webp 512x512>"}'
```

### `GET /instances/{name}/messages/{messageId}/media`
Bytes da mídia recebida, com `Content-Type` e `Content-Disposition` corretos. 404 se expirado/desconhecido (chaves de mídia expiram em 30 dias).

```bash
curl -s http://localhost:8080/instances/cliente-abc/messages/ABCD1234/media \
  -H "X-Api-Key: $API_KEY" -o media-baixada.bin
```

### `GET /instances/{name}/contacts/{jid}/picture`
Retorna a URL da foto de perfil (usuário ou grupo). 404 (`not_found`) se não houver foto configurada.

```bash
curl -s http://localhost:8080/instances/cliente-abc/contacts/5511999999999@s.whatsapp.net/picture \
  -H "X-Api-Key: $API_KEY"
# {"url":"https://pps.whatsapp.net/...","id":"1234567890"}
```

### `GET /instances/{name}/contacts`
Lista os contatos conhecidos localmente pela sessão (populados por sincronização de histórico/app state — não é um "puxar agenda" ativo). Retorna sempre um array, mesmo vazio.

```bash
curl -s http://localhost:8080/instances/cliente-abc/contacts -H "X-Api-Key: $API_KEY"
# [{"jid":"5511999999999@s.whatsapp.net","fullName":"Jane Doe","pushName":"Jane"}]
```

### `GET /instances/{name}/check/{number}`
Verifica se um número está registrado no WhatsApp e retorna o JID canônico a ser usado no envio.

**Use esta rota antes de enviar para números brasileiros**: o 9º dígito móvel (o `9` extra depois do DDD) é uma fonte recorrente de erro — o mesmo número pode existir com ou sem esse dígito dependendo de como foi cadastrado na base do cliente. Em vez de adivinhar, resolva o JID correto chamando `check/{number}` primeiro e use o `jid` retornado como `to` nas rotas de envio.

**O número deve incluir o código do país** (`55` para o Brasil) — sem ele, o resultado é incorreto silenciosamente. Ex.: `5566997249228` (com `55`) funciona e retorna o `jid` correto (com ou sem o 9º dígito); já `66997249228` **sem** o `55` é interpretado como um número da Tailândia (código `+66`) e falha. Sempre prefixe `55` para números BR antes de chamar `check/{number}` e envie usando o `jid` retornado.

```bash
curl -s http://localhost:8080/instances/cliente-abc/check/5566997249228 -H "X-Api-Key: $API_KEY"
# {"query":"5566997249228","exists":true,"jid":"5566997249228@s.whatsapp.net"}
```

Se `exists` for `false`, `jid` vem vazio — não tente enviar para esse número.

### `GET /instances/{name}/groups`
Lista os grupos dos quais a conta da instância participa atualmente. Retorna sempre um array, mesmo vazio.

```bash
curl -s http://localhost:8080/instances/cliente-abc/groups -H "X-Api-Key: $API_KEY"
# [{"jid":"123456789@g.us","name":"Família","participants":[{"jid":"5511999999999@s.whatsapp.net","isAdmin":true,"isSuperAdmin":false}]}]
```

### `GET /instances/{name}/groups/{jid}`
Retorna metadados e a lista de participantes de um grupo específico. 404 (`not_found`) se o grupo não existir ou a conta não fizer mais parte dele.

```bash
curl -s http://localhost:8080/instances/cliente-abc/groups/123456789@g.us -H "X-Api-Key: $API_KEY"
# {"jid":"123456789@g.us","name":"Família","topic":"Grupo da família","owner":"5511999999999@s.whatsapp.net","created":1751545200,"participants":[{"jid":"5511999999999@s.whatsapp.net","isAdmin":true,"isSuperAdmin":false}]}
```

## Ligações (experimental)

Desligadas por padrão. Usam o [`meowcaller`](third_party/meowcaller/UPSTREAM.md), um projeto de pesquisa sem vínculo com a Meta; teste apenas com números dedicados. A conversa é gravada e transcrita: avise a outra pessoa antes.

| Variável | Default | Descrição |
|---|---|---|
| `CALLS_ENABLED` | `false` | `true` habilita as rotas de ligação. |
| `TRANSCRIPTION_URL` | vazio | Base de uma API compatível com a da OpenAI (ex: `https://api.openai.com/v1`). Vazio = sem transcrição. O áudio é enviado para esse serviço. |
| `TRANSCRIPTION_API_KEY` | vazio | Chave do serviço. |
| `TRANSCRIPTION_MODEL` | `whisper-1` | Precisa aceitar `response_format=verbose_json` para os horários de cada fala. |
| `TRANSCRIPTION_LANGUAGE` | `pt` | Idioma da conversa. |
| `CALL_RECORDINGS_DIR` | pasta temporária | Onde o áudio é gravado. No container, sem volume, o áudio se perde num redeploy. |
| `CALLS_MAX_PER_INSTANCE` | `1` | Ligações simultâneas por instância. Acima de 1 é experimental. |
| `CALL_KEEP_AUDIO` | `false` | Por padrão o áudio é apagado depois que a transcrição é salva. |

| Rota | Descrição |
|---|---|
| `POST /instances/{name}/calls` `{"to":"5511999999999"}` | Liga. Retorna `{id, state, ...}`. Acima do limite por instância: 409 `call_busy`. |
| `POST /instances/{name}/calls/{id}/answer` \| `reject` \| `hangup` | Atende, recusa ou desliga. |
| `GET /instances/{name}/calls/{id}` | Estado da ligação e a transcrição (`[{speaker: agent\|contact, start, end, text}]`). |
| `GET /instances/{name}/calls/{id}/audio` | WebSocket com o áudio ao vivo nos dois sentidos: mensagens binárias PCM s16le, mono, 16 kHz. Envie no ritmo real (ex: 60 ms = 1920 bytes); há no máximo 1 s de folga. Exige `X-Api-Key`, portanto o navegador deve passar pelo seu backend. |

Webhooks: `call.incoming`, `call.answered`, `call.ended`, `call.transcript`.

### Testar uma ligação na sua máquina

Precisa só de Go e Postgres instalados (sem Docker). Rode `./scripts/testar-ligacao.sh`, abra <http://127.0.0.1:8090>, gere o QR code, leia com um número de teste e ligue. Para transcrever, coloque `TRANSCRIPTION_URL` e `TRANSCRIPTION_API_KEY` no `.env`.

## Webhooks (gateway → backend ZapPro)

O gateway faz `POST` na `webhookUrl` cadastrada da instância, com o header `X-Api-Key` (para o backend validar a origem) e um envelope único:

```json
{
  "event": "message.received",
  "instance": "cliente-abc",
  "timestamp": 1751545200,
  "data": { }
}
```

Mídia **não** vai inline no webhook — o backend baixa via `GET .../messages/{messageId}/media` quando precisar.

### Eventos v1

| Evento | `data` |
|---|---|
| `message.received` | `{id, from, to, isGroup, senderName, type: text\|image\|video\|audio\|document\|sticker\|contact\|location\|other, text?, media?: {mimeType, fileName, size}, quotedId?, forwarded?, contact?: {displayName, phone}, location?: {latitude, longitude, name, address}, timestamp}` — `forwarded` vem `true` quando a mensagem foi encaminhada; `contact` traz o cartão de contato recebido (telefone só dígitos, extraído do `waid=` ou da linha `TEL` do vCard); `location` traz a localização compartilhada. |
| `message.sent` | mesmo formato de `message.received` (mensagens enviadas por outro dispositivo do mesmo número — fromMe) |
| `message.status` | `{id, to, status: delivered\|read}` |
| `connection.update` | `{status, phone?, reason?}` |
| `qr.updated` | `{qr, png}` |

### Eventos v2

| Evento | `data` |
|---|---|
| `message.reaction` | `{id, from, senderName?, emoji, fromMe}` — `id` é o id da mensagem reagida; `emoji` vazio significa que a reação foi removida. |
| `message.deleted` | `{id, from}` — mensagem apagada para todos ("apagar para todos" no WhatsApp). |
| `message.edited` | `{id, from, text}` — `text` é o novo conteúdo da mensagem após a edição. |
| `group.update` | `{jid, name?, topic?, join?, leave?, promote?, demote?}` — metadados ou participantes de um grupo mudaram; só os campos efetivamente alterados nesta atualização vêm preenchidos (`join`/`leave`/`promote`/`demote` são arrays de JIDs). Para o estado completo do grupo, o backend deve buscar `GET /instances/{name}/groups/{jid}`. |

## Retry de webhook

O dispatcher entrega cada evento em ordem por instância (instâncias não bloqueiam umas às outras) e tenta a entrega até **3 vezes**: uma tentativa imediata e, se falhar (erro de rede ou status HTTP fora de 2xx), mais duas tentativas com espera de **1s** antes da segunda e **5s** antes da terceira. Após a terceira falha, o evento é descartado e um log de erro é emitido — não há persistência em disco da fila, então eventos não entregues se perdem em um restart do container (limitação aceita para o MVP; mitigada pelo *graceful shutdown*, que drena as filas por até 10s antes de encerrar o processo).

## Checklist de release (E2E manual)

O protocolo do WhatsApp não pode ser testado em CI (exige conta real). Antes de qualquer release, rode manualmente com um número de teste:

1. `POST /instances` → `GET /qr` → escanear com um número de teste → status vira `connected`; webhook `connection.update` recebido.
2. Enviar texto para outro número; verificar entrega e resposta `{id, timestamp}`.
3. Enviar imagem (base64) com legenda; enviar áudio (mp3 via `url`) → chega como mensagem de voz (PTT).
4. Receber texto + imagem do outro número → webhooks `message.received`; `GET .../media` baixa os bytes da imagem.
5. Responder pelo celular marca como lida → `message.status` com `read` chega.
6. Derrubar a rede do servidor por 60s → status vai para `connecting` e depois reconecta sozinho para `connected`.
7. Reiniciar o container → sessão reconecta sem pedir QR (dispositivo restaurado do Postgres).
8. `POST /logout` → status `disconnected`; `POST /instances/{name}/connect` reconecta e `GET /qr` mostra um QR novo (repareamento após logout — ver rota `POST /instances/{name}/connect`).
9. Responder citando uma mensagem e conferir se o preview da citação renderiza corretamente no celular (limitação conhecida: `QuotedMessage` embutido vazio).
10. Enviar mensagem via API e conferir se um webhook `message.sent` de eco chega para a própria mensagem — se chegar, o backend deve deduplicar pelo id retornado no POST.

## Desenvolvimento

### Postgres local

```bash
docker compose -f docker-compose.dev.yml up -d
```

Sobe um Postgres 16 em `localhost:5433` (usuário/senha/banco `zapgate`). Copie `.env.example` para `.env` e ajuste se necessário.

### Rodando os testes

Testes unitários rodam sem dependências externas:

```bash
go test ./...
```

Testes de integração do `internal/store` sobem contra o Postgres real e são pulados automaticamente se a variável não estiver definida:

```bash
export TEST_DATABASE_URL='postgres://zapgate:zapgate@localhost:5433/zapgate?sslmode=disable'
go test ./internal/store/...
```

Testes de áudio (`internal/media`) exigem `ffmpeg` no PATH; também são pulados automaticamente se o binário não for encontrado.

### Build da imagem Docker

```bash
docker build -t zapgate .
docker run --rm -d --name zapgate -p 8080:8080 \
  -e DATABASE_URL='postgres://zapgate:zapgate@host.docker.internal:5433/zapgate?sslmode=disable' \
  -e API_KEY=dev zapgate
curl -s http://localhost:8080/health
```

A imagem final (`alpine` + `ffmpeg` + `ca-certificates` + `tzdata`) roda o binário estático compilado com `CGO_ENABLED=0`.

## Deploy no EasyPanel

O `Dockerfile` empacota **só o app** (binário estático + `ffmpeg` + usuário não-root) — o Postgres é um serviço separado, não faz parte da imagem.

**Passo 1 — Postgres.** Crie um serviço Postgres dedicado no EasyPanel (template Postgres deles). Anote o host interno, usuário e senha, e crie (ou confirme) o database (ex. `zapgate`).

**Passo 2 — App.** Crie o App ZapGate apontando para o repositório GitHub `https://github.com/dev-rafacoelho/zapgate`, com build pelo `Dockerfile`. O EasyPanel builda sozinho a partir do repo, sem passos manuais adicionais.

**Passo 3 — Variáveis de ambiente do App:**

```
DATABASE_URL=postgres://USUARIO:SENHA@HOST_INTERNO_DO_POSTGRES:5432/zapgate?sslmode=disable
API_KEY=<chave forte>
PORT=8080
DEVICE_NAME=Birdly
```

`DATABASE_URL` deve apontar para o host interno do serviço Postgres criado no Passo 1 (não `localhost`). `API_KEY` é a mesma chave que o backend do ZapPro deve enviar no header `X-Api-Key`.

Notas:

- **Sem volume persistente**: a sessão do WhatsApp (credenciais de pareamento, chaves) fica inteiramente no Postgres — o container é stateless. Um redeploy não derruba o pareamento nem pede QR novo.
- **Porta e health check**: exponha a porta `8080` e aponte o domínio do EasyPanel para ela. `GET /health` não exige autenticação e serve como health check do App.
- **Webhook**: o `webhookUrl` cadastrado em cada instância (`POST /instances`) deve apontar para o backend do ZapPro, acessível pela rede interna/pública do EasyPanel a partir do container do ZapGate.
