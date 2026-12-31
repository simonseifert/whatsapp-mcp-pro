package whatsapp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"whatsapp-bridge/internal/database"
	"whatsapp-bridge/internal/mediastore"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	waWeb "go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// isPhoneNumber matches strings that look like raw phone numbers (no real name).
var isPhoneNumber = regexp.MustCompile(`^\+?\d{5,15}$`).MatchString

// GetChatName determines the appropriate name for a chat based on JID and other info
func (c *Client) GetChatName(messageStore *database.MessageStore, jid types.JID, chatJID string, conversation interface{}, sender string) string {
	// First, check if chat already exists in database with a non-phone-number name
	var existingName string
	err := messageStore.GetDB().QueryRow("SELECT name FROM chats WHERE jid = ?", chatJID).Scan(&existingName)
	if err == nil && existingName != "" && !isPhoneNumber(existingName) {
		// Chat exists with a real name, use that
		c.logger.Debugf("Using existing chat name for %s", chatJID)
		return existingName
	}

	// Need to determine chat name
	var name string

	if jid.Server == "g.us" {
		// This is a group chat
		c.logger.Infof("Getting name for group: %s", chatJID)

		// Use conversation data if provided (from history sync)
		if conversation != nil {
			// Extract name from conversation if available
			// This uses type assertions to handle different possible types
			var displayName, convName *string
			// Try to extract the fields we care about regardless of the exact type
			v := reflect.ValueOf(conversation)
			if v.Kind() == reflect.Pointer && !v.IsNil() {
				v = v.Elem()

				// Try to find DisplayName field
				if displayNameField := v.FieldByName("DisplayName"); displayNameField.IsValid() && displayNameField.Kind() == reflect.Pointer && !displayNameField.IsNil() {
					dn := displayNameField.Elem().String()
					displayName = &dn
				}

				// Try to find Name field
				if nameField := v.FieldByName("Name"); nameField.IsValid() && nameField.Kind() == reflect.Pointer && !nameField.IsNil() {
					n := nameField.Elem().String()
					convName = &n
				}
			}

			// Use the name we found
			if displayName != nil && *displayName != "" {
				name = *displayName
			} else if convName != nil && *convName != "" {
				name = *convName
			}
		}

		// If we didn't get a name, try group info
		if name == "" {
			groupInfo, err := c.cachedGroupInfo(context.Background(), jid)
			if err == nil && groupInfo.Name != "" {
				name = groupInfo.Name
			} else {
				// Fallback name for groups
				name = fmt.Sprintf("Group %s", jid.User)
			}
		}

		c.logger.Debugf("Resolved the group name of %s", chatJID)
	} else {
		// This is an individual contact
		c.logger.Infof("Getting name for contact: %s", chatJID)

		// Use priority fallback: FullName > PushName > FirstName > BusinessName
		contact, err := c.Store.Contacts.GetContact(context.Background(), jid)
		if err == nil && contact.Found {
			if contact.FullName != "" {
				name = contact.FullName
			} else if contact.PushName != "" {
				name = contact.PushName
			} else if contact.FirstName != "" {
				name = contact.FirstName
			} else if contact.BusinessName != "" {
				name = contact.BusinessName
			}
		}
		if name == "" {
			if sender != "" {
				// Fallback to sender
				name = sender
			} else {
				// Last fallback to JID
				name = jid.User
			}
		}

		c.logger.Debugf("Resolved the contact name of %s", chatJID)
	}

	return name
}

// NormalizeChatJID collapses a one-to-one chat onto a single stable identity.
//
// WhatsApp is migrating users to hidden "@lid" JIDs, and delivers the same
// conversation under either the LID or the phone-number JID depending on route.
// Storing whatever arrived splits one contact into two chat rows: messages land
// in one, replies in the other, and anything keyed on chat_jid (search, recall,
// per-chat automation) silently sees half the conversation.
//
// Groups are left alone — "@g.us" JIDs are already stable.
func (c *Client) NormalizeChatJID(chat types.JID) types.JID {
	if chat.Server != types.HiddenUserServer {
		return chat
	}
	resolved, err := c.Store.GetAltJID(context.Background(), chat)
	if err != nil || resolved.IsEmpty() {
		return chat // no mapping known yet; keep the LID rather than lose the message
	}
	return resolved.ToNonAD()
}

// HandleMessage processes regular incoming messages with media support and webhook processing
func (c *Client) HandleMessage(messageStore *database.MessageStore, webhookManager interface{}, msg *events.Message) {
	notify, _ := c.handleMessage(messageStore, webhookManager, msg) // the error is already logged
	if notify != nil {
		notify()
	}
}

// handleMessage does all of HandleMessage except firing the webhook, which it
// returns (nil when there is none), and reports when the row was not stored.
func (c *Client) handleMessage(messageStore *database.MessageStore, webhookManager interface{}, msg *events.Message) (notify func(), err error) {
	// Message IDs are chosen by the sending client. Real ones are uppercase
	// hex; one carrying the importer's prefix can only be an attempt to land
	// on an imported row (the upsert would overwrite it) or to pass as one.
	if database.IsImportedMessageID(msg.Info.ID) {
		c.logger.Warnf("Dropping message %s in %s from %s: its ID mimics an imported row", msg.Info.ID, msg.Info.Chat, msg.Info.Sender)
		return nil, nil
	}
	// Save message to database
	chatJID := c.NormalizeChatJID(msg.Info.Chat).String()
	sender := StoredSender(msg.Info.Sender)
	// Names fall back to the bare number, as before; only the sender column
	// needs the full JID.
	senderUser := msg.Info.Sender.User

	if isScheduledEnvelope(msg.Message) {
		c.holdScheduled(messageStore, webhookManager, msg, false)
		return nil, nil
	}
	if c.cancelScheduled(messageStore, msg, sender) {
		return nil, nil
	}

	// Edits and revokes change an earlier message instead of adding one. Handled
	// before StoreChat so they don't count as new activity in the chat.
	if ch := classifyChange(msg); ch.Kind != changeNone &&
		!newsletterEditOfUnstored(messageStore, msg, ch, c.chatCandidates(msg.Info.Chat)) {
		c.handleChange(messageStore, webhookManager, msg, ch, sender)
		return nil, nil
	}

	// The phone tells its companions about each call with a call-log message.
	// It has no text and belongs in the call log, not the chat. Only the user's
	// own phone writes these: one from anyone else is a forgery meant to plant
	// or rewrite a call, and is dropped.
	if logMsg := msg.Message.GetCallLogMesssage(); logMsg != nil {
		if msg.Info.IsFromMe {
			c.recordCallLog(messageStore, callLogEvent(logMsg, msg.Info.ID, chatJID, msg.Info.Timestamp, database.SourceLive))
		} else {
			c.logger.Warnf("Ignored call-log message %s in %s from %s: not from an own device", msg.Info.ID, chatJID, sender)
		}
		return nil, nil
	}

	// The sender's other identities (SenderAlt, whatsmeow's LID map), so the
	// phone and LID forms of one person are one author for the ID-reuse guard.
	senderForms := c.messageActor(msg, sender).Forms
	// An ID already stored for someone else is a spoof attempt (the store keys
	// on id + chat, WhatsApp on chat + sender + id). Only the overwrite is
	// refused: the stored row stays as it is and the poll options below are
	// not touched, but the event is still processed (chat row, webhooks), so a
	// real message whose sender could not be linked is never lost.
	idReused := messageStore.MessageIDReused(msg.Info.ID, chatJID, sender, msg.Info.IsFromMe, senderForms...)

	// Get appropriate chat name (pass nil for conversation since we don't have one for regular messages)
	name := c.GetChatName(messageStore, msg.Info.Chat, chatJID, nil, senderUser)

	// Update chat in database with the message timestamp (keeps last message time updated)
	err = messageStore.StoreChat(chatJID, name, msg.Info.Timestamp)
	if err != nil {
		c.logger.Warnf("Failed to store chat: %v", err)
	}

	// Extract text content
	// A reaction is also stored against the message it targets, under the
	// canonical reactor (LID and phone forms of one person share a row). The
	// "[Reaction: X]" row below is kept so existing tools see no change.
	if r, ok := reactionFromMessage(chatJID, c.reactorSender(msg.Info.Sender, msg.Info.SenderAlt), msg); ok && !idReused {
		if database.IsImportedMessageID(r.TargetID) {
			c.logger.Warnf("Ignoring reaction %s in %s: it targets an imported ID", msg.Info.ID, chatJID)
		} else if err := messageStore.StoreReaction(r); err != nil {
			c.logger.Warnf("Failed to store reaction %s: %v", msg.Info.ID, err)
		}
	}

	content := ExtractTextContent(msg.Message)

	// A poll creation message needs its option list persisted locally, independent of anything
	// whatsmeow itself stores: a later vote only ever carries SHA-256 hashes of the selected
	// option text, never the text, so resolving a vote to something readable requires knowing
	// the original options. This covers polls WE create too — CreatePoll sends but does not see
	// its own message come back as an event, so it stores this itself (see messages.go).
	if !idReused {
		c.storePoll(messageStore, msg.Info.ID, chatJID, msg.Message)
	}

	// A poll vote arrives as its own message wrapping a PollUpdateMessage. ExtractTextContent
	// has no case for it (by design — decrypting it needs the live client and local poll-option
	// state, not just the protobuf), so without this it silently has no content and no media and
	// gets dropped a few lines down, with nothing in the store or the logs to show it happened.
	if msg.Message.GetPollUpdateMessage() != nil && !idReused {
		// The vote is recorded either way, but words sent along with it stay.
		if vote := c.resolvePollVoteContent(messageStore, msg); content == "" {
			content = vote
		}
	}

	// Extract media info
	mediaType, filename, url, directPath, mediaKey, fileSHA256, fileEncSHA256, fileLength := ExtractMediaInfo(msg.Message)

	// Nothing readable: show that something came, unless it is a kind nobody sees.
	if content == "" && mediaType == "" {
		if content = c.placeholderFor(msg.Info.Chat, msg.Info.ID, msg.Message); content == "" {
			return nil, nil
		}
		// The webhook reads the text from the message.
		shown := *msg
		shown.Message = &waE2E.Message{Conversation: &content}
		msg = &shown
	}

	// Get sender name (PushName from WhatsApp)
	senderName := msg.Info.PushName
	if senderName == "" {
		senderName = senderUser
	}

	// Store message in database
	err = messageStore.StoreMessageForms(
		senderForms,
		msg.Info.ID,
		chatJID,
		sender,
		senderName,
		content,
		msg.Info.Timestamp,
		msg.Info.IsFromMe,
		mediaType,
		filename,
		url,
		directPath,
		mediaKey,
		fileSHA256,
		fileEncSHA256,
		fileLength,
	)

	if err != nil {
		c.logger.Warnf("Failed to store message: %v", err)
	} else {
		c.storeReplyContext(messageStore, msg.Info.ID, chatJID, ExtractReplyContext(msg.Message))
	}

	// Auto-download media while CDN URL is still fresh
	// Not under a colliding ID: the saved file is keyed by it, and a spoofer's
	// media must never become, or be served as, the real message's file.
	if !idReused && autoDownloadChat(msg.Info.Chat) && mediaType != "" && (url != "" || directPath != "") {
		go c.autoDownloadMedia(msg.Info.ID, chatJID, mediaType, filename, url, directPath, mediaKey, fileSHA256, fileEncSHA256, fileLength)
	}

	// Process webhooks if manager is available
	if webhookManager != nil && idReused {
		// Delivered, but flagged: consumers see a message that reused a stored
		// ID under the sender as received, with "id_collision": true, and no
		// download URL (that would fetch the original's media).
		if wm, ok := webhookManager.(interface {
			ProcessCollidingMessage(client interface{}, msg *events.Message, chatName string)
		}); ok {
			notify = func() { wm.ProcessCollidingMessage(c, msg, name) }
		}
	} else if webhookManager != nil {
		// Cast to webhook manager and process message
		if wm, ok := webhookManager.(interface {
			ProcessMessage(client interface{}, msg *events.Message, chatName string)
		}); ok {
			notify = func() { wm.ProcessMessage(c, msg, name) }
		}
	}
	return notify, err
}

// HandleHistorySync processes history sync events
func (c *Client) HandleHistorySync(messageStore *database.MessageStore, historySync *events.HistorySync) {
	c.logger.Infof("Received history sync event with %d conversations", len(historySync.Data.Conversations))

	syncedCount := 0
	for _, conversation := range historySync.Data.Conversations {
		// Parse JID from the conversation
		if conversation.ID == nil {
			continue
		}

		chatJID := *conversation.ID

		// Try to parse the JID
		jid, err := types.ParseJID(chatJID)
		if err != nil {
			c.logger.Warnf("Failed to parse JID %s: %v", chatJID, err)
			continue
		}

		// Get appropriate chat name by passing the history sync conversation directly
		name := c.GetChatName(messageStore, jid, chatJID, conversation, "")

		// An on-demand sync is the phone answering one of our history requests,
		// even when the conversation holds no messages.
		if historySync.Data.GetSyncType() == waHistorySync.HistorySync_ON_DEMAND {
			noteBackfillAnswer(chatJID, c.NormalizeChatJID(jid).String())
		}

		messages := conversation.Messages
		if len(messages) > 0 {
			timestamp, ok := latestHistoryMessageTime(messages)
			if !ok {
				continue
			}
			if err := messageStore.StoreChat(chatJID, name, timestamp); err != nil {
				c.logger.Warnf("Failed to store chat: %v", err)
			}

			// Seed pinned, muted, archived and read state. Real events
			// (which carry a time) always win over these seeds. Only full
			// syncs describe every chat; partial ones (on-demand backfills)
			// leave most fields unset, which must not read as "all read".
			if seedsChatState(historySync.Data.GetSyncType()) {
				seed := chatSeedFromConversation(conversation, timestamp)
				if err := messageStore.SeedChatStateFromHistory(c.NormalizeChatJID(jid).String(), seed); err != nil {
					c.logger.Warnf("Failed to seed chat state for %s: %v", chatJID, err)
				}
			}

			// Store messages
			for _, msg := range messages {
				if msg == nil || msg.Message == nil {
					continue
				}
				// See HandleMessage: a sender-chosen ID must not reach an imported row.
				if database.IsImportedMessageID(msg.Message.GetKey().GetID()) {
					continue
				}

				// Edits, revokes and calls change or describe other things rather
				// than being messages themselves; see historyChange.
				if c.handleHistoryNonMessage(messageStore, chatJID, jid, msg.Message) {
					continue
				}

				// Reactions ride along on the message they target (and a
				// reaction can itself be a history message); store them even if
				// the message below ends up skipped for having no content.
				for _, r := range reactionsFromHistory(chatJID, msg.Message, c.historyReactorSender(jid)) {
					if err := messageStore.StoreReaction(r); err != nil {
						c.logger.Warnf("Failed to store history reaction on %s: %v", r.TargetID, err)
					}
				}

				// Live messages arrive without their envelopes (disappearing
				// chat, view once, document with a caption); history does not.
				var body *waE2E.Message
				viewOnce := false
				if evt := unwrapHistory(msg.Message); evt != nil {
					body, viewOnce = evt.Message, evt.IsViewOnce
				}

				sender, isFromMe := c.historyMessageSender(jid, msg.Message)

				if isScheduledEnvelope(body) {
					c.holdHistoryScheduled(messageStore, jid, sender, isFromMe, msg.Message, body)
					continue
				}

				// Extract text content
				content := ExtractTextContent(body)

				// Extract media info
				var mediaType, filename, url, directPath string
				var mediaKey, fileSHA256, fileEncSHA256 []byte
				var fileLength uint64

				mediaType, filename, url, directPath, mediaKey, fileSHA256, fileEncSHA256, fileLength = ExtractMediaInfo(body)
				if viewOnce && len(mediaKey) == 0 {
					// The phone keeps the key, so there is no picture to show.
					content, mediaType, filename, url, directPath = viewOnceText, "", "", "", ""
				}

				if content == "" && mediaType == "" {
					if content = c.placeholderFor(jid, msg.Message.GetKey().GetID(), body); content == "" {
						continue
					}
				}

				// Store message
				msgID := ""
				if msg.Message.Key != nil && msg.Message.Key.ID != nil {
					msgID = *msg.Message.Key.ID
				}

				// Get message timestamp
				ts2 := msg.Message.GetMessageTimestamp()
				if ts2 == 0 {
					continue
				}
				timestamp := time.Unix(int64(ts2), 0)

				// For history sync, use sender as senderName fallback (PushName not directly available)
				senderName := sender

				err = messageStore.StoreMessage(
					msgID,
					chatJID,
					sender,
					senderName,
					content,
					timestamp,
					isFromMe,
					mediaType,
					filename,
					url,
					directPath,
					mediaKey,
					fileSHA256,
					fileEncSHA256,
					fileLength,
				)
				if err != nil {
					c.logger.Warnf("Failed to store history message: %v", err)
				} else {
					syncedCount++
					c.storePoll(messageStore, msgID, chatJID, body)
					c.storeReplyContext(messageStore, msgID, chatJID, ExtractReplyContext(body))
					// Log successful message storage
					if mediaType != "" {
						c.logger.Debugf("Stored message: [%s] %s -> %s: [%s: %s] %s",
							timestamp.Format("2006-01-02 15:04:05"), sender, chatJID, mediaType, filename, content)
					} else {
						c.logger.Debugf("Stored message: [%s] %s -> %s: %s",
							timestamp.Format("2006-01-02 15:04:05"), sender, chatJID, content)
					}
				}
			}
		}
	}

	c.logger.Infof("History sync complete. Stored %d messages.", syncedCount)
}

func latestHistoryMessageTime(messages []*waHistorySync.HistorySyncMsg) (time.Time, bool) {
	var latest time.Time
	for _, msg := range messages {
		if msg == nil || msg.Message == nil {
			continue
		}
		ts := msg.Message.GetMessageTimestamp()
		if ts == 0 {
			continue
		}
		timestamp := time.Unix(int64(ts), 0)
		if latest.IsZero() || timestamp.After(latest) {
			latest = timestamp
		}
	}
	return latest, !latest.IsZero()
}

// historyMessageSender reads who sent a history message. In a group the sender
// is in the key or, in newer history syncs, only next to it; without either the
// group itself would be stored as the sender.
func (c *Client) historyMessageSender(chat types.JID, wmi *waWeb.WebMessageInfo) (string, bool) {
	key := wmi.GetKey()
	isFromMe := false
	if key != nil && key.FromMe != nil {
		isFromMe = *key.FromMe
	}
	participant := key.GetParticipant()
	if participant == "" {
		participant = wmi.GetParticipant()
	}
	if !isFromMe && participant != "" {
		// Participants can carry a device suffix; the sender column never does.
		if p, err := types.ParseJID(participant); err == nil && p.User != "" {
			return StoredSender(p), false
		}
		return participant, false
	}
	if isFromMe && c.Client != nil && c.Store != nil && c.Store.ID != nil {
		return c.Store.ID.ToNonAD().String(), true
	}
	return chat.ToNonAD().String(), isFromMe
}

var autoDownloadUnsafe = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

// safePathPart sanitises one path segment for the auto-download layout. The
// character filter alone still lets ".", ".." and dotfile names through, and
// filepath.Join would resolve ".." into the parent directory: a sender-chosen
// document name of ".." must not be able to write outside store/<chat>/.
// Returns "" for anything unusable so callers pick their own fallback.
func safePathPart(s string) string {
	s = autoDownloadUnsafe.ReplaceAllString(s, "_")
	if s == "" || s == "." || s == ".." || strings.HasPrefix(s, ".") {
		return ""
	}
	return s
}

// randomPathPart is the last-resort name when neither the filename nor the
// message ID is usable. A file saved under it cannot be found again by
// AutoDownloadPaths, so /api/download falls through to the network for that
// message, which beats writing somewhere outside the chat dir.
func randomPathPart() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "autodl_" + hex.EncodeToString(b)
}

// AutoDownloadPaths returns every place autoDownloadMedia may save a message's
// media, in lookup order, relative to the bridge's working directory:
//
//  1. store/<chat_jid>/<filename>, both sanitised. wa-dispatch and
//     wa-assistant read this layout directly, so it must not change.
//  2. the same directory with the message ID prefixed to the name.
//
// The second form exists because ExtractMediaInfo names images, video, audio and stickers
// by the receive time to the second, so two messages arriving in the same
// second share a filename. The first one keeps the plain name (readers of that
// layout are unaffected); later ones go to the ID-prefixed name, which is
// derivable from the same (chat, id, filename) row and therefore findable.
//
// An unusable filename falls back to <msgid>.bin, an unusable message ID to a
// random name. Both results are then checked to sit directly in
// store/<chat_jid>; an unusable chat JID is an error rather than a write into
// store/ itself, where the session DB lives.
func AutoDownloadPaths(chatJID, msgID, filename string) ([]string, error) {
	chat := safePathPart(chatJID)
	if chat == "" {
		return nil, fmt.Errorf("unusable chat JID %q for auto-download", chatJID)
	}
	dir := filepath.Join("store", chat)

	id := safePathPart(msgID)
	name := safePathPart(filename)
	if name == "" {
		if id != "" {
			name = id + ".bin"
		} else {
			name = randomPathPart()
		}
	}
	if id == "" {
		id = randomPathPart()
	}

	paths := []string{filepath.Join(dir, name), filepath.Join(dir, id+"_"+name)}
	for _, p := range paths {
		if filepath.Dir(p) != dir {
			return nil, fmt.Errorf("auto-download path %q escapes %q", p, dir)
		}
	}
	return paths, nil
}

// FileMatchesSHA256 reports whether the file at path hashes to want. An empty
// want means the message carried no hash, so there is nothing to disprove and
// the file is accepted, which is what the bridge did before hashes were checked.
func FileMatchesSHA256(path string, want []byte) (bool, error) {
	if len(want) == 0 {
		return true, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, fmt.Errorf("hash %s: %w", path, err)
	}
	return bytes.Equal(h.Sum(nil), want), nil
}

// FindAutoDownloaded returns the first non-empty AutoDownloadPaths candidate
// whose content matches fileSHA256 (any non-empty one when the hash is
// unknown), or "" if none does. Lstat, not Stat: a symlink planted at a
// candidate name must not be served as this message's media.
func FindAutoDownloaded(paths []string, fileSHA256 []byte) string {
	for _, p := range paths {
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		if ok, err := FileMatchesSHA256(p, fileSHA256); err == nil && ok {
			return p
		}
	}
	return ""
}

// saveAutoDownload writes data to the first free AutoDownloadPaths slot. Both
// names are claimed with os.Link, which fails if the name exists, so nothing
// already on disk is ever overwritten: two same-second messages downloading
// concurrently cannot clobber each other the way a stat-then-write did.
// Returns the path the data now lives at.
func saveAutoDownload(paths []string, data, fileSHA256 []byte) (string, error) {
	if err := checkAutoDownloadPaths(paths); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(paths[0]), ".autodl-*")
	if err != nil {
		return "", fmt.Errorf("create temp: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }() // the data lives on under the linked name
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil {
		return "", fmt.Errorf("write temp: %w", werr)
	}
	if cerr != nil {
		return "", fmt.Errorf("close temp: %w", cerr)
	}
	return linkAutoDownload(paths, tmpPath, fileSHA256)
}

// checkAutoDownloadPaths: both names must be plain files in one directory,
// never "." / ".." / a dotfile that could step out of it (belt and braces on
// top of safePathPart).
func checkAutoDownloadPaths(paths []string) error {
	dir := filepath.Dir(paths[0])
	for _, p := range paths[:2] {
		if b := filepath.Base(p); filepath.Dir(p) != dir || b == "." || b == ".." || strings.HasPrefix(b, ".") {
			return fmt.Errorf("refusing auto-download path %q", p)
		}
	}
	return nil
}

// linkAutoDownload claims the first free AutoDownloadPaths name for the
// finished temp file at tmpPath (which the caller removes) with os.Link.
func linkAutoDownload(paths []string, tmpPath string, fileSHA256 []byte) (string, error) {
	if err := checkAutoDownloadPaths(paths); err != nil {
		return "", err
	}
	primary, alt := paths[0], paths[1]
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return "", fmt.Errorf("chmod temp: %w", err)
	}

	err := os.Link(tmpPath, primary)
	if err == nil {
		return primary, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("link %s: %w", primary, err)
	}
	// Something holds the primary name. Only a regular file is another
	// message's media; a symlink or directory there was planted or is a
	// mistake, and is no reason to write anywhere else.
	info, err := os.Lstat(primary)
	if err != nil {
		return "", fmt.Errorf("lstat %s: %w", primary, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s exists and is not a regular file (%s)", primary, info.Mode().Type())
	}
	// If it is this message (a duplicate event), keep it; otherwise it is
	// another message's file and this one moves to the ID-prefixed name.
	if ok, herr := FileMatchesSHA256(primary, fileSHA256); herr == nil && ok {
		return primary, nil
	}
	// Link, not Rename: Rename would silently replace whatever already sits at
	// the alt name. If it exists, it is either this message from an earlier
	// event (keep it) or something we must not clobber.
	if err := os.Link(tmpPath, alt); err != nil {
		if errors.Is(err, fs.ErrExist) {
			if ok, herr := FileMatchesSHA256(alt, fileSHA256); herr == nil && ok {
				return alt, nil
			}
		}
		return "", fmt.Errorf("link %s: %w", alt, err)
	}
	return alt, nil
}

// autoDownloadMedia downloads and saves media to disk immediately after receiving a message,
// before the WhatsApp CDN URL expires. Runs as a goroutine; all errors are logged and ignored.
func (c *Client) autoDownloadMedia(msgID, chatJID, mediaType, filename, rawURL, directPath string, mediaKey, fileSHA256, fileEncSHA256 []byte, fileLength uint64) {
	paths, err := AutoDownloadPaths(chatJID, msgID, filename)
	if err != nil {
		c.logger.Warnf("auto-download: %v", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(paths[0]), 0o755); err != nil {
		c.logger.Warnf("auto-download: mkdir %s: %v", filepath.Dir(paths[0]), err)
		return
	}

	// Skip only if *this* message's bytes are already on disk. A bare "file
	// exists" check skipped every message that shared a same-second filename
	// with an earlier one, leaving it pointing at the wrong media.
	if existing := FindAutoDownloaded(paths, fileSHA256); existing != "" {
		c.logger.Infof("auto-download: %s already exists, skipping", existing)
		return
	}

	// Refuse before anything is fetched: the message itself says how big the
	// file is. It stays fetchable through /api/download if only the length was
	// missing; a file over the cap is never downloaded.
	if reason := autoDownloadRefusal(mediaType, fileLength); reason != "" {
		c.logger.Infof("auto-download: skipping %s/%s: %s", chatJID, msgID, reason)
		return
	}

	// Resolve directPath from URL if not provided
	if directPath == "" {
		directPath = autoDownloadExtractDirectPath(rawURL)
	}

	// Classify media type for whatsmeow
	wmMediaType, err := downloadMediaType(mediaType)
	if err != nil {
		wmMediaType = whatsmeow.MediaImage // unknown types were always tried as images
	}

	dl := &autoDownloadableMedia{
		url:           rawURL,
		directPath:    directPath,
		mediaKey:      mediaKey,
		fileLength:    fileLength,
		fileSHA256:    fileSHA256,
		fileEncSHA256: fileEncSHA256,
		mediaType:     wmMediaType,
	}

	// Queue for a download slot for a while, then give up (the sweep retries);
	// the 60s download budget starts once a slot is held.
	slotCtx, slotCancel := context.WithTimeout(context.Background(), 5*time.Minute)
	release, err := acquireMediaSlot(slotCtx)
	slotCancel()
	if err != nil {
		c.logger.Warnf("auto-download: %s/%s: no download slot free: %v", chatJID, msgID, err)
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Streamed into a temp file next to the final name, with the size cap
	// enforced as bytes arrive, then linked into place: nothing is held in memory.
	tmpPath, err := c.downloadToTemp(ctx, dl, filepath.Dir(paths[0]))
	if err != nil {
		c.logger.Warnf("auto-download: %s/%s: %v", chatJID, msgID, err)
		return
	}
	defer func() { _ = os.Remove(tmpPath) }() // the data lives on under the linked name

	outPath, err := linkAutoDownload(paths, tmpPath, fileSHA256)
	if err != nil {
		c.logger.Warnf("auto-download: %s/%s: %v", chatJID, msgID, err)
		return
	}

	var size int64
	if info, serr := os.Stat(outPath); serr == nil {
		size = info.Size()
	}
	c.logger.Infof("auto-download: saved %s (%d bytes)", outPath, size)
}

// autoDownloadChat reports whether a chat's media is saved as it arrives. Status stories
// are not: they expire after a day, and one busy contact list fills the disk with them.
// They stay fetchable through /api/download.
func autoDownloadChat(chat types.JID) bool {
	return chat != types.StatusBroadcastJID
}

// autoDownloadRefusal says why a message's media must not be auto-downloaded,
// or "" when it may. A missing declared length is not trusted for documents and
// video, the types that grow large; real clients always set it.
func autoDownloadRefusal(mediaType string, declared uint64) string {
	max := mediastore.MaxBytes()
	if declared > uint64(max) {
		return fmt.Sprintf("declared size %d bytes is above MEDIA_MAX_BYTES (%d)", declared, max)
	}
	if declared == 0 && (mediaType == "document" || mediaType == "video") {
		return "no declared file length for a " + mediaType
	}
	return ""
}

// autoDownloadableMedia implements whatsmeow.DownloadableMessage for auto-download.
type autoDownloadableMedia struct {
	url           string
	directPath    string
	mediaKey      []byte
	fileLength    uint64
	fileSHA256    []byte
	fileEncSHA256 []byte
	mediaType     whatsmeow.MediaType
}

func (d *autoDownloadableMedia) GetDirectPath() string             { return d.directPath }
func (d *autoDownloadableMedia) GetMediaKey() []byte               { return d.mediaKey }
func (d *autoDownloadableMedia) GetFileLength() uint64             { return d.fileLength }
func (d *autoDownloadableMedia) GetFileSHA256() []byte             { return d.fileSHA256 }
func (d *autoDownloadableMedia) GetFileEncSHA256() []byte          { return d.fileEncSHA256 }
func (d *autoDownloadableMedia) GetMediaType() whatsmeow.MediaType { return d.mediaType }
func (d *autoDownloadableMedia) GetUrl() string                    { return d.url }

// autoDownloadExtractDirectPath strips the scheme+host from a WhatsApp CDN URL to get the path.
func autoDownloadExtractDirectPath(rawURL string) string {
	if idx := strings.Index(rawURL, ".net/"); idx >= 0 {
		return rawURL[idx+4:]
	}
	if i := strings.Index(rawURL, "://"); i >= 0 {
		rest := rawURL[i+3:]
		if j := strings.Index(rest, "/"); j >= 0 {
			return rest[j:]
		}
	}
	return rawURL
}

// seedsChatState reports whether a history sync of this type is authoritative
// for chat state. On-demand syncs (reconnect gap backfill, request_history)
// and the other partial types carry only the messages asked for.
func seedsChatState(t waHistorySync.HistorySync_HistorySyncType) bool {
	switch t {
	case waHistorySync.HistorySync_INITIAL_BOOTSTRAP,
		waHistorySync.HistorySync_RECENT,
		waHistorySync.HistorySync_FULL:
		return true
	}
	return false
}

// chatSeedFromConversation reads the chat state a conversation actually
// carries; fields absent from the proto stay nil.
func chatSeedFromConversation(conv *waHistorySync.Conversation, latest time.Time) database.ChatSeed {
	seed := database.ChatSeed{LatestMsg: latest}
	if conv.Pinned != nil {
		v := conv.GetPinned() > 0
		seed.Pinned = &v
	}
	if conv.Archived != nil {
		v := conv.GetArchived()
		seed.Archived = &v
	}
	if conv.MarkedAsUnread != nil {
		v := conv.GetMarkedAsUnread()
		seed.MarkedUnread = &v
	}
	if conv.MuteEndTime != nil {
		v := muteEndSeconds(int64(conv.GetMuteEndTime()))
		seed.MutedUntil = &v
	}
	if conv.UnreadCount != nil {
		v := int(conv.GetUnreadCount())
		seed.UnreadCount = &v
	}
	return seed
}

// storeReplyContext persists the quote, forward flag and mentions of a stored message.
func (c *Client) storeReplyContext(store *database.MessageStore, id, chatJID string, rc ReplyContext) {
	if err := store.StoreMessageContext(id, chatJID, rc.QuotedID, rc.QuotedSender, rc.QuotedText, rc.IsForwarded); err != nil {
		c.logger.Warnf("Failed to store reply context for %s: %v", id, err)
	}
	if err := store.StoreMentionedJIDs(id, chatJID, rc.MentionedJIDs); err != nil {
		c.logger.Warnf("Failed to store mentions for %s: %v", id, err)
	}
}
