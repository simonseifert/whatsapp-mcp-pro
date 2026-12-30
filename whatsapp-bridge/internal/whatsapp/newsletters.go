package whatsapp

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/types"

	"whatsapp-bridge/internal/database"
	localTypes "whatsapp-bridge/internal/types"
)

// Channel names.
//
// A channel post carries no channel name, so its chat row starts out named
// after the JID's digits. The names of the followed channels come in one query,
// asked for with the identity rebuild. That runs often and names seldom change,
// so an answer is reused for a day; while a channel is still unnamed, or after
// a failure, for an hour.
const (
	newsletterNamesTTL   = 24 * time.Hour
	newsletterNamesRetry = time.Hour

	// Channel pictures come as a bare path on WhatsApp's media host.
	newsletterMediaHost = "https://mmg.whatsapp.net"
)

type newsletterNames struct {
	mu    sync.Mutex
	names map[string]string // channel JID -> name
	at    time.Time         // last attempt, failed ones too
	err   error
}

// get returns the known names, asking fetch when they are too old. unnamed says
// that some channel still has no name.
func (n *newsletterNames) get(now time.Time, unnamed bool, fetch func() ([]*types.NewsletterMetadata, error)) (map[string]string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	ttl := newsletterNamesTTL
	if unnamed || n.err != nil {
		ttl = newsletterNamesRetry
	}
	if !n.at.IsZero() && now.Sub(n.at) < ttl {
		return n.names, n.err
	}
	n.at = now
	var metas []*types.NewsletterMetadata
	metas, n.err = fetch()
	if n.err != nil {
		return n.names, n.err
	}
	n.names = make(map[string]string, len(metas))
	for _, meta := range metas {
		if meta == nil {
			continue
		}
		if name := strings.TrimSpace(meta.ThreadMeta.Name.Text); name != "" {
			n.names[meta.ID.String()] = name
		}
	}
	return n.names, nil
}

// enrichNewsletters names the followed channels in the directory and in their
// chat rows. Best-effort, like enrichGroups. A store without channels asks
// WhatsApp nothing.
func (c *Client) enrichNewsletters(ctx context.Context, store *database.MessageStore, byJID map[string]*database.Identity) {
	if !c.IsConnected() {
		return
	}
	channels, unnamed := newsletterRows(byJID)
	if len(channels) == 0 {
		return
	}
	names, err := c.newsletters.get(time.Now(), unnamed, func() ([]*types.NewsletterMetadata, error) {
		return c.GetSubscribedNewsletters(ctx)
	})
	if err != nil {
		c.logger.Debugf("[IDENTITY] channel names skipped: %v", err)
	}
	for jid, name := range applyNewsletterNames(channels, names) {
		if err := store.RenameChat(jid, name); err != nil {
			c.logger.Warnf("Failed to name channel %s: %v", jid, err)
		}
	}
}

func newsletterRows(byJID map[string]*database.Identity) (rows []*database.Identity, unnamed bool) {
	for _, row := range byJID {
		if row.Kind != "newsletter" {
			continue
		}
		rows = append(rows, row)
		if row.ChatName == "" || strings.HasPrefix(row.JID, row.ChatName+"@") {
			unnamed = true
		}
	}
	return rows, unnamed
}

// applyNewsletterNames fills the directory rows and returns the chats whose
// stored name has to change.
func applyNewsletterNames(rows []*database.Identity, names map[string]string) map[string]string {
	renames := make(map[string]string)
	for _, row := range rows {
		name := names[row.JID]
		if name == "" {
			continue
		}
		if row.ChatName != name {
			renames[row.JID] = name
		}
		row.FullName = name
		row.ChatName = name
	}
	return renames
}

// newsletterPicture looks a channel's picture up in its metadata: the profile
// picture query is for people and groups.
func (c *Client) newsletterPicture(ctx context.Context, jid types.JID, preview bool) (*localTypes.ProfilePictureInfo, error) {
	meta, err := c.GetNewsletterInfo(ctx, jid)
	if err != nil {
		return nil, fmt.Errorf("failed to get channel info: %w", err)
	}
	if meta == nil {
		return nil, nil
	}
	return pictureOfNewsletter(meta, preview), nil
}

// pictureOfNewsletter picks the wanted size, or the other one when it is
// missing; nil when the channel has no picture.
func pictureOfNewsletter(meta *types.NewsletterMetadata, preview bool) *localTypes.ProfilePictureInfo {
	small, full := &meta.ThreadMeta.Preview, meta.ThreadMeta.Picture
	order := []*types.ProfilePictureInfo{full, small}
	if preview {
		order = []*types.ProfilePictureInfo{small, full}
	}
	for _, pic := range order {
		if pic == nil {
			continue
		}
		url := pic.URL
		if url == "" && strings.HasPrefix(pic.DirectPath, "/") {
			url = newsletterMediaHost + pic.DirectPath
		}
		if url != "" {
			return &localTypes.ProfilePictureInfo{URL: url, ID: pic.ID, Type: pic.Type, DirectPath: pic.DirectPath}
		}
	}
	return nil
}
