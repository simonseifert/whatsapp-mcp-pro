package whatsapp

import (
	"reflect"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestResolveMentions(t *testing.T) {
	known := func(user string) bool { return user == "100000000000001" }
	tests := []struct {
		name     string
		text     string
		explicit []string
		want     []string
	}{
		{"known LID digits become a LID", "@100000000000001 hi", nil, []string{"100000000000001@lid"}},
		{"phone digits stay a phone", "@4915112345678 hi", nil, []string{"4915112345678@s.whatsapp.net"}},
		{"explicit LID is not doubled as a phone", "@200000000000002 hi", []string{"200000000000002@lid"}, []string{"200000000000002@lid"}},
		{"explicit LID passed as a phone is corrected", "hi", []string{"100000000000001@s.whatsapp.net"}, []string{"100000000000001@lid"}},
		{"explicit bare digits", "hi", []string{"100000000000001", "+4915112345678"}, []string{"100000000000001@lid", "4915112345678@s.whatsapp.net"}},
		{"device suffix and repeats dropped", "@4915112345678 @4915112345678", []string{"4915112345678:3@s.whatsapp.net"}, []string{"4915112345678@s.whatsapp.net"}},
		{"both kinds keep their order", "@4915112345678 and @100000000000001", nil, []string{"4915112345678@s.whatsapp.net", "100000000000001@lid"}},
		{"none", "mail me", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveMentions(tt.text, tt.explicit, known); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
	if got := resolveMentions("@100000000000001", nil, nil); !reflect.DeepEqual(got, []string{"100000000000001@s.whatsapp.net"}) {
		t.Errorf("nil lookup: got %v", got)
	}
}

func TestApplyMentions(t *testing.T) {
	jids := []string{"100000000000001@lid"}
	kinds := map[string]func() *waE2E.Message{
		"text":     func() *waE2E.Message { return &waE2E.Message{Conversation: proto.String("hi")} },
		"image":    func() *waE2E.Message { return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}} },
		"video":    func() *waE2E.Message { return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{}} },
		"document": func() *waE2E.Message { return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{}} },
		"quoted image": func() *waE2E.Message {
			return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("Q1")}}}
		},
	}
	for name, build := range kinds {
		t.Run(name, func(t *testing.T) {
			msg := build()
			applyMentions(msg, jids)
			if got := ExtractReplyContext(msg).MentionedJIDs; !reflect.DeepEqual(got, jids) {
				t.Fatalf("mentions = %v, want %v", got, jids)
			}
			if name == "quoted image" && msg.ImageMessage.ContextInfo.GetStanzaID() != "Q1" {
				t.Error("the quote was lost")
			}
			if name == "text" && (msg.Conversation != nil || msg.ExtendedTextMessage.GetText() != "hi") {
				t.Errorf("text not carried over: %v", msg)
			}
		})
	}
	plain := &waE2E.Message{Conversation: proto.String("hi")}
	applyMentions(plain, nil)
	if plain.GetConversation() != "hi" || plain.ExtendedTextMessage != nil {
		t.Error("a message without mentions must stay a plain conversation")
	}
}
