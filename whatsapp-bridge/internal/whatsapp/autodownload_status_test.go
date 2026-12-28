package whatsapp

import (
	"testing"

	"go.mau.fi/whatsmeow/types"
)

func TestAutoDownloadChat(t *testing.T) {
	if autoDownloadChat(types.StatusBroadcastJID) {
		t.Error("status stories must not be auto-downloaded")
	}
	for _, jid := range []types.JID{
		types.NewJID("15550001234", types.DefaultUserServer),
		types.NewJID("120363000000009876", types.GroupServer),
		types.NewJID("120363000000005555", types.NewsletterServer),
	} {
		if !autoDownloadChat(jid) {
			t.Errorf("media in %s must still be auto-downloaded", jid)
		}
	}
}
