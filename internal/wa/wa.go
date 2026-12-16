// Package wa connects Mark to WhatsApp as a linked device (whatsmeow). It
// downloads the owner's media, tells owner messages apart from everyone else's,
// and sends text, files, voice notes and polls.
package wa

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mdp/qrterminal/v3"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"mark/internal/config"
	"mark/internal/qrpage"
	"mark/internal/store"
)

// Kind classifies an incoming message.
type Kind int

const (
	KindText Kind = iota + 1
	KindImage
	KindDocument
	KindAudio
	KindVideo
	KindPollVote
	KindSticker
	KindOther // contacts, locations…
)

// Incoming is a direct message to Mark.
type Incoming struct {
	ID       string
	Chat     string // the chat it arrived in (for deleting it later)
	Kind     Kind
	FromMe   bool   // false for everyone but the owner… see Owner
	Owner    bool   // sent by the owner
	From     string // sender phone number (digits), when known
	FromName string // sender's WhatsApp display name
	Text     string // text, or media caption
	Path     string // downloaded media (owner only)
	MimeType string
	FileName string
	Animated bool     // stickers
	PollID   string   // poll votes
	Selected []string // poll votes: chosen option names
	Time     time.Time
}

// Client is Mark's WhatsApp connection.
type Client struct {
	cli     *whatsmeow.Client
	db      *sql.DB
	owner   types.JID
	inbox   string
	maxAge  time.Duration
	log     *slog.Logger
	availMu sync.Mutex
	availAt time.Time // last "available" presence sent
	handler func(Incoming)
	// OnState reports connection changes: waiting_qr, connected, disconnected, logged_out.
	OnState func(string)
	// OnStale receives owner messages that arrived while Mark was off (older than maxAge).
	OnStale       func(Incoming)
	onFirstOnline func()
	onlineOnce    sync.Once
	ownerMu       sync.RWMutex
	ownerJID      types.JID // where messages to the owner go (resolved on connect)
	// OnPicture hears that someone changed or removed their profile picture (phone number).
	OnPicture func(phone string)
	// QRPage, when set, also shows the login QR as a local page; OpenPage opens it once.
	QRPage   *qrpage.Page
	OpenPage func(path string) error

	pollMu sync.Mutex
	polls  map[string][]string // poll message ID → option names
}

// Open loads (or creates) the WhatsApp device store at dbPath. Owner media is saved under inbox.
func Open(ctx context.Context, dbPath, inbox, ownerPhone string, maxAge time.Duration, log *slog.Logger) (*Client, error) {
	db, err := sql.Open("sqlite", store.DSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("open whatsapp db: %w", err)
	}
	container := sqlstore.NewWithDB(db, "sqlite3", waLog.Stdout("WAStore", "WARN", true))
	if err := container.Upgrade(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("upgrade whatsapp db: %w", err)
	}
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("load whatsapp device: %w", err)
	}
	if err := os.MkdirAll(inbox, 0o700); err != nil {
		db.Close()
		return nil, err
	}
	return &Client{
		cli:      whatsmeow.NewClient(device, waLog.Stdout("WA", "WARN", true)),
		db:       db,
		owner:    types.NewJID(ownerPhone, types.DefaultUserServer),
		ownerJID: types.NewJID(ownerPhone, types.DefaultUserServer),
		inbox:    inbox,
		maxAge:   maxAge,
		log:      log,
		polls:    map[string][]string{},
	}, nil
}

// Start connects, showing a QR code in the terminal the first time.
// handler receives direct messages; onFirstOnline runs once after the first connection.
func (c *Client) Start(ctx context.Context, handler func(Incoming), onFirstOnline func()) error {
	c.handler = handler
	c.onFirstOnline = onFirstOnline
	c.cli.AddEventHandler(c.onEvent)

	if c.cli.Store.ID != nil {
		return c.connectWithRetry(ctx)
	}
	qr, err := c.cli.GetQRChannel(ctx)
	if err != nil {
		return err
	}
	if err := c.cli.Connect(); err != nil {
		return err
	}
	opened := false
	for item := range qr {
		switch item.Event {
		case "code":
			c.state("waiting_qr")
			fmt.Println("\nScan with WhatsApp on Mark's phone (Settings → Linked devices → Link a device):")
			qrterminal.GenerateHalfBlock(item.Code, qrterminal.L, os.Stdout)
			if c.QRPage != nil {
				if err := c.QRPage.Show(item.Code, "En el teléfono del número de Mark: WhatsApp → Dispositivos vinculados → Vincular un dispositivo, y escanea este código. Se actualiza solo."); err != nil {
					c.log.Error("qr page", "err", err)
				} else if !opened && c.OpenPage != nil {
					opened = true
					_ = c.OpenPage(c.QRPage.HTMLPath())
				}
			}
		case "success":
			c.log.Info("whatsapp linked")
			if c.QRPage != nil {
				_ = c.QRPage.Done("✅ WhatsApp vinculado a Mark")
			}
			return nil
		default:
			return fmt.Errorf("whatsapp login failed: %s %v", item.Event, item.Error)
		}
	}
	return nil
}

// connectWithRetry keeps trying the first connection (e.g. network not up yet at
// logon). After that, whatsmeow reconnects by itself.
func (c *Client) connectWithRetry(ctx context.Context) error {
	delay := 5 * time.Second
	for {
		err := c.cli.Connect()
		if err == nil {
			return nil
		}
		c.log.Warn("whatsapp connect failed, retrying", "err", err, "in", delay)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		if delay < time.Minute {
			delay *= 2
		}
	}
}

// Close disconnects and closes the device store.
func (c *Client) Close() {
	c.cli.Disconnect()
	_ = c.db.Close()
}

func (c *Client) ownerChat() types.JID {
	c.ownerMu.RLock()
	defer c.ownerMu.RUnlock()
	return c.ownerJID
}

// resolveOwner asks WhatsApp for the owner's canonical JID (Mexico: 52 vs 521, LIDs…).
func (c *Client) resolveOwner(ctx context.Context) {
	resp, err := c.cli.IsOnWhatsApp(ctx, []string{"+" + c.owner.User})
	if err != nil || len(resp) == 0 || !resp[0].IsIn {
		c.log.Warn("could not confirm the owner's number on WhatsApp", "phone", c.owner.User, "err", err)
		return
	}
	c.ownerMu.Lock()
	c.ownerJID = resp[0].JID.ToNonAD()
	c.ownerMu.Unlock()
	c.log.Info("owner resolved", "jid", resp[0].JID.String())
}

// Send sends a text message to the owner.
func (c *Client) Send(ctx context.Context, text string) error {
	_, err := c.cli.SendMessage(ctx, c.ownerChat(), &waE2E.Message{Conversation: proto.String(text)})
	return err
}

// SendTo sends a text message to any phone number (digits with country code). The
// number is resolved with WhatsApp first, so 52 / 521 style differences don't matter.
func (c *Client) SendTo(ctx context.Context, phone, text string) error {
	to := types.NewJID(phone, types.DefaultUserServer)
	resp, err := c.cli.IsOnWhatsApp(ctx, []string{"+" + phone})
	if err == nil && len(resp) > 0 {
		if !resp[0].IsIn {
			return fmt.Errorf("+%s is not on WhatsApp", phone)
		}
		to = resp[0].JID.ToNonAD()
	}
	_, err = c.cli.SendMessage(ctx, to, &waE2E.Message{Conversation: proto.String(text)})
	return err
}

// jidFor resolves a phone number with WhatsApp (52 / 521 style differences).
func (c *Client) jidFor(ctx context.Context, phone string) (types.JID, error) {
	to := types.NewJID(phone, types.DefaultUserServer)
	resp, err := c.cli.IsOnWhatsApp(ctx, []string{"+" + phone})
	if err == nil && len(resp) > 0 {
		if !resp[0].IsIn {
			return to, fmt.Errorf("+%s is not on WhatsApp", phone)
		}
		to = resp[0].JID.ToNonAD()
	}
	return to, nil
}

// SendImageTo sends a PNG or JPEG to any phone number and returns the chat and
// message id, so the message can be deleted for everyone later (Revoke).
func (c *Client) SendImageTo(ctx context.Context, phone, path, caption string) (string, string, error) {
	to, err := c.jidFor(ctx, phone)
	if err != nil {
		return "", "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	mimeType := http.DetectContentType(data)
	if mimeType != "image/png" && mimeType != "image/jpeg" {
		return "", "", fmt.Errorf("%s is not a PNG or JPEG image", filepath.Base(path))
	}
	up, err := c.cli.Upload(ctx, data, whatsmeow.MediaImage)
	if err != nil {
		return "", "", err
	}
	resp, err := c.cli.SendMessage(ctx, to, &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Caption: proto.String(caption), Mimetype: proto.String(mimeType),
		URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
		FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
	}})
	if err != nil {
		return "", "", err
	}
	return to.String(), resp.ID, nil
}

// SendTextTo sends a text to any phone number and returns the chat and message
// id, so it can be deleted for everyone later (Revoke).
func (c *Client) SendTextTo(ctx context.Context, phone, text string) (string, string, error) {
	to, err := c.jidFor(ctx, phone)
	if err != nil {
		return "", "", err
	}
	resp, err := c.cli.SendMessage(ctx, to, &waE2E.Message{Conversation: proto.String(text)})
	if err != nil {
		return "", "", err
	}
	return to.String(), resp.ID, nil
}

// Revoke deletes one of Mark's messages for everyone in that chat. WhatsApp allows
// it for about two and a half days after sending.
func (c *Client) Revoke(ctx context.Context, chat, id string) error {
	jid, err := types.ParseJID(chat)
	if err != nil {
		return err
	}
	_, err = c.cli.SendMessage(ctx, jid, c.cli.BuildRevoke(jid, types.EmptyJID, id))
	return err
}

// SetTyping shows or hides "typing…" in the owner's chat.
func (c *Client) SetTyping(ctx context.Context, typing bool) error {
	state := types.ChatPresencePaused
	if typing {
		state = types.ChatPresenceComposing
		// WhatsApp only shows the bubble while Mark is "available", and it drops that
		// on its own (Mark's phone going idle, a reconnect). Renew it now and then.
		c.availMu.Lock()
		stale := time.Since(c.availAt) > time.Minute
		c.availMu.Unlock()
		if stale {
			if err := c.cli.SendPresence(ctx, types.PresenceAvailable); err != nil {
				c.log.Warn("set presence available", "err", err)
			} else {
				c.availMu.Lock()
				c.availAt = time.Now()
				c.availMu.Unlock()
			}
		}
	}
	return c.cli.SendChatPresence(ctx, c.ownerChat(), state, "")
}

// SendPoll sends a single-choice poll to the owner and returns its message ID.
func (c *Client) SendPoll(ctx context.Context, question string, options []string) (string, error) {
	msg := c.cli.BuildPollCreation(question, options, 1)
	resp, err := c.cli.SendMessage(ctx, c.ownerChat(), msg)
	if err != nil {
		return "", err
	}
	c.pollMu.Lock()
	c.polls[resp.ID] = options
	c.pollMu.Unlock()
	return resp.ID, nil
}

type mediaKind int

const (
	asDocument mediaKind = iota
	asImage
	asVoice
)

// sendAs picks how WhatsApp should carry a file. Only JPEG and PNG render as photos;
// WebP, GIF, HEIC, SVG… are accepted by the server but never shown, so they go as documents.
func sendAs(mimeType, path string) mediaKind {
	base := strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0])
	switch {
	case base == "image/jpeg" || base == "image/png":
		return asImage
	case strings.EqualFold(filepath.Ext(path), ".ogg"):
		return asVoice
	}
	return asDocument
}

// SendFile sends a file to the owner: JPEG/PNG as photos, .ogg as a voice note, the rest as documents.
func (c *Client) SendFile(ctx context.Context, path, caption string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	var msg *waE2E.Message
	switch sendAs(mimeType, path) {
	case asImage:
		up, err := c.cli.Upload(ctx, data, whatsmeow.MediaImage)
		if err != nil {
			return err
		}
		msg = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			Caption: proto.String(caption), Mimetype: proto.String(mimeType),
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
		}}
	case asVoice:
		up, err := c.cli.Upload(ctx, data, whatsmeow.MediaAudio)
		if err != nil {
			return err
		}
		msg = &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
			PTT: proto.Bool(true), Mimetype: proto.String("audio/ogg; codecs=opus"),
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
		}}
	default:
		up, err := c.cli.Upload(ctx, data, whatsmeow.MediaDocument)
		if err != nil {
			return err
		}
		name := filepath.Base(path)
		msg = &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			Caption: proto.String(caption), Mimetype: proto.String(mimeType),
			FileName: proto.String(name), Title: proto.String(name),
			URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath), MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength),
		}}
	}
	_, err = c.cli.SendMessage(ctx, c.ownerChat(), msg)
	return err
}

func (c *Client) onEvent(evt any) {
	switch v := evt.(type) {
	case *events.Message:
		c.onMessage(v)
	case *events.Connected:
		c.log.Info("whatsapp connected")
		c.state("connected")
		// Presence "available" is required for typing indicators to show.
		if err := c.cli.SendPresence(context.Background(), types.PresenceAvailable); err != nil {
			c.log.Warn("set presence available", "err", err)
		} else {
			c.availMu.Lock()
			c.availAt = time.Now()
			c.availMu.Unlock()
		}
		c.onlineOnce.Do(func() {
			go func() {
				c.resolveOwner(context.Background())
				if c.onFirstOnline != nil {
					c.onFirstOnline()
				}
			}()
		})
	case *events.Picture:
		if c.OnPicture != nil {
			go func() {
				if phone := c.phoneOfJID(context.Background(), v.JID); phone != "" {
					c.OnPicture(phone)
				}
			}()
		}
	case *events.Disconnected:
		c.log.Warn("whatsapp disconnected; whatsmeow will reconnect")
		c.state("disconnected")
	case *events.LoggedOut:
		c.state("logged_out")
		c.log.Error("whatsapp logged out: delete whatsapp.db in the data dir and restart to link again", "reason", v.Reason)
	}
}

func (c *Client) state(s string) {
	if c.OnState != nil {
		c.OnState(s)
	}
}

func (c *Client) onMessage(v *events.Message) {
	ctx := context.Background()
	src := v.Info.MessageSource
	if src.IsFromMe || src.IsGroup || src.Chat.Server == types.BroadcastServer {
		return
	}
	in := Incoming{
		ID: v.Info.ID, Chat: v.Info.Chat.String(), Time: v.Info.Timestamp, FromName: v.Info.PushName,
		Owner: c.matchOwner(ctx, src.Sender) || c.matchOwner(ctx, src.SenderAlt),
		From:  c.phoneOf(ctx, src),
	}
	if age := time.Since(v.Info.Timestamp); age > c.maxAge {
		c.log.Warn("stale message not executed", "age", age.Round(time.Second), "owner", in.Owner)
		if in.Owner && c.OnStale != nil {
			in.Kind, in.Text = KindText, v.Message.GetConversation()
			if in.Text == "" {
				in.Text = v.Message.GetExtendedTextMessage().GetText()
			}
			c.OnStale(in)
		}
		return
	}

	msg := v.Message
	var media whatsmeow.DownloadableMessage
	switch {
	case msg.GetConversation() != "":
		in.Kind, in.Text = KindText, msg.GetConversation()
	case msg.GetExtendedTextMessage().GetText() != "":
		in.Kind, in.Text = KindText, msg.GetExtendedTextMessage().GetText()
	case msg.GetImageMessage() != nil:
		m := msg.GetImageMessage()
		in.Kind, in.Text, in.MimeType, media = KindImage, m.GetCaption(), m.GetMimetype(), m
	case msg.GetDocumentMessage() != nil:
		m := msg.GetDocumentMessage()
		in.Kind, in.Text, in.MimeType, in.FileName, media = KindDocument, m.GetCaption(), m.GetMimetype(), m.GetFileName(), m
	case msg.GetAudioMessage() != nil:
		m := msg.GetAudioMessage()
		in.Kind, in.MimeType, media = KindAudio, m.GetMimetype(), m
	case msg.GetVideoMessage() != nil:
		m := msg.GetVideoMessage()
		in.Kind, in.Text, in.MimeType, media = KindVideo, m.GetCaption(), m.GetMimetype(), m
	case msg.GetPollUpdateMessage() != nil:
		if !in.Owner {
			return
		}
		in.Kind = KindPollVote
		in.PollID = msg.GetPollUpdateMessage().GetPollCreationMessageKey().GetID()
		vote, err := c.cli.DecryptPollVote(ctx, v)
		if err != nil {
			c.log.Error("decrypt poll vote", "err", err)
			return
		}
		in.Selected = c.optionNames(in.PollID, vote.GetSelectedOptions())
	case msg.GetStickerMessage() != nil:
		m := msg.GetStickerMessage()
		in.Kind, in.MimeType, in.Animated, media = KindSticker, m.GetMimetype(), m.GetIsAnimated(), m
	case msg.GetContactMessage() != nil, msg.GetLocationMessage() != nil:
		in.Kind = KindOther
	default:
		return // reactions, edits, protocol messages…
	}

	if in.Owner {
		_ = c.cli.MarkRead(ctx, []types.MessageID{v.Info.ID}, time.Now(), v.Info.Chat, v.Info.Sender)
		if media != nil {
			path, err := c.save(ctx, media, in)
			if err != nil {
				c.log.Error("download media", "err", err)
				in.Kind = KindOther
			} else {
				in.Path = path
			}
		}
	}
	if c.handler != nil {
		c.handler(in)
	}
}

func (c *Client) save(ctx context.Context, media whatsmeow.DownloadableMessage, in Incoming) (string, error) {
	data, err := c.cli.Download(ctx, media)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(c.inbox, time.Now().Format("2006-01-02"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := in.ID + extensionFor(in.MimeType, in.FileName)
	if in.FileName != "" {
		name = in.ID + "-" + sanitize(in.FileName)
	}
	path := filepath.Join(dir, name)
	return path, os.WriteFile(path, data, 0o600)
}

func extensionFor(mimeType, fileName string) string {
	if ext := filepath.Ext(fileName); ext != "" {
		return ext
	}
	base := strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0])
	switch base {
	case "audio/ogg":
		return ".ogg"
	case "image/jpeg":
		return ".jpg"
	}
	if exts, _ := mime.ExtensionsByType(base); len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}

func sanitize(name string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, filepath.Base(name))
}

func (c *Client) optionNames(pollID string, hashes [][]byte) []string {
	c.pollMu.Lock()
	options := c.polls[pollID]
	c.pollMu.Unlock()
	known := whatsmeow.HashPollOptions(options)
	var out []string
	for _, h := range hashes {
		for i, k := range known {
			if bytes.Equal(h, k) {
				out = append(out, options[i])
			}
		}
	}
	return out
}

func (c *Client) matchOwner(ctx context.Context, jid types.JID) bool {
	p := c.phoneOfJID(ctx, jid)
	return p != "" && (canonicalPhone(p) == canonicalPhone(c.owner.User) || p == c.ownerChat().User)
}

func canonicalPhone(p string) string { return config.CanonicalPhone(p) }

func (c *Client) phoneOf(ctx context.Context, src types.MessageSource) string {
	if p := c.phoneOfJID(ctx, src.Sender); p != "" {
		return p
	}
	return c.phoneOfJID(ctx, src.SenderAlt)
}

// phoneOfJID resolves a phone-number or LID address to the phone number.
func (c *Client) phoneOfJID(ctx context.Context, jid types.JID) string {
	switch jid.Server {
	case types.DefaultUserServer:
		return jid.User
	case types.HiddenUserServer:
		pn, err := c.cli.Store.LIDs.GetPNForLID(ctx, jid.ToNonAD())
		if err == nil && !pn.IsEmpty() {
			return pn.User
		}
	}
	return ""
}

// DeleteForMe removes a message someone sent from Mark's side of the chat (Mark's
// phone and linked devices); it stays in theirs, since only they can delete it there.
func (c *Client) DeleteForMe(ctx context.Context, chat, id string, sent time.Time) error {
	jid, err := types.ParseJID(chat)
	if err != nil {
		return err
	}
	ts := sent.Unix()
	return c.cli.SendAppState(ctx, appstate.PatchInfo{
		Type: appstate.WAPatchRegularHigh,
		Mutations: []appstate.MutationInfo{{
			Index:   []string{appstate.IndexDeleteMessageForMe, jid.String(), id, "0", "0"},
			Version: 3,
			Value: &waSyncAction.SyncActionValue{DeleteMessageForMeAction: &waSyncAction.DeleteMessageForMeAction{
				DeleteMedia: proto.Bool(true), MessageTimestamp: &ts,
			}},
		}},
	})
}

// ErrNoPicture: the person has no profile picture, or doesn't show it to Mark's number.
var ErrNoPicture = errors.New("no profile picture visible")

// ProfilePicture downloads someone's profile picture. With the id of the one
// already saved, it returns (nil, that id, nil) when it hasn't changed.
func (c *Client) ProfilePicture(ctx context.Context, phone, existingID string) ([]byte, string, error) {
	if !c.cli.IsConnected() {
		return nil, "", ErrNotConnected
	}
	jid, err := c.jidFor(ctx, phone)
	if err != nil {
		return nil, "", err
	}
	info, err := c.cli.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{ExistingID: existingID})
	switch {
	case errors.Is(err, whatsmeow.ErrProfilePictureNotSet), errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized):
		return nil, "", ErrNoPicture
	case err != nil:
		return nil, "", err
	case info == nil:
		return nil, existingID, nil // unchanged
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("profile picture: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return nil, "", err
	}
	return data, info.ID, nil
}

// ErrNotConnected is returned when sending before WhatsApp connects.
var ErrNotConnected = errors.New("whatsapp not connected")
