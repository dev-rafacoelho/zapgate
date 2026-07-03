# ZapGate — Gateway WhatsApp mínimo e rápido (Design / Spec)

**Data:** 2026-07-03
**Status:** Aprovado em brainstorming, aguardando revisão final do spec
**Repositório:** novo, separado do zapproBr (nome: `zapgate`)

## 1. Contexto e objetivo

O ZapPro BR usa hoje o Evolution API como ponte com o WhatsApp. O Evolution funciona, mas carrega muito peso que o ZapPro não usa (Prisma, Chatwoot, Typebot, RabbitMQ, S3, OpenAI) e roda em Node, com latência menos previsível sob carga.

**Objetivo:** construir um gateway próprio, mínimo e com o menor tempo de resposta possível, cobrindo apenas o que o ZapPro consome. Critério nº 1 do usuário: **velocidade de resposta consistente**. Leveza é desejável mas não é restrição dura.

**Não-objetivos:**
- Não reimplementar o protocolo do WhatsApp (usamos biblioteca pronta).
- Não buscar paridade com todos os recursos do Evolution na v1.
- Não expor API pública para terceiros.

## 2. Decisões tomadas (com justificativa)

| Decisão | Escolha | Por quê |
|---|---|---|
| Linguagem/lib | **Go + whatsmeow** | whatsmeow é a lib não-oficial mais estável (motor das bridges do Beeper, produção em escala há anos); Go dá latência sub-ms consistente, GC com pausas <1ms, binário único. Rust não tem lib madura; Node/Baileys tem picos de GC e 3-5× mais RAM. |
| Estilo de API | **API própria limpa** (não compatível com Evolution) | Payloads planos e consistentes. Custo aceito: adaptar ~10 arquivos do backend FastAPI na migração. |
| Escopo v1 | **MVP** | Instâncias + envio texto/mídia/áudio + recebimento via webhook + status de conexão. Valida estabilidade de sessão antes de investir em paridade. Evolution roda em paralelo até a v2. |
| Storage de sessão | **PostgreSQL 16 existente**, database separado `zapgate` | Sem volume novo no EasyPanel, backup já coberto, redeploy sem perder sessões. Suporte nativo do whatsmeow (sqlstore). |
| Redis | **Não usar** | Processo único Go: o estado quente já vive em memória do processo (~100ns), milhares de vezes mais rápido que Redis (~1ms). Redis só voltaria à conversa com múltiplas réplicas + fila de webhook persistente (v-futura). |
| Auth | API key global via header `X-Api-Key` | Um único consumidor (backend ZapPro). Simplicidade máxima. |

## 3. Arquitetura

```
ZapPro backend (FastAPI) ──HTTP/JSON──▶ zapgate (Go + whatsmeow)
        ▲                                      │
        └────────── webhook POST ◀─────────────┘
                                               │
                                    PostgreSQL (database "zapgate")
                                    - sessões whatsmeow (chaves criptográficas)
                                    - registro de instâncias + webhookUrl
                                    - chaves de mensagens recentes (download de mídia)
```

Processo único. O caminho quente de envio não toca banco nem cache externo: HTTP → sessão em memória → WebSocket do WhatsApp. Overhead alvo do gateway: ~1ms (o restante, 100-300ms, é rede do WhatsApp).

### Componentes (pacotes Go)

1. **`server`** — HTTP (stdlib `net/http` + chi para rotas), middleware de API key, tradução HTTP ↔ manager. Sem lógica de negócio.
2. **`manager`** — coração do sistema. Mapa `nome → *whatsmeow.Client` protegido por mutex. Cria/conecta/desconecta/destrói sessões. Reconexão automática com backoff exponencial quando a conexão cai. No boot, religa todas as sessões persistidas no Postgres. Emite eventos internos para o componente webhook.
3. **`webhook`** — fila em memória por instância + worker de entrega com retry exponencial (3 tentativas: 1s, 5s, 25s). Pool de conexões HTTP pré-aquecido (keep-alive) para o backend. Entrega em ordem por instância; instâncias não bloqueiam umas às outras.
4. **`media`** — envio: conversão de áudio para ogg/opus (PTT) via ffmpeg embutido no container; recebimento: persiste chaves de mídia da mensagem no Postgres e serve download sob demanda.
5. **`store`** — acesso ao Postgres (pgx): tabela `instances` (name, webhook_url, created_at), tabela `media_keys` (message_id, instance, chaves whatsmeow, mime, file_name, expira em 30 dias). As tabelas de sessão são gerenciadas pelo próprio sqlstore do whatsmeow.

Cada componente é testável isoladamente; `manager` e `webhook` se comunicam por interfaces/canais, não por dependência direta.

## 4. Superfície da API (v1)

Todas as rotas exigem header `X-Api-Key`. Erros seguem envelope único `{"error": {"code": "instance_not_found", "message": "..."}}` com HTTP status coerente (400/401/404/409/422/502).

### Instâncias
- `POST /instances` — body `{name, webhookUrl}` → cria registro e inicia sessão. 409 se nome já existe.
- `GET /instances` — lista todas com status.
- `GET /instances/{name}` — `{name, status, phone?, connectedAt?}`; status ∈ `disconnected | connecting | qr_pending | connected`.
- `GET /instances/{name}/qr` — `{qr: "<string raw>", png: "<base64>"}`. 404 se não há QR pendente.
- `POST /instances/{name}/logout` — desloga, mantém registro (permite reconectar com novo QR).
- `DELETE /instances/{name}` — desloga e apaga sessão + registro + chaves de mídia.
- `PATCH /instances/{name}/webhook` — body `{webhookUrl}`.

### Mensagens
- `POST /instances/{name}/messages/text` — `{to, text, quotedId?}` → `{id, timestamp}`.
- `POST /instances/{name}/messages/media` — `{to, mediaType: image|video|document, base64 | url, caption?, fileName?, mimeType?}` → `{id, timestamp}`. Exatamente um entre `base64` e `url`.
- `POST /instances/{name}/messages/audio` — `{to, base64 | url}`. Converte para ogg/opus e envia como PTT (mensagem de voz).
- `GET /instances/{name}/messages/{messageId}/media` — bytes da mídia recebida com `Content-Type` e `Content-Disposition` corretos. 404 se expirado/desconhecido.

`to` aceita número E.164 (`5511999999999`) ou JID completo; o gateway normaliza.

### Operacional
- `GET /health` — sem auth; `{status: "ok", instances: {connected: N, total: M}}`.

## 5. Webhooks (gateway → backend ZapPro)

POST no `webhookUrl` da instância, envelope único:

```json
{
  "event": "message.received",
  "instance": "cliente-abc",
  "timestamp": 1751545200,
  "data": { }
}
```

Eventos v1:

| Evento | data |
|---|---|
| `message.received` | `{id, from, to, isGroup, senderName, type: text\|image\|video\|audio\|document\|sticker\|other, text?, media?: {mimeType, fileName, size}, quotedId?, timestamp}` |
| `message.sent` | mesmo formato (mensagens enviadas por outro dispositivo do mesmo número — fromMe) |
| `message.status` | `{id, to, status: delivered\|read}` |
| `connection.update` | `{status, phone?, reason?}` |
| `qr.updated` | `{qr, png}` |

Mídia **não** vai inline no webhook — o backend baixa via `GET .../media` quando precisar. Header `X-Api-Key` incluído na entrega para o backend validar a origem.

Retry: 3 tentativas (1s, 5s, 25s). Após falha final, evento é descartado com log de erro. Fila é em memória: restart do container perde eventos não entregues (aceito para MVP; documentado como limitação).

## 6. Tratamento de erros e resiliência

- **Sessão caiu:** manager detecta `Disconnected`/`LoggedOut` do whatsmeow. Se recuperável, reconecta com backoff (1s → 2s → 4s ... máx 60s, indefinidamente). Se `LoggedOut` (usuário desconectou pelo celular), marca `disconnected`, emite `connection.update` e aguarda novo QR.
- **Envio com instância desconectada:** 409 `instance_not_connected` imediato (sem fila de espera na v1).
- **ffmpeg falha:** 422 `audio_conversion_failed` com stderr resumido.
- **Postgres indisponível no boot:** processo aborta com erro claro (fail-fast). Durante execução, operações de sessão degradam com log; envio de mensagens continua (não depende do banco).
- **Boot:** religa sessões em paralelo (goroutine por instância) — o HTTP sobe imediatamente, instâncias aparecem como `connecting`.

## 7. Testes

- **Unitários:** normalização de JID, envelope de webhook, retry/backoff (com clock fake), conversão de payloads. Componentes mockados por interface.
- **Integração:** store contra Postgres real (docker-compose de dev); servidor HTTP com manager fake (testa rotas, auth, erros).
- **E2E manual (checklist de release):** conectar número de teste real, enviar/receber texto, mídia e áudio, derrubar rede e verificar reconexão, restart do container e verificar que sessões voltam sem QR.
- Não há como testar o protocolo WhatsApp em CI (conta real necessária) — o E2E manual cobre isso.

## 8. Deploy

- Dockerfile multi-stage: `golang:1.23` (build) → `alpine` + ffmpeg (~40-60MB final).
- Envs: `DATABASE_URL`, `API_KEY`, `PORT` (default 8080), `LOG_LEVEL`.
- EasyPanel: 1 serviço, sem volume (estado no Postgres). Logs estruturados JSON no stdout.
- Graceful shutdown: SIGTERM → para de aceitar HTTP, drena fila de webhooks (até 10s), desconecta sessões limpo.

## 9. Migração (fora deste repo, fase posterior)

1. Subir zapgate no EasyPanel apontando para o Postgres.
2. Conectar um número de teste e validar o checklist E2E.
3. Adaptar o backend ZapPro atrás de uma flag (`WHATSAPP_PROVIDER=zapgate|evolution`): novos módulos cliente + parser de webhook.
4. Migrar um workspace piloto; Evolution continua servindo os demais.
5. v2 (grupos, reações, edição, stickers, vCard, presença, foto de perfil, findContacts) → migração completa → desligar Evolution.

## 10. Fora do escopo v1 / evolução futura

- **v2:** grupos (fetchAllGroups, findGroupInfos, participants), reações, edição de mensagem, delete-for-everyone, stickers, vCard, presença/typing, foto de perfil, findContacts.
- **v-futura:** múltiplas réplicas com sharding de instâncias + fila de webhook persistente (aí sim Redis/NATS entra na conversa); métricas Prometheus; rate-limit por instância (anti-ban hoje é responsabilidade do backend ZapPro, que já aplica delays de 5-10s nos broadcasts).

## 11. Riscos aceitos

- Protocolo não-oficial: mesmo risco de ban do Evolution/WAHA — nada muda em relação a hoje.
- Dependência do whatsmeow para acompanhar mudanças da Meta: atualizações de dependência passam a ser nossa responsabilidade (antes era da comunidade Evolution).
- Fila de webhook em memória: eventos podem se perder em restart (mitigado por graceful shutdown com drenagem).
