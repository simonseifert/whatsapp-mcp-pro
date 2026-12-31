package whatsapp

import (
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"strings"
	"testing"
	"time"

	"whatsapp-bridge/internal/database"

	"go.mau.fi/util/jsontime"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	waWeb "go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

var (
	richGroup = types.JID{User: "120363000000000001", Server: types.GroupServer}
	richAna   = types.JID{User: "333333", Server: types.DefaultUserServer}
)

func richClient(t *testing.T) (*Client, *database.MessageStore) {
	t.Helper()
	t.Chdir(t.TempDir())
	store, err := database.NewMessageStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &Client{logger: waLog.Noop}, store
}

func richEvent(id string, msg *waE2E.Message) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: richGroup, Sender: richAna, IsGroup: true},
			ID:            id, PushName: "Ana", Timestamp: time.Unix(1_790_000_000, 0),
		},
		Message: msg,
	}
}

func storedRows(t *testing.T, store *database.MessageStore) map[string]string {
	t.Helper()
	msgs, err := store.GetMessages(richGroup.String(), 50)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range msgs {
		out[m.Content] = m.Sender
	}
	return out
}

func TestRichMessagesHaveText(t *testing.T) {
	doc := &waE2E.DocumentMessage{FileName: proto.String("bill.pdf"), URL: proto.String("https://x/y")}
	start := time.Date(2027, 1, 5, 18, 30, 0, 0, time.Local)
	for name, tt := range map[string]struct {
		msg   *waE2E.Message
		want  string
		media string
	}{
		"template with a file": {&waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
			Title:               &waE2E.TemplateMessage_HydratedFourRowTemplate_DocumentMessage{DocumentMessage: doc},
			HydratedContentText: proto.String("Your invoice"),
			HydratedButtons: []*waE2E.HydratedTemplateButton{{HydratedButton: &waE2E.HydratedTemplateButton_UrlButton{
				UrlButton: &waE2E.HydratedTemplateButton_HydratedURLButton{DisplayText: proto.String("Pay"), URL: proto.String("https://pay.example")}}}},
		}}}, "Your invoice\n• Pay: https://pay.example", "document"},
		"buttons": {&waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{ContentText: proto.String("Confirm?"),
			Buttons: []*waE2E.ButtonsMessage_Button{{ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{DisplayText: proto.String("Yes")}}}}},
			"Confirm?\n• Yes", ""},
		"list": {&waE2E.Message{ListMessage: &waE2E.ListMessage{Title: proto.String("Menu"), Sections: []*waE2E.ListMessage_Section{{
			Rows: []*waE2E.ListMessage_Row{{Title: proto.String("Pizza"), Description: proto.String("9 EUR")}}}}}},
			"Menu\n• Pizza: 9 EUR", ""},
		"interactive": {&waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
			Body: &waE2E.InteractiveMessage_Body{Text: proto.String("Parcel is here")},
			InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{
				Buttons: []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{{Name: proto.String("cta_url"),
					ButtonParamsJSON: proto.String(`{"display_text":"Track","url":"https://t.example"}`)}}}}}},
			"Parcel is here\n• Track: https://t.example", ""},
		"event": {&waE2E.Message{EventMessage: &waE2E.EventMessage{Name: proto.String("Dinner"), StartTime: proto.Int64(start.Unix()),
			Location: &waE2E.LocationMessage{Name: proto.String("Harbour")}}}, "[Event: Dinner]\nTue 5 Jan 2027 18:30\nHarbour", ""},
		"round video": {&waE2E.Message{PtvMessage: &waE2E.VideoMessage{URL: proto.String("https://x/v")}}, "", "video"},
		"marker in a button message": {&waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{ContentText: proto.String("[Reaction: x]")}},
			"\u200b[Reaction: x]", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ExtractTextContent(tt.msg); got != tt.want {
				t.Errorf("text = %q, want %q", got, tt.want)
			}
			if got, _, _, _, _, _, _, _ := ExtractMediaInfo(tt.msg); got != tt.media {
				t.Errorf("media = %q, want %q", got, tt.media)
			}
		})
	}
}

func TestUnreadableMessageLeavesAPlaceholder(t *testing.T) {
	c, store := richClient(t)
	c.HandleMessage(store, nil, richEvent("A1", &waE2E.Message{RequestPaymentMessage: &waE2E.RequestPaymentMessage{}}))
	if rows := storedRows(t, store); len(rows) != 1 || rows[unsupportedText] == "" {
		t.Fatalf("rows = %v, want only the placeholder", rows)
	}
}

func TestHousekeepingLeavesNothing(t *testing.T) {
	c, store := richClient(t)
	for i, msg := range []*waE2E.Message{
		{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{}},
		{AlbumMessage: &waE2E.AlbumMessage{}, MessageContextInfo: &waE2E.MessageContextInfo{}},
		{PinInChatMessage: &waE2E.PinInChatMessage{}},
		{ReactionMessage: &waE2E.ReactionMessage{}}, // a reaction taken back
		{Conversation: proto.String("")},
		{},
	} {
		c.HandleMessage(store, nil, richEvent("B"+string(rune('0'+i)), msg))
	}
	if rows := storedRows(t, store); len(rows) != 0 {
		t.Fatalf("rows = %v, want none", rows)
	}
}

// A typo in silentKinds would quietly turn housekeeping into bubbles.
func TestSilentKindsExist(t *testing.T) {
	fields := (&waE2E.Message{}).ProtoReflect().Descriptor().Fields()
	for name := range silentKinds {
		if fields.ByName(name) == nil {
			t.Errorf("no message kind is called %q", name)
		}
	}
}

func TestViewOncePlaceholder(t *testing.T) {
	c, store := richClient(t)
	info := richEvent("V1", nil).Info
	c.HandleUndecryptable(store, nil, &events.UndecryptableMessage{Info: info, IsUnavailable: true, UnavailableType: events.UnavailableTypeUnknown})
	if rows := storedRows(t, store); len(rows) != 0 {
		t.Fatalf("rows = %v: an ordinary failed message arrives again later", rows)
	}
	c.HandleUndecryptable(store, nil, &events.UndecryptableMessage{Info: info, IsUnavailable: true, UnavailableType: events.UnavailableTypeViewOnce})
	if rows := storedRows(t, store); rows[viewOnceText] == "" {
		t.Fatalf("rows = %v, want the view once text", rows)
	}
}

type countingSink struct{ fired int }

func (s *countingSink) ProcessMessage(interface{}, *events.Message, string) { s.fired++ }

// panicLogger panics where an unreadable kind is logged, standing in for a bug
// that a crafted message sets off.
type panicLogger struct{ waLog.Logger }

func (panicLogger) Infof(string, ...interface{}) { panic("crafted message") }

func seal(t *testing.T, key []byte, keyID string, inner *waE2E.Message) *waE2E.Message {
	t.Helper()
	plain, err := proto.Marshal(inner)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	iv := make([]byte, 12)
	return &waE2E.Message{ConditionalRevealMessage: &waE2E.ConditionalRevealMessage{
		EncPayload: gcm.Seal(nil, iv, plain, nil), EncIV: iv, RevealKeyID: proto.String(keyID),
		ConditionalRevealMessageType: waE2E.ConditionalRevealMessage_SCHEDULED_MESSAGE.Enum(),
	}}
}

func reveal(key []byte, keyID string) *events.ScheduledMessageReveal {
	return &events.ScheduledMessageReveal{ChatJID: richGroup, SenderJID: richAna, RevealKeyID: keyID, RevealKey: key,
		ScheduledTimestamp: jsontime.U(time.Unix(1_790_100_000, 0))}
}

func TestScheduledMessage(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	hello := &waE2E.Message{Conversation: proto.String("happy birthday")}

	t.Run("shows when the key arrives", func(t *testing.T) {
		c, store := richClient(t)
		c.HandleMessage(store, nil, richEvent("S1", seal(t, key, "r1", hello)))
		if rows := storedRows(t, store); len(rows) != 0 {
			t.Fatalf("shown before it was due: %v", rows)
		}
		c.HandleScheduledReveal(store, nil, reveal([]byte(strings.Repeat("x", 32)), "r1"))
		if rows := storedRows(t, store); len(rows) != 0 {
			t.Fatalf("opened by a wrong key: %v", rows)
		}
		c.HandleScheduledReveal(store, nil, reveal(key, "r1"))
		msgs, _ := store.GetMessages(richGroup.String(), 5)
		if len(msgs) != 1 || msgs[0].Content != "happy birthday" || msgs[0].Sender != richAna.String() || msgs[0].Time.Unix() != 1_790_100_000 {
			t.Fatalf("messages = %+v", msgs)
		}
		if waiting, _, _ := store.ScheduledByKey("r1"); len(waiting) != 0 {
			t.Fatal("still waiting after it was shown")
		}
	})
	t.Run("key first", func(t *testing.T) {
		c, store := richClient(t)
		c.HandleScheduledReveal(store, nil, reveal(key, "r2"))
		c.HandleMessage(store, nil, richEvent("S2", seal(t, key, "r2", hello)))
		if rows := storedRows(t, store); rows["happy birthday"] == "" {
			t.Fatalf("rows = %v", rows)
		}
	})
	t.Run("kept while the database fails", func(t *testing.T) {
		c, store := richClient(t)
		c.HandleMessage(store, nil, richEvent("S7", seal(t, key, "r7", hello)))
		db, err := sql.Open("sqlite3", "file:store/messages.db")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err := db.Exec(`CREATE TRIGGER broken BEFORE INSERT ON messages BEGIN SELECT RAISE(ABORT, 'disk trouble'); END`); err != nil {
			t.Fatal(err)
		}
		sink := &countingSink{}
		c.HandleScheduledReveal(store, sink, reveal(key, "r7"))
		c.RetryScheduled(store, sink)
		if rows := storedRows(t, store); len(rows) != 0 {
			t.Fatalf("rows = %v", rows)
		}
		if _, err := db.Exec(`DROP TRIGGER broken`); err != nil {
			t.Fatal(err)
		}
		if sink.fired != 0 {
			t.Fatalf("webhook fired %d times for a message that is not stored", sink.fired)
		}
		c.RetryScheduled(store, sink)
		c.RetryScheduled(store, sink)
		if sink.fired != 1 {
			t.Fatalf("webhook fired %d times, want once", sink.fired)
		}
		if rows := storedRows(t, store); rows["happy birthday"] == "" {
			t.Fatalf("rows = %v, want the message after the retry", rows)
		}
		if ready, _ := store.ScheduledReady(); len(ready) != 0 {
			t.Fatalf("still waiting: %v", ready)
		}
	})
	t.Run("a panic drops it instead of looping", func(t *testing.T) {
		c, store := richClient(t)
		c.HandleMessage(store, nil, richEvent("S8", seal(t, key, "r8", &waE2E.Message{RequestPaymentMessage: &waE2E.RequestPaymentMessage{}})))
		c.logger = panicLogger{waLog.Noop}
		if err := store.AddScheduledKey(database.ScheduledKey{KeyID: "r8", Key: key, ScheduledAt: time.Unix(1_790_100_000, 0)}); err != nil {
			t.Fatal(err)
		}
		c.RetryScheduled(store, nil)
		if ready, _ := store.ScheduledReady(); len(ready) != 0 {
			t.Fatalf("would panic again: %v", ready)
		}
	})
	t.Run("history fires no webhook, on a retry either", func(t *testing.T) {
		c, store := richClient(t)
		env := seal(t, key, "r9", hello)
		c.holdHistoryScheduled(store, richGroup, richAna.String(), false, &waWeb.WebMessageInfo{
			Key: &waCommon.MessageKey{ID: proto.String("S9")}, MessageTimestamp: proto.Uint64(1_790_000_000)}, env)
		if err := store.AddScheduledKey(database.ScheduledKey{KeyID: "r9", Key: key, ScheduledAt: time.Unix(1_790_100_000, 0)}); err != nil {
			t.Fatal(err)
		}
		sink := &countingSink{}
		c.RetryScheduled(store, sink)
		if rows := storedRows(t, store); rows["happy birthday"] == "" || sink.fired != 0 {
			t.Fatalf("rows = %v, webhooks = %d", rows, sink.fired)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		c, store := richClient(t)
		c.HandleMessage(store, nil, richEvent("S3", seal(t, key, "r3", hello)))
		cancel := func(by types.JID) {
			evt := richEvent("S4", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
				Type: waE2E.ProtocolMessage_MESSAGE_UNSCHEDULE.Enum(), Key: &waCommon.MessageKey{ID: proto.String("S3")}}})
			evt.Info.Sender = by
			c.HandleMessage(store, nil, evt)
		}
		cancel(types.JID{User: "999", Server: types.DefaultUserServer})
		if waiting, _, _ := store.ScheduledByKey("r3"); len(waiting) != 1 {
			t.Fatal("somebody else could cancel it")
		}
		cancel(richAna)
		c.HandleScheduledReveal(store, nil, reveal(key, "r3"))
		if rows := storedRows(t, store); len(rows) != 0 {
			t.Fatalf("rows = %v", rows)
		}
	})
	t.Run("cannot carry a revoke", func(t *testing.T) {
		c, store := richClient(t)
		c.HandleMessage(store, nil, richEvent("S5", hello))
		c.HandleMessage(store, nil, richEvent("S6", seal(t, key, "r4", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: &waCommon.MessageKey{ID: proto.String("S5")}}})))
		c.HandleScheduledReveal(store, nil, reveal(key, "r4"))
		if rows := storedRows(t, store); rows["happy birthday"] == "" || len(rows) != 1 {
			t.Fatalf("rows = %v", rows)
		}
	})
}

func TestHistoryUnwrapsAndNamesTheSender(t *testing.T) {
	c, store := richClient(t)
	entry := func(id string, msg *waE2E.Message) *waHistorySync.HistorySyncMsg {
		return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key:              &waCommon.MessageKey{ID: proto.String(id), FromMe: proto.Bool(false), RemoteJID: proto.String(richGroup.String())},
			Participant:      proto.String(richAna.String()), // not in the key
			MessageTimestamp: proto.Uint64(1_790_000_000),
			Message:          msg,
		}}
	}
	c.HandleHistorySync(store, &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(richGroup.String()), Name: proto.String("Team"), Messages: []*waHistorySync.HistorySyncMsg{
			entry("H1", &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{Conversation: proto.String("disappearing")}}}),
			entry("H2", &waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
				DocumentMessage: &waE2E.DocumentMessage{Caption: proto.String("the contract"), FileName: proto.String("c.pdf")}}}}),
			entry("H4", &waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}}}),
			entry("H3", &waE2E.Message{AlbumMessage: &waE2E.AlbumMessage{}}),
		}}},
	}})
	rows := storedRows(t, store)
	if len(rows) != 3 || rows[viewOnceText] == "" || rows["disappearing"] != richAna.String() || rows["the contract"] != richAna.String() {
		t.Fatalf("rows = %v", rows)
	}
}

func TestSocketLost(t *testing.T) {
	c, _ := richClient(t)
	if c.SocketLost() {
		t.Error("never connected is not lost")
	}
	c.MarkConnected()
	if !c.SocketLost() {
		t.Error("connected without a socket is lost")
	}
	c.MarkDisconnected()
	if c.SocketLost() {
		t.Error("a known disconnect has its own watchdog")
	}
}
