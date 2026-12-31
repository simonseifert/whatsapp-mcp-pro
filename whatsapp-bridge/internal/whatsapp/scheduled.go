package whatsapp

import (
	"errors"
	"time"

	"whatsapp-bridge/internal/database"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	waWeb "go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func isScheduledEnvelope(msg *waE2E.Message) bool {
	return msg.GetConditionalRevealMessage() != nil
}

// holdScheduled keeps a scheduled message until its key arrives, or stores it
// at once when the key is already here. Nothing shows before it is due.
func (c *Client) holdScheduled(store *database.MessageStore, webhookManager interface{}, msg *events.Message, fromHistory bool) {
	env := msg.Message.GetConditionalRevealMessage()
	if env.GetRevealKeyID() == "" {
		c.logger.Warnf("Scheduled message %s names no key", msg.Info.ID)
		return
	}
	raw, err := proto.Marshal(env)
	if err != nil {
		c.logger.Warnf("Failed to keep scheduled message %s: %v", msg.Info.ID, err)
		return
	}
	m := database.ScheduledMessage{
		ChatJID:     msg.Info.Chat.ToNonAD().String(),
		MessageID:   msg.Info.ID,
		Sender:      msg.Info.Sender.ToNonAD().String(),
		PushName:    msg.Info.PushName,
		IsFromMe:    msg.Info.IsFromMe,
		KeyID:       env.GetRevealKeyID(),
		Envelope:    raw,
		CreatedAt:   msg.Info.Timestamp,
		FromHistory: fromHistory,
	}
	if !msg.Info.SenderAlt.IsEmpty() {
		m.SenderAlt = msg.Info.SenderAlt.ToNonAD().String()
	}
	if err := store.AddScheduledMessage(m); err != nil {
		c.logger.Warnf("Failed to keep scheduled message %s: %v", msg.Info.ID, err)
		return
	}
	// A message delivered after it was due brings its key along.
	if meta := msg.Info.MsgMetaInfo.ScheduledMessage; meta != nil && meta.RevealKeyID == m.KeyID && len(meta.RevealKey) == 32 {
		if err := store.AddScheduledKey(database.ScheduledKey{KeyID: m.KeyID, Key: meta.RevealKey, ScheduledAt: meta.ScheduledTimestamp}); err != nil {
			c.logger.Warnf("Failed to keep the key of scheduled message %s: %v", msg.Info.ID, err)
		}
	}
	c.openScheduled(store, webhookManager, m.KeyID)
}

// HandleScheduledReveal takes the key WhatsApp sends when a message is due.
func (c *Client) HandleScheduledReveal(store *database.MessageStore, webhookManager interface{}, evt *events.ScheduledMessageReveal) {
	at := evt.ScheduledTimestamp.Time
	if at.Unix() <= 0 {
		at = time.Now()
	}
	if err := store.AddScheduledKey(database.ScheduledKey{KeyID: evt.RevealKeyID, Key: evt.RevealKey, ScheduledAt: at}); err != nil {
		c.logger.Warnf("Failed to keep a scheduled message key: %v", err)
		return
	}
	c.openScheduled(store, webhookManager, evt.RevealKeyID)
}

// openScheduled stores every waiting message a known key opens. Chat, sender
// and ID come from the message as it was delivered; the key only decrypts, and
// the encryption is authenticated, so a wrong key opens nothing.
func (c *Client) openScheduled(store *database.MessageStore, webhookManager interface{}, keyID string) {
	c.scheduledMu.Lock()
	defer c.scheduledMu.Unlock()
	msgs, keys, err := store.ScheduledByKey(keyID)
	if err != nil {
		c.logger.Warnf("Failed to read scheduled messages: %v", err)
		return
	}
	for _, m := range msgs {
		if notify := c.openOne(store, webhookManager, m, keys); notify != nil {
			notify()
		}
	}
}

// openOne stores one waiting message and forgets its encrypted copy. It returns
// the webhook to fire, only once both are done, so a retry never fires it twice.
//
// A sender decides what is inside, and the retry runs outside whatsmeow's own
// panic guard. A message that panics is dropped, or it would stop the bridge
// again at every retry.
func (c *Client) openOne(store *database.MessageStore, webhookManager interface{}, m database.ScheduledMessage, keys []database.ScheduledKey) (notify func()) {
	var used database.ScheduledKey
	defer func() {
		if r := recover(); r != nil {
			c.logger.Errorf("Dropped scheduled message %s: reading it panicked: %v", m.MessageID, r)
			notify = nil
			if err := store.FinishScheduled(m, used); err != nil {
				c.logger.Warnf("Failed to drop scheduled message %s: %v", m.MessageID, err)
			}
		}
	}()
	if m.FromHistory {
		webhookManager = nil // history is not news, on a retry either
	}
	var env waE2E.ConditionalRevealMessage
	if err := proto.Unmarshal(m.Envelope, &env); err != nil {
		c.logger.Warnf("Scheduled message %s is damaged: %v", m.MessageID, err)
		return nil
	}
	for _, k := range keys {
		inner, err := whatsmeow.DecryptConditionalRevealMessage(&env, k.Key)
		if err != nil {
			c.logger.Warnf("Scheduled message %s: its key did not open it: %v", m.MessageID, err)
			continue
		}
		used = k
		if evt, ok := scheduledEvent(m, k, inner); !ok {
			c.logger.Warnf("Ignored scheduled message %s: it does not hold a new message", m.MessageID)
		} else if notify, err = c.handleMessage(store, webhookManager, evt); err != nil && !errors.Is(err, database.ErrMessageIDReuse) {
			return nil // both parts stay for RetryScheduled; storing twice is harmless
		}
		if err := store.FinishScheduled(m, k); err != nil {
			c.logger.Warnf("Failed to finish scheduled message %s: %v", m.MessageID, err)
			return nil
		}
		return notify
	}
	return nil
}

// RetryScheduled opens messages whose key is here but which could not be stored
// the first time, because the database failed or the bridge stopped in between.
func (c *Client) RetryScheduled(store *database.MessageStore, webhookManager interface{}) {
	ids, err := store.ScheduledReady()
	if err != nil {
		c.logger.Warnf("Failed to read scheduled messages: %v", err)
	}
	for _, id := range ids {
		c.openScheduled(store, webhookManager, id)
	}
}

// scheduledEvent rebuilds the message event, dated when it was due. Only a new
// message counts: an edit, a revoke or another envelope inside is refused.
func scheduledEvent(m database.ScheduledMessage, k database.ScheduledKey, inner *waE2E.Message) (*events.Message, bool) {
	chat, err := types.ParseJID(m.ChatJID)
	if err != nil {
		return nil, false
	}
	sender, err := types.ParseJID(m.Sender)
	if err != nil {
		return nil, false
	}
	alt, _ := types.ParseJID(m.SenderAlt)
	evt := (&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat: chat, Sender: sender, SenderAlt: alt, IsFromMe: m.IsFromMe, IsGroup: chat.Server == types.GroupServer,
			},
			ID: m.MessageID, PushName: m.PushName, Timestamp: k.ScheduledAt,
		},
		RawMessage: inner,
	}).UnwrapRaw()
	if evt.IsEdit || evt.Message.GetProtocolMessage() != nil || evt.Message.GetCallLogMesssage() != nil || isScheduledEnvelope(evt.Message) {
		return nil, false
	}
	return evt, true
}

// cancelScheduled drops a waiting message when its sender cancels or deletes
// it. True means the event was only about that and needs nothing else.
func (c *Client) cancelScheduled(store *database.MessageStore, msg *events.Message, sender string) bool {
	pm := msg.Message.GetProtocolMessage()
	unschedule := pm.GetType() == waE2E.ProtocolMessage_MESSAGE_UNSCHEDULE
	if pm == nil || (!unschedule && pm.GetType() != waE2E.ProtocolMessage_REVOKE) {
		return false
	}
	forms := append([]string{sender}, c.messageActor(msg, sender).Forms...)
	if _, err := store.CancelScheduled(pm.GetKey().GetID(), c.chatCandidates(msg.Info.Chat), forms); err != nil {
		c.logger.Warnf("Failed to cancel scheduled message %s: %v", pm.GetKey().GetID(), err)
	}
	return unschedule
}

// holdHistoryScheduled is holdScheduled for a history-sync entry. It fires no
// webhook: history is not news.
func (c *Client) holdHistoryScheduled(store *database.MessageStore, chat types.JID, sender string, isFromMe bool, wmi *waWeb.WebMessageInfo, body *waE2E.Message) {
	from, err := types.ParseJID(sender)
	if err != nil {
		return
	}
	c.holdScheduled(store, nil, &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: from, IsFromMe: isFromMe, IsGroup: chat.Server == types.GroupServer},
			ID:            wmi.GetKey().GetID(),
			Timestamp:     time.Unix(int64(wmi.GetMessageTimestamp()), 0),
		},
		Message: body,
	}, true)
}
