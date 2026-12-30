package whatsapp

import (
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"whatsapp-bridge/internal/database"
)

func channelMeta(user, name string) *types.NewsletterMetadata {
	m := &types.NewsletterMetadata{ID: types.NewJID(user, types.NewsletterServer)}
	m.ThreadMeta.Name.Text = name
	return m
}

func TestNewsletterNamesAreAskedForSeldom(t *testing.T) {
	var n newsletterNames
	calls := 0
	var fail error
	fetch := func() ([]*types.NewsletterMetadata, error) {
		calls++
		return []*types.NewsletterMetadata{nil, channelMeta("111", " Harbour news "), channelMeta("222", "")}, fail
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	steps := []struct {
		after   time.Duration
		unnamed bool
		fail    error
		calls   int
	}{
		{0, true, nil, 1},
		{59 * time.Minute, true, nil, 1},
		{2 * time.Hour, false, nil, 1},
		{2 * time.Hour, true, nil, 2},
		{25 * time.Hour, false, nil, 2},
		{27 * time.Hour, false, errors.New("offline"), 3},
		{27*time.Hour + 30*time.Minute, false, nil, 3}, // a failure is not retried in a tight loop
		{29 * time.Hour, false, nil, 4},
	}
	for i, s := range steps {
		fail = s.fail
		names, _ := n.get(start.Add(s.after), s.unnamed, fetch)
		if calls != s.calls {
			t.Fatalf("step %d: %d queries, want %d", i, calls, s.calls)
		}
		if len(names) != 1 || names["111@newsletter"] != "Harbour news" {
			t.Fatalf("step %d: names = %v", i, names)
		}
	}
}

func TestApplyNewsletterNames(t *testing.T) {
	byJID := map[string]*database.Identity{
		"111@newsletter": {JID: "111@newsletter", Kind: "newsletter", ChatName: "111"},
		"222@newsletter": {JID: "222@newsletter", Kind: "newsletter", ChatName: "Known"},
		"333@g.us":       {JID: "333@g.us", Kind: "group", ChatName: "333"},
	}
	rows, unnamed := newsletterRows(byJID)
	if len(rows) != 2 || !unnamed {
		t.Fatalf("rows = %d, unnamed = %v", len(rows), unnamed)
	}
	renames := applyNewsletterNames(rows, map[string]string{"111@newsletter": "Harbour news", "222@newsletter": "Known"})
	if len(renames) != 1 || renames["111@newsletter"] != "Harbour news" {
		t.Fatalf("renames = %v", renames)
	}
	if got := byJID["111@newsletter"].ResolveDisplayName(); got != "Harbour news" {
		t.Fatalf("display name = %q", got)
	}
	if _, unnamed = newsletterRows(byJID); unnamed {
		t.Fatal("still unnamed after naming")
	}
}

func TestPictureOfNewsletter(t *testing.T) {
	m := channelMeta("111", "x")
	if pictureOfNewsletter(m, true) != nil {
		t.Fatal("a channel without a picture has none")
	}
	m.ThreadMeta.Preview.DirectPath = "/small.jpg"
	if p := pictureOfNewsletter(m, false); p == nil || p.URL != "https://mmg.whatsapp.net/small.jpg" {
		t.Fatalf("full size falls back to the preview, got %+v", p)
	}
	m.ThreadMeta.Picture = &types.ProfilePictureInfo{URL: "https://pps.whatsapp.net/full.jpg"}
	if p := pictureOfNewsletter(m, false); p.URL != "https://pps.whatsapp.net/full.jpg" {
		t.Fatalf("full = %+v", p)
	}
	if p := pictureOfNewsletter(m, true); p.URL != "https://mmg.whatsapp.net/small.jpg" {
		t.Fatalf("preview = %+v", p)
	}
	m.ThreadMeta.Preview.DirectPath = "@evil.example/x"
	if p := pictureOfNewsletter(m, true); p.URL != "https://pps.whatsapp.net/full.jpg" {
		t.Fatalf("a path that is not a path is skipped, got %+v", p)
	}
}
