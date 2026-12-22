package wa

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	_ "github.com/lib/pq"
	"github.com/purpshell/meowcaller"
	"github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"github.com/zapprobr/zapgate/internal/linkpreview"
	"github.com/zapprobr/zapgate/internal/media"
	"github.com/zapprobr/zapgate/internal/model"
	"github.com/zapprobr/zapgate/internal/store"
	"github.com/zapprobr/zapgate/internal/webhook"
)

// session holds the live state of one WhatsApp instance. All mutable fields
// are guarded by mu; the name never changes after creation.
type session struct {
	mu          sync.RWMutex
	name        string
	webhookURL  string
	client      *whatsmeow.Client
	caller      *meowcaller.Client // nil = ligações desligadas
	status      model.Status
	qrCode      string
	phone       string
	connectedAt *time.Time
	cancelQR    context.CancelFunc
	// loggedOutAt: instante do ultimo logout (celular ou API). Enquanto
	// houver um valor, o history sync do proximo pareamento reemite as
	// mensagens desse periodo (ver history.go). nil = nunca deslogou.
	loggedOutAt *time.Time
}

func (s *session) snapshot() model.Instance {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return model.Instance{Name: s.name, WebhookURL: s.webhookURL, Status: s.status,
		Phone: s.phone, ConnectedAt: s.connectedAt}
}

func (s *session) setStatus(st model.Status) {
	s.mu.Lock()
	s.status = st
	if st == model.StatusConnected {
		now := time.Now()
		s.connectedAt = &now
	}
	s.mu.Unlock()
}

// Manager owns the registry of sessions plus the shared whatsmeow sqlstore
// container. It is the single entry point the HTTP server talks to.
type Manager struct {
	mu        sync.RWMutex
	sessions  map[string]*session
	store     *store.Store
	disp      *webhook.Dispatcher
	container *sqlstore.Container
	// Cache de link previews por URL — disparo em massa com o mesmo link
	// busca a página uma vez só (ver internal/linkpreview).
	previews *linkpreview.Cache
	// Debounce da auto-recuperação de app-state por instância (maybeAutoRecover).
	recoverMu   sync.Mutex
	lastRecover map[string]time.Time
	calls       *callState // nil = ligações desligadas
}

// NewManager opens the whatsmeow sqlstore container on the given Postgres
// database and returns an empty Manager. Call BootReconnect to restore
// previously created instances.
//
// deviceName controls the name shown in WhatsApp's "Aparelhos conectados"
// (linked devices) list for newly paired devices; it must be set before any
// client pairs, so it is applied here at construction time.
func NewManager(st *store.Store, disp *webhook.Dispatcher, databaseURL string, deviceName string) (*Manager, error) {
	// waStore.DeviceProps is a package-level global read by whatsmeow when a
	// client pairs; it must be set here, before NewManager returns and any
	// client has a chance to connect/pair.
	waStore.DeviceProps.Os = proto.String(deviceName)
	waStore.DeviceProps.PlatformType = waCompanionReg.DeviceProps_CHROME.Enum()
	container, err := sqlstore.New(context.Background(), "postgres", databaseURL, waLog.Stdout("whatsmeow-db", "WARN", false))
	if err != nil {
		return nil, fmt.Errorf("open whatsmeow sqlstore: %w", err)
	}
	return &Manager{
		sessions: map[string]*session{}, store: st, disp: disp, container: container,
		previews:    linkpreview.NewCache(time.Hour),
		lastRecover: map[string]time.Time{},
	}, nil
}

func (m *Manager) get(name string) (*session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[name]
	if !ok {
		return nil, model.ErrNotFound
	}
	return s, nil
}

func (m *Manager) emit(s *session, evt model.Event) {
	s.mu.RLock()
	url := s.webhookURL
	s.mu.RUnlock()
	m.disp.Enqueue(s.name, url, evt)
}

// --- lifecycle ---

func (m *Manager) Create(ctx context.Context, name, webhookURL string) (model.Instance, error) {
	if err := m.store.CreateInstance(ctx, name, webhookURL); err != nil {
		return model.Instance{}, err
	}
	s := &session{name: name, webhookURL: webhookURL, status: model.StatusConnecting}
	m.mu.Lock()
	m.sessions[name] = s
	m.mu.Unlock()
	go m.connect(s, "")
	return s.snapshot(), nil
}

// connect builds the whatsmeow client for a session. deviceJID != "" tries to
// reuse a stored device (reconnect without QR); otherwise a new device + QR flow.
func (m *Manager) connect(s *session, deviceJID string) {
	ctx := context.Background()
	var dev *waStore.Device
	if deviceJID != "" {
		jid, err := types.ParseJID(deviceJID)
		if err == nil {
			d, err := m.container.GetDevice(ctx, jid)
			if err == nil && d != nil {
				dev = d
			}
		}
	}
	if dev == nil {
		dev = m.container.NewDevice()
	}
	client := whatsmeow.NewClient(dev, waLog.Stdout("wa-"+s.name, "WARN", false))
	// Sem isto (default false), o whatsmeow aplica o catálogo de etiquetas do
	// WhatsApp Business na store interna durante o FULL SYNC mas NÃO emite os
	// eventos LabelEdit/LabelAssociationChat (ver appstate.go:70 no whatsmeow:
	// `if fullSync && !cli.EmitAppStateEventsOnFullSync { eventsToDispatchPtr = nil }`).
	// Resultado: `label.edit` nunca virava webhook, `wa_labels` ficava vazio no
	// backend e nenhuma etiqueta materializava em tag. As outras coleções de
	// app-state (mute/pin/archive/...) não têm case no handleEvent, então ligar
	// isto só passa a emitir label.edit/chat.label — sem tráfego novo de outros tipos.
	client.EmitAppStateEventsOnFullSync = true
	client.AddEventHandler(func(raw any) { m.handleEvent(s, raw) })
	s.mu.Lock()
	s.client = client
	s.caller = nil
	s.mu.Unlock()
	m.attachCalls(s, client)

	if client.Store.ID == nil {
		qrCtx, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		s.cancelQR = cancel
		s.mu.Unlock()
		qrChan, err := client.GetQRChannel(qrCtx)
		if err != nil {
			// Should not happen (Store.ID checked above); avoid ranging a nil channel.
			slog.Error("get qr channel", "instance", s.name, "err", err)
			s.setStatus(model.StatusDisconnected)
			cancel()
			return
		}
		if err := client.Connect(); err != nil {
			slog.Error("connect failed", "instance", s.name, "err", err)
			s.setStatus(model.StatusDisconnected)
			cancel()
			return
		}
		for evt := range qrChan {
			switch evt.Event {
			case "code":
				s.mu.Lock()
				s.qrCode = evt.Code
				s.status = model.StatusQRPending
				s.mu.Unlock()
				png, _ := qrcode.Encode(evt.Code, qrcode.Medium, 256)
				m.emit(s, model.Event{Event: "qr.updated", Instance: s.name, Timestamp: time.Now().Unix(),
					Data: model.QRData{QR: evt.Code, PNG: base64.StdEncoding.EncodeToString(png)}})
			case "success":
				// events.Connected handler finalizes state
			default: // timeout, error
				s.setStatus(model.StatusDisconnected)
			}
		}
		cancel()
		return
	}
	s.setStatus(model.StatusConnecting)
	if err := client.Connect(); err != nil {
		slog.Error("reconnect failed", "instance", s.name, "err", err)
		s.setStatus(model.StatusDisconnected)
	}
	// whatsmeow auto-reconnects from here (EnableAutoReconnect is on by default)
}

func (m *Manager) handleEvent(s *session, raw any) {
	switch evt := raw.(type) {
	case *events.Connected:
		s.mu.Lock()
		client := s.client
		s.qrCode = ""
		if client.Store.ID != nil {
			s.phone = client.Store.ID.User
		}
		s.mu.Unlock()
		s.setStatus(model.StatusConnected)
		if client.Store.ID != nil {
			if err := m.store.SetDeviceJID(context.Background(), s.name, client.Store.ID.String()); err != nil {
				slog.Error("save device jid", "instance", s.name, "err", err)
			}
		}
		m.emit(s, model.Event{Event: "connection.update", Instance: s.name, Timestamp: time.Now().Unix(),
			Data: model.ConnectionData{Status: model.StatusConnected, Phone: s.snapshot().Phone}})
	case *events.Disconnected:
		s.setStatus(model.StatusConnecting) // lib auto-reconnects
		m.emit(s, model.Event{Event: "connection.update", Instance: s.name, Timestamp: time.Now().Unix(),
			Data: model.ConnectionData{Status: model.StatusConnecting, Reason: "transport disconnected"}})
	case *events.LoggedOut:
		s.setStatus(model.StatusDisconnected)
		m.markLoggedOut(context.Background(), s)
		m.emit(s, model.Event{Event: "connection.update", Instance: s.name, Timestamp: time.Now().Unix(),
			Data: model.ConnectionData{Status: model.StatusDisconnected, Reason: "logged out from phone"}})
	case *events.Message:
		m.handleMessage(s, evt, false)
	case *events.HistorySync:
		m.handleHistorySync(s, evt)
	case *events.Receipt:
		fillLIDAlts(s, &evt.MessageSource)
		for _, e := range MapReceipt(s.name, evt) {
			m.emit(s, e)
		}
	case *events.GroupInfo:
		m.emit(s, MapGroupInfo(s.name, evt))
	case *events.LabelEdit:
		m.emit(s, MapLabelEdit(s.name, evt))
	case *events.LabelAssociationChat:
		m.emit(s, MapChatLabel(s.name, labelChatJID(s, evt.JID), evt))
	case *events.Archive:
		m.emit(s, MapChatArchive(s.name, labelChatJID(s, evt.JID), evt))
	case *events.UnarchiveChatsSetting:
		m.emit(s, MapArchiveSetting(s.name, evt))
	case *events.AppStateSyncComplete:
		m.store.Diag(context.Background(), "appstate", fmt.Sprintf(
			"sync complete inst=%s name=%s version=%d recovery=%v", s.name, evt.Name, evt.Version, evt.Recovery))
	case *events.AppStateSyncError:
		m.store.Diag(context.Background(), "appstate", fmt.Sprintf(
			"sync ERROR inst=%s name=%s full=%v err=%v", s.name, evt.Name, evt.FullSync, evt.Error))
	}
}

// fillLIDAlts completa SenderAlt/RecipientAlt a partir do mapa LID→PN que o
// whatsmeow persiste, quando o evento chegou endereçado por LID e o servidor
// não anexou o telefone real (sender_pn / peer_recipient_pn ausentes). Sem
// isso o webhook vazaria JIDs @lid e o backend criaria contatos com "número"
// LID, sem foto de perfil.
func fillLIDAlts(s *session, src *types.MessageSource) {
	s.mu.RLock()
	client := s.client
	s.mu.RUnlock()
	if client == nil || client.Store == nil {
		return
	}
	ctx := context.Background()
	if src.Sender.Server == types.HiddenUserServer && src.SenderAlt.IsEmpty() {
		if pn, err := client.Store.LIDs.GetPNForLID(ctx, src.Sender); err == nil && !pn.IsEmpty() {
			src.SenderAlt = pn
		}
	}
	if src.IsFromMe && src.Chat.Server == types.HiddenUserServer && src.RecipientAlt.IsEmpty() {
		if pn, err := client.Store.LIDs.GetPNForLID(ctx, src.Chat); err == nil && !pn.IsEmpty() {
			src.RecipientAlt = pn
		}
	}
}

// labelChatJID resolve o chat de uma associação de etiqueta para o JID de
// telefone quando o evento chega endereçado por LID (Server==HiddenUserServer).
// Sem par no lidmap, devolve como veio — o backend ignora o que não casar.
func labelChatJID(s *session, jid types.JID) string {
	if jid.Server != types.HiddenUserServer {
		return jid.String()
	}
	s.mu.RLock()
	client := s.client
	s.mu.RUnlock()
	if client == nil || client.Store == nil {
		return jid.String()
	}
	if pn, err := client.Store.LIDs.GetPNForLID(context.Background(), jid); err == nil && !pn.IsEmpty() {
		return pn.String()
	}
	return jid.String()
}

// BootReconnect restores every instance saved in the store and connects each
// one in its own goroutine. Instances with a stored device JID reconnect
// without QR; the rest go through the QR flow again.
func (m *Manager) BootReconnect(ctx context.Context) {
	rows, err := m.store.ListInstances(ctx)
	if err != nil {
		slog.Error("boot: list instances", "err", err)
		return
	}
	for _, r := range rows {
		s := &session{name: r.Name, webhookURL: r.WebhookURL, status: model.StatusConnecting, loggedOutAt: r.LoggedOutAt}
		m.mu.Lock()
		m.sessions[r.Name] = s
		m.mu.Unlock()
		go m.connect(s, r.DeviceJID)
	}
}

func (m *Manager) List(ctx context.Context) ([]model.Instance, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]model.Instance, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s.snapshot())
	}
	return out, nil
}

func (m *Manager) Get(ctx context.Context, name string) (model.Instance, error) {
	s, err := m.get(name)
	if err != nil {
		return model.Instance{}, err
	}
	return s.snapshot(), nil
}

// QR returns the current pairing QR code as raw string and PNG bytes.
func (m *Manager) QR(ctx context.Context, name string) (string, []byte, error) {
	s, err := m.get(name)
	if err != nil {
		return "", nil, err
	}
	s.mu.RLock()
	code, status := s.qrCode, s.status
	s.mu.RUnlock()
	if status != model.StatusQRPending || code == "" {
		return "", nil, model.ErrNoQR
	}
	png, err := qrcode.Encode(code, qrcode.Medium, 256)
	return code, png, err
}

func (m *Manager) Logout(ctx context.Context, name string) error {
	s, err := m.get(name)
	if err != nil {
		return err
	}
	m.endCalls(name, "logout")
	s.mu.RLock()
	client, cancel := s.client, s.cancelQR
	s.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
	if client != nil {
		if err := client.Logout(ctx); err != nil {
			slog.Warn("logout request failed, disconnecting anyway", "instance", name, "err", err)
		}
		client.Disconnect()
	}
	m.markLoggedOut(ctx, s)
	s.setStatus(model.StatusDisconnected)
	return nil
}

// markLoggedOut limpa o device JID (proxima conexao pede QR) e registra o
// instante do logout — em memoria e no banco — para o history sync do
// pareamento seguinte recuperar o que aconteceu enquanto esteve deslogado.
func (m *Manager) markLoggedOut(ctx context.Context, s *session) {
	now := time.Now()
	s.mu.Lock()
	s.loggedOutAt = &now
	s.mu.Unlock()
	if err := m.store.SetDeviceJID(ctx, s.name, ""); err != nil {
		slog.Error("clear device jid", "instance", s.name, "err", err)
	}
	if err := m.store.SetLoggedOutAt(ctx, s.name, now); err != nil {
		slog.Error("set logged_out_at", "instance", s.name, "err", err)
	}
}

// handleMessage e o caminho unico de toda mensagem (tempo real ou recuperada
// do history sync): resolve LID, mapeia, guarda chaves de midia e emite.
func (m *Manager) handleMessage(s *session, evt *events.Message, fromHistory bool) {
	fillLIDAlts(s, &evt.Info.MessageSource)
	e, mk := MapMessage(s.name, evt)
	if mk != nil {
		if err := m.store.SaveMediaKeys(context.Background(), *mk); err != nil {
			slog.Error("save media keys", "instance", s.name, "err", err)
		}
	}
	if fromHistory {
		if d, ok := e.Data.(model.MessageData); ok {
			d.FromHistory = true
			e.Data = d
		}
	}
	m.emit(s, e)
}

// handleHistorySync reemite, pela fila normal da instancia (ordem
// preservada), as mensagens que o celular mandou no history sync e que
// pertencem ao periodo em que o aparelho esteve deslogado. Instancia que
// nunca deslogou (pareamento inicial) ignora o historico inteiro: seria
// despejar semanas de conversa velha num workspace novo.
func (m *Manager) handleHistorySync(s *session, evt *events.HistorySync) {
	s.mu.RLock()
	client, since := s.client, s.loggedOutAt
	s.mu.RUnlock()
	if since == nil || client == nil || evt == nil || evt.Data == nil {
		return
	}
	msgs, skipped := historyMessagesSince(evt.Data, *since, client.ParseWebMessage)
	slog.Info("history sync: recovering logged-out period",
		"instance", s.name, "type", evt.Data.GetSyncType().String(),
		"since", since.Format(time.RFC3339), "messages", len(msgs), "skipped", skipped)
	for _, msg := range msgs {
		m.handleMessage(s, msg, true)
	}
}

func (m *Manager) Delete(ctx context.Context, name string) error {
	if err := m.Logout(ctx, name); err != nil {
		return err
	}
	s, _ := m.get(name)
	if s != nil {
		s.mu.RLock()
		client := s.client
		s.mu.RUnlock()
		if client != nil && client.Store != nil {
			if err := client.Store.Delete(ctx); err != nil {
				slog.Warn("delete device store", "instance", name, "err", err)
			}
		}
	}
	m.mu.Lock()
	delete(m.sessions, name)
	m.mu.Unlock()
	return m.store.DeleteInstance(ctx, name)
}

func (m *Manager) SetWebhook(ctx context.Context, name, url string) error {
	s, err := m.get(name)
	if err != nil {
		return err
	}
	if err := m.store.SetWebhook(ctx, name, url); err != nil {
		return err
	}
	s.mu.Lock()
	s.webhookURL = url
	s.mu.Unlock()
	return nil
}

// Connect starts (or restarts) the connection flow for a disconnected instance,
// producing a fresh QR when the device has no stored session.
func (m *Manager) Connect(ctx context.Context, name string) error {
	s, err := m.get(name)
	if err != nil {
		return err
	}
	// Check-and-set the status under a single lock so two concurrent Connect
	// calls for the same disconnected instance can't both observe
	// Disconnected and both spawn a connect goroutine (TOCTOU).
	s.mu.Lock()
	status := s.status
	switch status {
	case model.StatusConnected, model.StatusConnecting, model.StatusQRPending:
		s.mu.Unlock()
		return fmt.Errorf("%w: instance is %s", model.ErrBadRequest, status)
	}
	s.status = model.StatusConnecting
	s.mu.Unlock()
	row, err := m.store.GetInstance(ctx, name)
	if err != nil {
		return err
	}
	// Tear down any stale client left over from a previous connect attempt
	// (mirrors Logout) so we don't leak the old whatsmeow client or race its
	// event handler against the new session.
	m.endCalls(name, "reconnect")
	s.mu.RLock()
	oldClient, oldCancel := s.client, s.cancelQR
	s.mu.RUnlock()
	if oldCancel != nil {
		oldCancel()
	}
	if oldClient != nil {
		oldClient.Disconnect()
	}
	// Status was already set to Connecting above, atomically with the check.
	go m.connect(s, row.DeviceJID)
	return nil
}

// --- sending ---

func (m *Manager) connectedClient(name string) (*session, *whatsmeow.Client, error) {
	s, err := m.get(name)
	if err != nil {
		return nil, nil, err
	}
	s.mu.RLock()
	client, status := s.client, s.status
	s.mu.RUnlock()
	if status != model.StatusConnected || client == nil {
		return nil, nil, model.ErrNotConnected
	}
	return s, client, nil
}

// ResyncLabels força um full re-sync da coleção de app-state `regular` (onde o
// whatsmeow guarda as etiquetas do WhatsApp Business — ver appstate/encode.go,
// BuildLabelEdit/BuildLabelChat usam WAPatchRegular). Com fullSync=true a versão
// cacheada é apagada e todos os patches re-baixados; combinado com
// EmitAppStateEventsOnFullSync=true (setado em connect), isso reemite
// label.edit/chat.label (fromFullSync=true) para o backend materializar.
//
// Usado para números JÁ conectados, cujo reconnect faz só sync incremental e
// portanto não reemite o catálogo de etiquetas pré-existente. É idempotente do
// lado do backend, então pode ser chamado mais de uma vez sem efeito colateral.
func (m *Manager) ResyncLabels(ctx context.Context, name string) (err error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return err
	}
	start := time.Now()
	m.store.Diag(context.Background(), "resync", "start inst="+name)
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("panic em FetchAppState: %v | %s", rec, shortStack())
		}
		m.store.Diag(context.Background(), "resync", fmt.Sprintf("end inst=%s t=%s err=%v",
			name, time.Since(start).Round(time.Millisecond), err))
	}()
	// ctx próprio: o full sync pode levar mais que o timeout do proxy e não
	// pode ser abortado no meio (ver sendLabelPatch).
	opCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	warmLIDMappings(opCtx, client)
	return client.FetchAppState(opCtx, appstate.WAPatchRegular, true, false)
}

// warmLIDMappings pede ao servidor (usync) o LID de todo contato que ainda
// não tem o par LID↔telefone no store. O whatsmeow só aprende esse par ao
// ver mensagens que o tragam; chats mais novos chegam no app state
// (arquivar, etiquetas) indexados por LID e, sem o mapa, o webhook iria
// com @lid e o backend não casaria o contato. Best-effort, em lotes.
func warmLIDMappings(ctx context.Context, client *whatsmeow.Client) {
	if client == nil || client.Store == nil || client.Store.Contacts == nil || client.Store.LIDs == nil {
		return
	}
	contacts, err := client.Store.Contacts.GetAllContacts(ctx)
	if err != nil {
		slog.Warn("warmLIDMappings: GetAllContacts", "err", err)
		return
	}
	pns := make([]types.JID, 0, len(contacts))
	for jid := range contacts {
		if jid.Server == types.DefaultUserServer {
			pns = append(pns, jid)
		}
	}
	known, _ := client.Store.LIDs.GetManyLIDsForPNs(ctx, pns)
	missing := make([]types.JID, 0)
	for _, pn := range pns {
		if lid, ok := known[pn]; !ok || lid.IsEmpty() {
			missing = append(missing, pn)
		}
	}
	// Conservador de propósito: o usync tem limite de taxa no WhatsApp
	// (429 rate-overlimit a partir do ~5º lote em sequência) e isto roda a
	// cada reconexão. Poucos lotes, espaçados, e para no primeiro erro —
	// o resto do mapa vai sendo aprendido pelas mensagens do dia a dia.
	const batch, maxBatches = 50, 3
	const gap = 2 * time.Second
	resolved, sent := 0, 0
	for i := 0; i < len(missing) && sent < maxBatches; i += batch {
		end := i + batch
		if end > len(missing) {
			end = len(missing)
		}
		if sent > 0 {
			select {
			case <-time.After(gap):
			case <-ctx.Done():
				return
			}
		}
		info, err := client.GetUserInfo(ctx, missing[i:end])
		sent++
		if err != nil {
			slog.Warn("warmLIDMappings: usync — parando", "err", err, "batch", i/batch)
			break
		}
		for _, u := range info {
			if !u.LID.IsEmpty() {
				resolved++
			}
		}
	}
	slog.Info("warmLIDMappings", "contatos", len(pns), "sem_mapa", len(missing), "lotes", sent, "resolvidos", resolved)
}

// ResyncArchive reemite o estado de arquivamento (e pin/mute) de todos os
// chats: a coleção `regular_low` é onde o WhatsApp guarda o arquivar — o
// resync de etiquetas (`regular`) não a cobre. Com
// EmitAppStateEventsOnFullSync ligado, cada chat vira um evento
// "chat.archive" com FromFullSync. Coleção pequena; seguro chamar a cada
// conexão.
func (m *Manager) ResyncArchive(ctx context.Context, name string) (err error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return err
	}
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("panic em FetchAppState(regular_low): %v | %s", rec, shortStack())
		}
	}()
	opCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	warmLIDMappings(opCtx, client)
	return client.FetchAppState(opCtx, appstate.WAPatchRegularLow, true, false)
}

// sendLabelPatch roda um SendAppState de etiqueta em contexto PRÓPRIO,
// desacoplado do request HTTP: a atualização de app-state pode precisar de
// recuperação longa (aplicar patches em conflito baixados do servidor), e o
// ctx do request morre quando o proxy corta a conexão — abortava a
// recuperação NO MEIO, toda tentativa recomeçava do zero e o endpoint só
// devolvia 502 para sempre. Com ctx próprio o trabalho termina mesmo que a
// resposta HTTP se perca (o outbox do backend re-tenta; patch é idempotente).
// Loga duração e erro — é o que enxergamos no EasyPanel quando algo travar.
func (m *Manager) sendLabelPatch(client *whatsmeow.Client, what, instance string, patch appstate.PatchInfo) (err error) {
	opCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	diag := func(step string) {
		m.store.Diag(context.Background(), what, fmt.Sprintf("%s inst=%s t=%s err=%v",
			step, instance, time.Since(start).Round(time.Millisecond), err))
	}
	diag("start")
	// Panic dentro do whatsmeow vira erro com stack — devolvido ao cliente
	// HTTP (o backend guarda em last_error) em vez de derrubar a conexão.
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("panic em SendAppState: %v | %s", rec, shortStack())
		}
		diag("end")
		slog.Info("label patch", "what", what, "instance", instance,
			"took", time.Since(start).Round(time.Millisecond), "err", err)
	}()
	err = client.SendAppState(opCtx, patch)
	diag("after-send")
	if err != nil && strings.Contains(err.Error(), "mismatching LTHash") {
		// Encadeamento desencontrou do celular de novo (acontece depois de
		// algumas dezenas de patches nossos intercalados com escritas do
		// aparelho). Auto-cura: pede a recuperação fatal ao celular — com
		// debounce por instância — e devolve o erro; o outbox do backend
		// re-tenta com backoff e, na próxima, o estado já está íntegro.
		m.maybeAutoRecover(instance, client)
	}
	return err
}

// maybeAutoRecover dispara RecoverLabels no máximo uma vez a cada 2 minutos
// por instância (a resposta do celular leva ~1 min; pedir em rajada só
// gera respostas ignoradas).
func (m *Manager) maybeAutoRecover(instance string, client *whatsmeow.Client) {
	m.recoverMu.Lock()
	last := m.lastRecover[instance]
	if time.Since(last) < 2*time.Minute {
		m.recoverMu.Unlock()
		return
	}
	m.lastRecover[instance] = time.Now()
	m.recoverMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		m.store.Diag(ctx, "recover", "auto request inst="+instance)
		resp, err := client.SendPeerMessage(ctx, whatsmeow.BuildAppStateRecoveryRequest(appstate.WAPatchRegular))
		m.store.Diag(ctx, "recover", fmt.Sprintf("auto sent inst=%s id=%s err=%v", instance, resp.ID, err))
	}()
}

func shortStack() string {
	st := string(debug.Stack())
	if len(st) > 1500 {
		st = st[:1500]
	}
	return st
}

// RecoverLabels pede ao CELULAR (aparelho primário) uma cópia nova e íntegra
// da coleção de app-state `regular` (etiquetas) — o fluxo de "recuperação
// fatal" do protocolo. É o conserto para um encadeamento quebrado no
// servidor ("mismatching LTHash": um patch gravado com hash errado
// inviabiliza todo sync estrito dali em diante, e full sync não resolve
// porque o servidor serve o mesmo encadeamento). A resposta chega como
// mensagem peer e o whatsmeow aplica sozinho (handleAppStateRecovery),
// desde que a versão recebida seja maior que a local; o resultado aparece
// como events.AppStateSyncComplete{Recovery:true} (gravado no diário).
// NÃO confundir com BuildFatalAppStateExceptionNotification, que desloga
// todos os aparelhos vinculados.
func (m *Manager) RecoverLabels(ctx context.Context, name string) error {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return err
	}
	m.store.Diag(ctx, "recover", "request inst="+name)
	resp, err := client.SendPeerMessage(ctx, whatsmeow.BuildAppStateRecoveryRequest(appstate.WAPatchRegular))
	m.store.Diag(ctx, "recover", fmt.Sprintf("sent inst=%s id=%s err=%v", name, resp.ID, err))
	return err
}

func (m *Manager) SetLabel(ctx context.Context, name, labelID, labelName string, color int, deleted bool) error {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return err
	}
	return m.sendLabelPatch(client, "label.edit", name, appstate.BuildLabelEdit(labelID, labelName, int32(color), deleted))
}

// lidForPN é o pedaço do lidmap do whatsmeow que a tradução PN→LID usa —
// interface própria para testar sem um Store real.
type lidForPN interface {
	GetLIDForPN(ctx context.Context, pn types.JID) (types.JID, error)
}

// chatLabelPatchJID resolve o chat de uma associação de etiqueta para o LID
// quando o par existe no lidmap — o espelho EXATO de labelChatJID (entrada):
// o aparelho grava as associações keyed por LID para contatos com LID, então
// um patch keyed por PN cai num "chat" que o app não tem e a etiqueta nunca
// aparece — sem erro nenhum, o servidor aceita o patch (era o bug do fluxo
// que "não etiquetava no WhatsApp Business"). Sem par no lidmap (contato
// sem LID), segue por PN como sempre foi.
func chatLabelPatchJID(ctx context.Context, lids lidForPN, jid types.JID) types.JID {
	if jid.Server != types.DefaultUserServer || lids == nil {
		return jid
	}
	if lid, err := lids.GetLIDForPN(ctx, jid); err == nil && !lid.IsEmpty() {
		return lid
	}
	return jid
}

func (m *Manager) SetChatLabel(ctx context.Context, name, chatJID, labelID string, labeled bool) error {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return err
	}
	jid, err := types.ParseJID(chatJID)
	if err != nil {
		return model.ErrBadRequest
	}
	m.store.Diag(ctx, "chat.label", "handler-in jid="+jid.String()+" label="+labelID)
	jid = chatLabelPatchJID(ctx, client.Store.LIDs, jid)
	m.store.Diag(ctx, "chat.label", "after-lid jid="+jid.String())
	err = m.sendLabelPatch(client, "chat.label", name, appstate.BuildLabelChat(jid, labelID, labeled))
	m.store.Diag(ctx, "chat.label", fmt.Sprintf("handler-out err=%v", err))
	return err
}

// SetChatArchive arquiva/desarquiva o chat no WhatsApp do dono (app state),
// mesma mecânica do SetChatLabel. Sem a última mensagem em mãos, o
// whatsmeow usa "agora" como MessageRange — suficiente para o celular
// mover o chat de lista.
func (m *Manager) SetChatArchive(ctx context.Context, name, chatJID string, archived bool) error {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return err
	}
	jid, err := types.ParseJID(chatJID)
	if err != nil {
		return model.ErrBadRequest
	}
	jid = chatLabelPatchJID(ctx, client.Store.LIDs, jid)
	err = m.sendLabelPatch(client, "chat.archive", name, appstate.BuildArchive(jid, archived, time.Time{}, nil))
	m.store.Diag(ctx, "chat.archive", fmt.Sprintf("jid=%s archived=%v err=%v", jid.String(), archived, err))
	return err
}

func (m *Manager) SendText(ctx context.Context, name, to, text, quotedID string, linkPreview bool) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	jid, err := ToJID(to)
	if err != nil {
		return model.SendResult{}, err
	}
	msg := BuildText(text, quotedID)
	// Link preview (cartão com título/descrição/miniatura, como o celular
	// monta): best-effort com timeout curto — qualquer falha manda o texto
	// puro de sempre, nunca um erro para o cliente.
	if linkPreview {
		if u := linkpreview.FindURL(text); u != "" {
			if p, perr := m.previews.Get(ctx, u); perr == nil {
				msg = BuildTextPreview(text, quotedID, p)
			} else {
				slog.Debug("link preview indisponível — enviando texto puro",
					"instance", name, "url", u, "err", perr)
			}
		}
	}
	resp, err := client.SendMessage(ctx, jid, msg)
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

func (m *Manager) SendMedia(ctx context.Context, name, to, mediaType, mimeType, caption, fileName string, data []byte) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	jid, err := ToJID(to)
	if err != nil {
		return model.SendResult{}, err
	}
	kind, err := UploadKind(mediaType)
	if err != nil {
		return model.SendResult{}, err
	}
	up, err := client.Upload(ctx, data, kind)
	if err != nil {
		return model.SendResult{}, fmt.Errorf("upload: %w", err)
	}
	msg, err := BuildMedia(up, mediaType, mimeType, caption, fileName)
	if err != nil {
		return model.SendResult{}, err
	}
	resp, err := client.SendMessage(ctx, jid, msg)
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

func (m *Manager) SendAudio(ctx context.Context, name, to string, oggOpus []byte) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	jid, err := ToJID(to)
	if err != nil {
		return model.SendResult{}, err
	}
	up, err := client.Upload(ctx, oggOpus, whatsmeow.MediaAudio)
	if err != nil {
		return model.SendResult{}, fmt.Errorf("upload: %w", err)
	}
	seconds := media.OggOpusDuration(oggOpus)
	waveform := media.Waveform(ctx, oggOpus)
	resp, err := client.SendMessage(ctx, jid, BuildAudio(up, seconds, waveform))
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

func (m *Manager) SendSticker(ctx context.Context, name, to string, webp []byte) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	jid, err := ToJID(to)
	if err != nil {
		return model.SendResult{}, err
	}
	up, err := client.Upload(ctx, webp, whatsmeow.MediaImage)
	if err != nil {
		return model.SendResult{}, fmt.Errorf("upload: %w", err)
	}
	resp, err := client.SendMessage(ctx, jid, BuildSticker(up))
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

// resolveSender resolves the chat JID for `to` and the sender JID to use when
// building a reaction or revoke message: the client's own JID when fromMe,
// the given participant when set (group messages sent by someone else), or
// the chat JID itself (1:1 chats).
func resolveSender(client *whatsmeow.Client, to string, fromMe bool, participant string) (chat, sender types.JID, err error) {
	chat, err = ToJID(to)
	if err != nil {
		return types.JID{}, types.JID{}, err
	}
	switch {
	case fromMe:
		// connectedClient (the only path into this function) already
		// guarantees a paired client, so client.Store.ID is non-nil here.
		sender = client.Store.ID.ToNonAD()
	case participant != "":
		sender, err = ToJID(participant)
		if err != nil {
			return types.JID{}, types.JID{}, err
		}
	default:
		sender = chat
	}
	return chat, sender, nil
}

func (m *Manager) SendReaction(ctx context.Context, name, to, messageId string, fromMe bool, participant, emoji string) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	chat, sender, err := resolveSender(client, to, fromMe, participant)
	if err != nil {
		return model.SendResult{}, err
	}
	resp, err := client.SendMessage(ctx, chat, client.BuildReaction(chat, sender, types.MessageID(messageId), emoji))
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

func (m *Manager) RevokeMessage(ctx context.Context, name, to, messageId string, fromMe bool, participant string) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	chat, sender, err := resolveSender(client, to, fromMe, participant)
	if err != nil {
		return model.SendResult{}, err
	}
	resp, err := client.SendMessage(ctx, chat, client.BuildRevoke(chat, sender, types.MessageID(messageId)))
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

func (m *Manager) EditMessage(ctx context.Context, name, to, messageId, text string) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	chat, err := ToJID(to)
	if err != nil {
		return model.SendResult{}, err
	}
	resp, err := client.SendMessage(ctx, chat, client.BuildEdit(chat, types.MessageID(messageId), BuildText(text, "")))
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

func (m *Manager) SendContact(ctx context.Context, name, to, contactName, contactPhone string) (model.SendResult, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.SendResult{}, err
	}
	jid, err := ToJID(to)
	if err != nil {
		return model.SendResult{}, err
	}
	resp, err := client.SendMessage(ctx, jid, BuildContact(contactName, contactPhone))
	if err != nil {
		return model.SendResult{}, err
	}
	return model.SendResult{ID: string(resp.ID), Timestamp: resp.Timestamp.Unix()}, nil
}

// SendPresence updates typing/recording/paused status for a specific chat, or
// the account's global online/offline presence. state is one of
// "composing", "recording", "paused" (per-chat, requires to) or "available",
// "unavailable" (global, to is ignored).
func (m *Manager) SendPresence(ctx context.Context, name, to, state string) error {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return err
	}
	switch state {
	case "composing", "recording":
		jid, err := ToJID(to)
		if err != nil {
			return err
		}
		media := types.ChatPresenceMediaText
		if state == "recording" {
			media = types.ChatPresenceMediaAudio
		}
		return client.SendChatPresence(ctx, jid, types.ChatPresenceComposing, media)
	case "paused":
		jid, err := ToJID(to)
		if err != nil {
			return err
		}
		return client.SendChatPresence(ctx, jid, types.ChatPresencePaused, types.ChatPresenceMediaText)
	case "available":
		return client.SendPresence(ctx, types.PresenceAvailable)
	case "unavailable":
		return client.SendPresence(ctx, types.PresenceUnavailable)
	default:
		return fmt.Errorf("%w: invalid state %q", model.ErrBadRequest, state)
	}
}

// MarkRead sends a read receipt for messageIds in the given chat. participant
// identifies the original sender in group chats; for 1:1 chats it is empty
// and the chat JID itself is used as the sender.
func (m *Manager) MarkRead(ctx context.Context, name, to string, messageIds []string, participant string) error {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return err
	}
	chat, err := ToJID(to)
	if err != nil {
		return err
	}
	sender := chat
	if participant != "" {
		sender, err = ToJID(participant)
		if err != nil {
			return err
		}
	}
	ids := make([]types.MessageID, len(messageIds))
	for i, id := range messageIds {
		ids[i] = types.MessageID(id)
	}
	return client.MarkRead(ctx, ids, time.Now(), chat, sender)
}

// --- media download ---

var mediaTypeMap = map[string]whatsmeow.MediaType{
	"image": whatsmeow.MediaImage, "video": whatsmeow.MediaVideo,
	"audio": whatsmeow.MediaAudio, "document": whatsmeow.MediaDocument,
	"sticker": whatsmeow.MediaImage,
}

// Media downloads and decrypts the media attached to a previously received
// message, using the keys captured when the message event arrived.
func (m *Manager) Media(ctx context.Context, name, messageID string) ([]byte, string, string, error) {
	s, err := m.get(name)
	if err != nil {
		return nil, "", "", err
	}
	mk, err := m.store.GetMediaKeys(ctx, name, messageID)
	if err != nil {
		return nil, "", "", err
	}
	s.mu.RLock()
	client := s.client
	s.mu.RUnlock()
	if client == nil {
		return nil, "", "", model.ErrNotConnected
	}
	data, err := client.DownloadMediaWithPath(ctx, mk.DirectPath, mk.FileEncSHA256, mk.FileSHA256,
		mk.MediaKey, mediaTypeMap[mk.MediaType], "", false)
	if err != nil {
		return nil, "", "", fmt.Errorf("download: %w", err)
	}
	return data, mk.MimeType, mk.FileName, nil
}

// --- lookups ---

// ProfilePicture returns the current profile picture URL/ID for jid. Returns
// model.ErrNotFound if the user or group has no profile picture set.
func (m *Manager) ProfilePicture(ctx context.Context, name, jid string) (model.ProfilePicture, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.ProfilePicture{}, err
	}
	target, err := ToJID(jid)
	if err != nil {
		return model.ProfilePicture{}, err
	}
	info, err := client.GetProfilePictureInfo(ctx, target, nil)
	if err != nil {
		if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) {
			return model.ProfilePicture{}, model.ErrNotFound
		}
		return model.ProfilePicture{}, err
	}
	if info == nil {
		return model.ProfilePicture{}, model.ErrNotFound
	}
	return model.ProfilePicture{URL: info.URL, ID: info.ID}, nil
}

// Contacts returns every contact cached in the local whatsmeow store for this
// instance (built up from history sync and app state sync over time).
func (m *Manager) Contacts(ctx context.Context, name string) ([]model.Contact, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return nil, err
	}
	all, err := client.Store.Contacts.GetAllContacts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.Contact, 0, len(all))
	for jid, info := range all {
		out = append(out, model.Contact{
			JID:          jid.String(),
			FullName:     info.FullName,
			PushName:     info.PushName,
			BusinessName: info.BusinessName,
		})
	}
	return out, nil
}

// CheckNumber checks whether a phone number is registered on WhatsApp,
// returning the canonical JID to use for sending when it exists. This is the
// recommended way to resolve Brazilian numbers' 9th digit ambiguity before
// sending.
func (m *Manager) CheckNumber(ctx context.Context, name, number string) (model.NumberCheck, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.NumberCheck{}, err
	}
	if !hasEnoughDigits(number) {
		return model.NumberCheck{}, fmt.Errorf("%w: number must contain digits", model.ErrBadRequest)
	}
	results, err := client.IsOnWhatsApp(ctx, []string{toE164(number)})
	if err != nil {
		return model.NumberCheck{}, err
	}
	if len(results) == 0 {
		return model.NumberCheck{Query: number}, nil
	}
	r := results[0]
	// Report the original caller-supplied number, not whatsmeow's echoed
	// '+'-prefixed form, so the caller can correlate the response with what
	// they asked about.
	out := model.NumberCheck{Query: number, Exists: r.IsIn}
	if r.IsIn {
		out.JID = r.JID.String()
	}
	return out, nil
}

// --- groups ---

// toModelGroup maps a whatsmeow group info struct to the public model.Group
// representation. Participants is always a non-nil slice, even when g has
// none.
func toModelGroup(g *types.GroupInfo) model.Group {
	participants := make([]model.GroupParticipant, 0, len(g.Participants))
	for _, p := range g.Participants {
		participants = append(participants, model.GroupParticipant{
			JID:          p.JID.String(),
			IsAdmin:      p.IsAdmin,
			IsSuperAdmin: p.IsSuperAdmin,
		})
	}
	out := model.Group{
		JID:          g.JID.String(),
		Name:         g.Name,
		Topic:        g.Topic,
		Owner:        g.OwnerJID.String(),
		Participants: participants,
	}
	if !g.GroupCreated.IsZero() {
		out.Created = g.GroupCreated.Unix()
	}
	return out
}

// Groups returns every group the instance's account currently participates
// in.
func (m *Manager) Groups(ctx context.Context, name string) ([]model.Group, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return nil, err
	}
	groups, err := client.GetJoinedGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.Group, 0, len(groups))
	for _, g := range groups {
		out = append(out, toModelGroup(g))
	}
	return out, nil
}

// GroupInfo returns metadata and the participant list for a single group.
// Returns model.ErrNotFound if the group does not exist or the account is
// not (or no longer) a participant.
func (m *Manager) GroupInfo(ctx context.Context, name, jid string) (model.Group, error) {
	_, client, err := m.connectedClient(name)
	if err != nil {
		return model.Group{}, err
	}
	target, err := ToJID(jid)
	if err != nil {
		return model.Group{}, err
	}
	g, err := client.GetGroupInfo(ctx, target)
	if err != nil {
		if errors.Is(err, whatsmeow.ErrGroupNotFound) || errors.Is(err, whatsmeow.ErrNotInGroup) {
			return model.Group{}, model.ErrNotFound
		}
		return model.Group{}, err
	}
	return toModelGroup(g), nil
}

// --- ops ---

func (m *Manager) Health() (connected, total int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.sessions {
		total++
		if s.snapshot().Status == model.StatusConnected {
			connected++
		}
	}
	return connected, total
}

// Shutdown disconnects every client. It does not log out, so sessions
// reconnect on next boot via BootReconnect.
func (m *Manager) Shutdown() {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.sessions {
		m.endCalls(s.name, "shutdown")
		s.mu.RLock()
		client, cancel := s.client, s.cancelQR
		s.mu.RUnlock()
		if cancel != nil {
			cancel()
		}
		if client != nil {
			client.Disconnect()
		}
	}
}
