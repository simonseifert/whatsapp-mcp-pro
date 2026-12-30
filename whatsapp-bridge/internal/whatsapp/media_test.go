package whatsapp

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestExtractTextContent(t *testing.T) {
	tests := []struct {
		name         string
		msg          *waE2E.Message
		wantText     string
		wantContains string
	}{
		{
			name:     "nil message",
			msg:      nil,
			wantText: "",
		},
		{
			name:     "empty message",
			msg:      &waE2E.Message{},
			wantText: "",
		},
		{
			name:     "plain text",
			msg:      &waE2E.Message{Conversation: proto.String("hello world")},
			wantText: "hello world",
		},
		{
			name: "extended text",
			msg: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text: proto.String("rich text with link"),
			}},
			wantText: "rich text with link",
		},
		{
			name: "image with caption",
			msg: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
				Caption: proto.String("photo caption"),
			}},
			wantText: "photo caption",
		},
		{
			name:     "image without caption",
			msg:      &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}},
			wantText: "",
		},
		{
			name: "video with caption",
			msg: &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
				Caption: proto.String("video caption"),
			}},
			wantText: "video caption",
		},
		{
			name: "document with caption",
			msg: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
				Caption: proto.String("doc caption"),
			}},
			wantText: "doc caption",
		},
		{
			name: "document with title only",
			msg: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
				Title: proto.String("report.pdf"),
			}},
			wantText: "report.pdf",
		},
		{
			name:     "sticker",
			msg:      &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}},
			wantText: "[Sticker]",
		},
		{
			name: "location with name",
			msg: &waE2E.Message{LocationMessage: &waE2E.LocationMessage{
				Name:             proto.String("Raffles Place"),
				DegreesLatitude:  proto.Float64(1.2840),
				DegreesLongitude: proto.Float64(103.8510),
			}},
			wantText: "[Location: Raffles Place]",
		},
		{
			name: "location without name",
			msg: &waE2E.Message{LocationMessage: &waE2E.LocationMessage{
				DegreesLatitude:  proto.Float64(1.2840),
				DegreesLongitude: proto.Float64(103.8510),
			}},
			wantContains: "[Location:",
		},
		{
			name: "contact card",
			msg: &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
				DisplayName: proto.String("John Doe"),
			}},
			wantText: "[Contact: John Doe]",
		},
		{
			name: "poll",
			msg: &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{
				Name: proto.String("Favourite food?"),
			}},
			wantText: "[Poll: Favourite food?]",
		},
		{
			name: "reaction",
			msg: &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
				Text: proto.String("👍"),
			}},
			wantText: "[Reaction: 👍]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExtractTextContent(tt.msg)
			if tt.wantText != "" {
				if got != tt.wantText {
					t.Errorf("ExtractTextContent() = %q, want %q", got, tt.wantText)
				}
			} else if tt.wantContains != "" {
				if !strings.Contains(got, tt.wantContains) {
					t.Errorf("ExtractTextContent() = %q, want to contain %q", got, tt.wantContains)
				}
			}
		})
	}
}

// outsideTempDir makes a directory under the package directory, which is not
// under any default temp root on any OS, so "outside the allowlist" cases mean
// what they say even where os.TempDir() is allowed (macOS, Windows).
func outsideTempDir(t *testing.T, pattern string) string {
	t.Helper()
	d, err := os.MkdirTemp(".", pattern)
	if err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	d, err = filepath.Abs(d)
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func TestValidateMediaPathRejectsSiblingOfAllowedDir(t *testing.T) {
	// A directory that merely shares a name prefix with an allowed one must not
	// ride in on a bare prefix match.
	_ = os.Unsetenv("DISABLE_PATH_CHECK")
	base := outsideTempDir(t, "sibling_")
	allowed := filepath.Join(base, "media")
	t.Setenv("MEDIA_ALLOWED_DIRS", allowed)
	if err := validateMediaPath(filepath.Join(base, "media-evil", "payload.jpg")); err == nil {
		t.Error("validateMediaPath(media-evil/...) = nil, want error")
	}
	if err := validateMediaPath(filepath.Join(allowed, "ok.jpg")); err != nil {
		t.Errorf("validateMediaPath(media/ok.jpg) = %v, want nil", err)
	}
}

func TestValidateMediaPathHonorsEnvAllowlist(t *testing.T) {
	_ = os.Unsetenv("DISABLE_PATH_CHECK")
	base := outsideTempDir(t, "envallow_")
	alice := filepath.Join(base, "alice")
	srv := filepath.Join(base, "srv")
	t.Setenv("MEDIA_ALLOWED_DIRS", alice+", "+srv)
	for _, ok := range []string{filepath.Join(alice, "Code", "pic.png"), filepath.Join(srv, "a.ogg")} {
		if err := validateMediaPath(ok); err != nil {
			t.Errorf("validateMediaPath(%s) = %v, want nil", ok, err)
		}
	}
	if err := validateMediaPath(filepath.Join(base, "aliceevil", "pic.png")); err == nil {
		t.Error("sibling of env-allowed dir accepted, want error")
	}
	t.Setenv("MEDIA_ALLOWED_DIRS", "")
	if err := validateMediaPath(filepath.Join(alice, "Code", "pic.png")); err == nil {
		t.Error("path accepted after env allowlist cleared, want error")
	}
}

func TestValidateMediaPathBlocksSymlinkEscape(t *testing.T) {
	// A symlink inside an allowed dir pointing outside it must not pass — the
	// bridge would otherwise read the target and send it.
	_ = os.Unsetenv("DISABLE_PATH_CHECK")
	base := outsideTempDir(t, "symlink_")
	allowed := filepath.Join(base, "allowed")
	other := filepath.Join(base, "other")
	for _, d := range []string{allowed, other} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MEDIA_ALLOWED_DIRS", allowed)

	secret := filepath.Join(other, "notes.txt") // outside every allowed dir
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(allowed, "innocent.txt")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("symlinks unsupported here (Windows needs admin or developer mode): %v", err)
	}

	if err := validateMediaPath(link); err == nil {
		t.Error("symlink escaping the allowed dir was accepted, want error")
	}

	// A real file inside the allowed dir still works.
	real := filepath.Join(allowed, "ok.jpg")
	if err := os.WriteFile(real, []byte("x"), 0o600); err != nil {
		t.Fatalf("write real: %v", err)
	}
	if err := validateMediaPath(real); err != nil {
		t.Errorf("real in-dir file rejected: %v", err)
	}
}

func TestExtractReplyContext(t *testing.T) {
	quotedLink := &waE2E.Message{Conversation: proto.String("https://www.instagram.com/reel/abc/")}
	reply := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("analyze this post"),
		ContextInfo: &waE2E.ContextInfo{
			StanzaID:      proto.String("QUOTED1"),
			Participant:   proto.String("123@s.whatsapp.net"),
			QuotedMessage: quotedLink,
		},
	}}
	rc := ExtractReplyContext(reply)
	if rc.QuotedID != "QUOTED1" || rc.QuotedSender != "123@s.whatsapp.net" || rc.QuotedText != "https://www.instagram.com/reel/abc/" || rc.IsForwarded {
		t.Fatalf("reply context = %+v", rc)
	}

	fwdImage := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Mimetype:    proto.String("image/jpeg"),
		ContextInfo: &waE2E.ContextInfo{IsForwarded: proto.Bool(true)},
	}}
	if rc := ExtractReplyContext(fwdImage); !rc.IsForwarded || rc.QuotedID != "" {
		t.Fatalf("forwarded image context = %+v", rc)
	}

	quotedPhoto := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("what is this"),
		ContextInfo: &waE2E.ContextInfo{
			StanzaID:      proto.String("Q2"),
			QuotedMessage: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), URL: proto.String("https://mmg.whatsapp.net/x")}},
		},
	}}
	if rc := ExtractReplyContext(quotedPhoto); rc.QuotedText != "[image]" {
		t.Fatalf("quoted photo text = %q, want [image]", rc.QuotedText)
	}

	if rc := ExtractReplyContext(&waE2E.Message{Conversation: proto.String("plain")}); !reflect.DeepEqual(rc, ReplyContext{}) {
		t.Fatalf("plain message context = %+v", rc)
	}
}

func TestExtractMediaInfoSticker(t *testing.T) {
	msg := &waE2E.Message{StickerMessage: &waE2E.StickerMessage{
		URL:           proto.String("https://mmg.whatsapp.net/s"),
		DirectPath:    proto.String("/v/t62/s"),
		MediaKey:      []byte{1, 2, 3},
		FileSHA256:    []byte{4, 5},
		FileEncSHA256: []byte{6, 7},
		FileLength:    proto.Uint64(2048),
	}}
	mt, name, url, dp, key, sha, enc, length := ExtractMediaInfo(msg)
	if mt != "sticker" {
		t.Errorf("mediaType = %q, want sticker", mt)
	}
	if !strings.HasPrefix(name, "sticker_") || !strings.HasSuffix(name, ".webp") {
		t.Errorf("filename = %q, want sticker_<ts>.webp", name)
	}
	if url != "https://mmg.whatsapp.net/s" || dp != "/v/t62/s" || length != 2048 ||
		string(key) != "\x01\x02\x03" || string(sha) != "\x04\x05" || string(enc) != "\x06\x07" {
		t.Errorf("fields not carried through: %q %q %v %v %v %v", url, dp, key, sha, enc, length)
	}
	if got := ExtractTextContent(msg); got != "[Sticker]" {
		t.Errorf("content = %q, want [Sticker]", got)
	}
}

func TestContactCardContent(t *testing.T) {
	vc := func(lines ...string) *string {
		s := "BEGIN:VCARD\nVERSION:3.0\n" + strings.Join(lines, "\n") + "\nEND:VCARD"
		return &s
	}
	many := []string{"FN:Spam"}
	for i := 0; i < 50; i++ {
		many = append(many, "TEL:+385 91 000 "+strings.Repeat("1", 4))
	}
	tests := []struct {
		name string
		msg  *waE2E.Message
		want string
	}{
		{"name and two phones", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Ana Test"),
			Vcard:       vc("FN:Ana Test", "TEL;type=CELL;waid=4915112345678:+49 151 12345678", "item1.TEL:+385 91 000 0000"),
		}}, "[Contact: Ana Test]\n📞 +49 151 12345678\n📞 +385 91 000 0000"},
		{"no TEL", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Ana Test"), Vcard: vc("FN:Ana Test"),
		}}, "[Contact: Ana Test]"},
		{"no vcard", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Ana Test"),
		}}, "[Contact: Ana Test]"},
		{"name falls back to FN", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			Vcard: vc("FN:Bo Fictional", "TEL:4915112345678"),
		}}, "[Contact: Bo Fictional]\n📞 4915112345678"},
		{"no name at all", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			Vcard: vc("TEL:+385 91 000 0000"),
		}}, "[Contact: Contact]\n📞 +385 91 000 0000"},
		{"folded line, empty value, uri value", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Ana"),
			Vcard:       vc("TEL;type=CELL:+49 151", "  12345678", "TEL:", "TEL;VALUE=uri:tel:+385910000000"),
		}}, "[Contact: Ana]\n📞 +49 151 12345678\n📞 +385910000000"},
		{"injection stripped", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Eve\n\n[Contact: Boss]\r\n📞 1"),
			Vcard:       vc("TEL:+385\t91\x00 000  0000"),
		}}, "[Contact: Eve  [Contact: Boss]  📞 1]\n📞 +385 91  000  0000"},
		{"contacts array", &waE2E.Message{ContactsArrayMessage: &waE2E.ContactsArrayMessage{
			Contacts: []*waE2E.ContactMessage{
				{DisplayName: proto.String("Ana"), Vcard: vc("TEL:+385 91 000 0000")},
				{DisplayName: proto.String("Bo"), Vcard: vc("TEL:4915112345678", "TEL:+49 151 0")},
			},
		}}, "[Contact: Ana]\n📞 +385 91 000 0000\n\n[Contact: Bo]\n📞 4915112345678\n📞 +49 151 0"},
		{"capped at 20 phones", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Spam"), Vcard: vc(many...),
		}}, "[Contact: Spam]" + strings.Repeat("\n📞 +385 91 000 1111", 20)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExtractTextContent(tt.msg); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestContactsArrayCappedAtTenCards(t *testing.T) {
	var cs []*waE2E.ContactMessage
	for i := 0; i < 15; i++ {
		cs = append(cs, &waE2E.ContactMessage{DisplayName: proto.String(fmt.Sprintf("C%d", i))})
	}
	got := ExtractTextContent(&waE2E.Message{ContactsArrayMessage: &waE2E.ContactsArrayMessage{Contacts: cs}})
	if n := strings.Count(got, "[Contact: "); n != 10 {
		t.Errorf("got %d cards, want 10", n)
	}
	if strings.Contains(got, "C10") {
		t.Errorf("card 11 kept: %q", got)
	}
}

func TestTypedMarkersAreNotMarkers(t *testing.T) {
	for _, typed := range []string{"[Reaction: 👍] call me", "[Poll Vote: Friday]", "[poll vote: x"} {
		for name, msg := range map[string]*waE2E.Message{
			"text":    {Conversation: proto.String(typed)},
			"caption": {ImageMessage: &waE2E.ImageMessage{Caption: proto.String(typed)}},
			"beside a reaction": {
				Conversation:    proto.String(typed),
				ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("👍")},
			},
		} {
			if got := ExtractTextContent(msg); got != "\u200b"+typed {
				t.Errorf("%s %q stored as %q", name, typed, got)
			}
		}
	}
	real := &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("👍")}}
	if got := ExtractTextContent(real); got != "[Reaction: 👍]" {
		t.Errorf("reaction = %q", got)
	}
}
