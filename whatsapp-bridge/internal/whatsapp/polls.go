package whatsapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"whatsapp-bridge/internal/antiban"
	"whatsapp-bridge/internal/database"
	bridgeTypes "whatsapp-bridge/internal/types"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// resolvePollVoteContent decrypts an incoming poll-vote event and renders it as readable
// message content, e.g. "[Poll Vote: Expected — dev/test, no action needed]".
//
// WhatsApp's poll protocol never transmits option text for a vote, only SHA-256 hashes of the
// selected option(s) (see whatsmeow's DecryptPollVote docs) — so this has two jobs, not one:
// decrypt the vote via the poll's message secret (which whatsmeow's SDK already persisted
// automatically when the poll was sent, nothing extra needed there), then match each selected
// hash against the original poll's option list, which this bridge must have stored itself (see
// HandleMessage's PollCreationMessage branch and CreatePoll). If either step can't complete —
// the secret isn't in the local store, or the original poll's options were never captured — this
// returns a descriptive placeholder instead of silently dropping the vote, which is what
// happened before this existed: no content, no media, message discarded with no trace anywhere.
func (c *Client) resolvePollVoteContent(messageStore *database.MessageStore, msg *events.Message) string {
	ctx := context.Background()

	vote, err := c.DecryptPollVote(ctx, msg)
	if err != nil {
		c.logger.Warnf("Failed to decrypt poll vote %s: %v", msg.Info.ID, err)
		return "[Poll Vote: could not decrypt]"
	}

	pollMsgID := msg.Message.GetPollUpdateMessage().GetPollCreationMessageKey().GetID()
	// The key HandleMessage stored the poll under: a one-to-one chat can arrive under its LID.
	chatJID := c.NormalizeChatJID(msg.Info.Chat).String()
	options, err := messageStore.GetPollOptions(pollMsgID, chatJID)
	if err != nil {
		c.logger.Warnf("Failed to look up options for poll %s: %v", pollMsgID, err)
		return "[Poll Vote: decrypted, but couldn't look up the original poll's options]"
	}
	if len(options) == 0 {
		return "[Poll Vote: decrypted, but this bridge never saw the original poll's options]"
	}

	selected := matchSelectedOptions(options, vote.GetSelectedOptions())

	// Record this as the voter's CURRENT answer, not just a line in the message history: a
	// history row alone means "what does this poll currently show" requires finding the newest
	// row per voter yourself. This upsert keeps exactly one row per voter that's always the
	// latest, ordered by WhatsApp's own SenderTimestampMS so a late-arriving stale vote can never
	// clobber a newer one. Runs for retractions too (selected == nil) — "voted, now selected
	// nothing" is a real state, not the same as "never voted."
	voteTimestampMS := msg.Message.GetPollUpdateMessage().GetSenderTimestampMS()
	if err := messageStore.UpsertPollCurrentVote(pollMsgID, chatJID, c.reactorSender(msg.Info.Sender, msg.Info.SenderAlt), selected, voteTimestampMS); err != nil {
		c.logger.Warnf("Failed to record current vote for poll %s: %v", pollMsgID, err)
	}

	if len(selected) == 0 {
		// A valid, empty selection is how WhatsApp represents retracting a vote.
		return "[Poll Vote: retracted]"
	}
	return fmt.Sprintf("[Poll Vote: %s]", strings.Join(selected, ", "))
}

// pollCreation returns the poll a message creates, or nil. WhatsApp has moved polls to a new
// field several times (V2 for announcement groups, V3 for single choice, V5 and V6 since, V4
// wrapped in another message), all with the same content. Reading only the first one dropped
// every poll current apps send.
func pollCreation(msg *waE2E.Message) *waE2E.PollCreationMessage {
	if msg == nil {
		return nil
	}
	for _, poll := range []*waE2E.PollCreationMessage{
		msg.GetPollCreationMessage(), msg.GetPollCreationMessageV2(), msg.GetPollCreationMessageV3(),
		msg.GetPollCreationMessageV5(), msg.GetPollCreationMessageV6(),
	} {
		if poll != nil {
			return poll
		}
	}
	if inner := msg.GetPollCreationMessageV4().GetMessage(); inner != nil && inner.GetPollCreationMessageV4() == nil {
		return pollCreation(inner)
	}
	return nil
}

// storePoll keeps the options of a poll creation message; any other message is left alone.
func (c *Client) storePoll(messageStore *database.MessageStore, messageID, chatJID string, msg *waE2E.Message) {
	poll := pollCreation(msg)
	if poll == nil {
		return
	}
	names := make([]string, 0, len(poll.GetOptions()))
	for _, opt := range poll.GetOptions() {
		names = append(names, opt.GetOptionName())
	}
	if err := messageStore.StorePollOptions(messageID, chatJID, names, int(poll.GetSelectableOptionsCount())); err != nil {
		c.logger.Warnf("Failed to store poll options for %s: %v", messageID, err)
	}
}

// checkVote refuses a selection WhatsApp would silently ignore: an unknown option, one picked
// twice, or more than the poll allows. An empty selection takes the vote back.
func checkVote(options, selected []string, selectable int) error {
	known := make(map[string]bool, len(options))
	for _, o := range options {
		known[o] = true
	}
	for _, s := range selected {
		if !known[s] {
			return errors.New("that is not an option of this poll")
		}
		known[s] = false // a second pick of the same option is refused too
	}
	if selectable > 0 && len(selected) > selectable {
		return fmt.Errorf("this poll allows %d option(s)", selectable)
	}
	return nil
}

// pollInfo describes a stored poll the way its vote must be encrypted. The form of the sender
// (phone or LID) matters: it decides which of our own two addresses the vote is signed with.
func (c *Client) pollInfo(ctx context.Context, messageStore *database.MessageStore, chat types.JID, chatJID, pollID string) (*types.MessageInfo, error) {
	stored, fromMe, err := messageStore.GetMessageSender(pollID, chatJID)
	if err != nil {
		return nil, fmt.Errorf("poll %s not found in this chat", pollID)
	}
	var senders []types.JID
	if fromMe {
		senders = []types.JID{c.Store.GetJID().ToNonAD(), c.Store.GetLID().ToNonAD()}
	} else {
		sender, err := participantJID(stored, chatJID, c.knownLIDFunc(messageStore))
		if err != nil {
			return nil, fmt.Errorf("cannot resolve sender of poll %s: %w", pollID, err)
		}
		senders = []types.JID{sender}
	}
	for _, sender := range senders {
		if sender.IsEmpty() {
			continue
		}
		secret, realSender, err := c.Store.MsgSecrets.GetMessageSecret(ctx, chat, sender, types.MessageID(pollID))
		if err != nil {
			return nil, fmt.Errorf("look up poll key: %w", err)
		}
		if secret != nil {
			// BuildPollVote signs with our LID or our phone number to match this sender, and the
			// reader checks it against the form our message arrives under. One-to-one messages
			// always go out under our LID, so there the sender has to be named by LID too; the
			// key lookup still finds the secret, whichever form it was saved under.
			if chat.Server != types.GroupServer && realSender.Server == types.DefaultUserServer {
				if fromMe {
					realSender = c.Store.GetLID().ToNonAD()
				} else if lid, err := c.Store.GetAltJID(ctx, realSender); err == nil && !lid.IsEmpty() {
					realSender = lid.ToNonAD()
				}
			}
			return &types.MessageInfo{
				MessageSource: types.MessageSource{
					Chat: chat, Sender: realSender, IsFromMe: fromMe, IsGroup: chat.Server == types.GroupServer,
				},
				ID: types.MessageID(pollID),
			}, nil
		}
	}
	return nil, errors.New("this device does not have the key of this poll, so it can only be answered on the phone")
}

// VotePollWithOptions sets our own answer on a poll. Options is the whole selection, not a change
// to it: an empty one takes the vote back.
func (c *Client) VotePollWithOptions(ctx context.Context, messageStore *database.MessageStore, opts VoteOptions) bridgeTypes.SendResult {
	if !c.IsConnected() {
		return failed(newSendError(SendErrNotConnected, "not connected to WhatsApp"), "")
	}
	chat, err := types.ParseJID(opts.ChatJID)
	if err != nil {
		return failed(newSendError(SendErrInvalid, "invalid chat JID: %w", err), "")
	}
	if se := c.checkAllowlist(chat); se != nil {
		return failed(se, "")
	}
	msg, se := c.buildVote(ctx, messageStore, chat, opts)
	if se != nil {
		return failed(se, "")
	}
	// A vote rides on an existing message, like a reaction, and is limited like one.
	req := c.antibanRequest(messageStore, antiban.Reaction, chat, 0)
	if err := c.antiban.Precheck(req); err != nil {
		return failed(classify(err, "antiban blocked vote: %w"), "")
	}
	c.GoOnlineBriefly()
	if err := c.antiban.BeforeSend(ctx, req); err != nil {
		return failed(classify(err, "antiban blocked vote: %w"), "")
	}
	voteID := c.prepareMessageID(opts.MessageID, opts.BeforeDispatch)
	resp, err := c.Client.SendMessage(ctx, chat, msg, whatsmeow.SendRequestExtra{ID: voteID})
	if err != nil {
		return failed(c.sendFailure(chat, antiban.Reaction, err, "failed to send vote: %w"), string(voteID))
	}
	c.antiban.AfterSend(antiban.Reaction)
	// whatsmeow does not echo our own sends back as events, so record the vote here.
	if err := messageStore.UpsertPollCurrentVote(
		opts.PollID, opts.ChatJID, StoredSender(*c.Store.ID), opts.Options, msg.GetPollUpdateMessage().GetSenderTimestampMS(),
	); err != nil {
		c.logger.Warnf("Failed to store own vote on poll %s: %v", opts.PollID, err)
	}
	return bridgeTypes.SendResult{Success: true, MessageID: string(resp.ID), Timestamp: resp.Timestamp}
}

// buildVote checks the selection against the stored poll and encrypts it.
func (c *Client) buildVote(ctx context.Context, messageStore *database.MessageStore, chat types.JID, opts VoteOptions) (*waE2E.Message, *SendError) {
	options, err := messageStore.GetPollOptions(opts.PollID, opts.ChatJID)
	if err != nil {
		return nil, newSendError(SendErrUpstream, "read poll options: %w", err)
	}
	if len(options) == 0 {
		return nil, newSendError(SendErrInvalid, "poll %s is unknown in this chat", opts.PollID)
	}
	selectable, err := messageStore.GetPollSelectable(opts.PollID, opts.ChatJID)
	if err != nil {
		return nil, newSendError(SendErrUpstream, "read poll limit: %w", err)
	}
	if err := checkVote(options, opts.Options, selectable); err != nil {
		return nil, newSendError(SendErrInvalid, "%w", err)
	}
	info, err := c.pollInfo(ctx, messageStore, chat, opts.ChatJID, opts.PollID)
	if err != nil {
		return nil, newSendError(SendErrInvalid, "%w", err)
	}
	msg, err := c.BuildPollVote(ctx, info, opts.Options)
	if err != nil {
		return nil, newSendError(SendErrInvalid, "cannot encrypt vote: %w", err)
	}
	return msg, nil
}

// matchSelectedOptions maps a poll vote's selected-option hashes back to their plaintext option
// names, by hashing each known option the same way WhatsApp does (raw SHA-256, no salt — see
// whatsmeow's HashPollOptions) and comparing. Preserves the original poll's option order rather
// than the order votes arrived in, and silently ignores any hash that doesn't match a known
// option (defensive: a stale/mismatched local option list should degrade, not error out).
func matchSelectedOptions(options []string, selectedHashes [][]byte) []string {
	var matched []string
	for _, opt := range options {
		hash := sha256.Sum256([]byte(opt))
		for _, selected := range selectedHashes {
			if bytes.Equal(hash[:], selected) {
				matched = append(matched, opt)
				break
			}
		}
	}
	return matched
}
