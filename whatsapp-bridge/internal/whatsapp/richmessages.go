package whatsapp

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"whatsapp-bridge/internal/database"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Business messages, events and the other kinds with no plain text field.
// Before these were read, HandleMessage saw no text and no media and dropped
// them without a trace. The business part follows openclaw/wacli (MIT,
// Copyright (c) 2026 Peter Steinberger).

const (
	unsupportedText = "[Unsupported message: open WhatsApp on your phone to see it]"
	viewOnceText    = "[View once message: open it on your phone]"
)

// extractRichText returns readable text for those kinds, or "".
func extractRichText(msg *waE2E.Message) string {
	if ptv := msg.GetPtvMessage(); ptv != nil {
		return ptv.GetCaption()
	}
	if ev := msg.GetEventMessage(); ev != nil {
		return eventText(ev)
	}
	if loc := msg.GetLiveLocationMessage(); loc != nil {
		return joinLines(fmt.Sprintf("[Live location: %.5f, %.5f]", loc.GetDegreesLatitude(), loc.GetDegreesLongitude()), loc.GetCaption())
	}
	if inv := msg.GetGroupInviteMessage(); inv != nil {
		link := ""
		if code := inv.GetInviteCode(); code != "" {
			link = "https://chat.whatsapp.com/" + code
		}
		return joinLines(labelled("Group invite", inv.GetGroupName()), inv.GetCaption(), link)
	}
	if pack := msg.GetStickerPackMessage(); pack != nil {
		return joinLines(labelled("Sticker pack", pack.GetName()), pack.GetCaption())
	}
	if call := msg.GetScheduledCallCreationMessage(); call != nil {
		when := ""
		if ms := call.GetScheduledTimestampMS(); ms > 0 {
			when = eventTime(time.UnixMilli(ms))
		}
		return joinLines(labelled("Scheduled call", call.GetTitle()), when)
	}
	if order := msg.GetOrderMessage(); order != nil {
		return joinLines(labelled("Order", order.GetOrderTitle()), order.GetMessage())
	}
	if product := msg.GetProductMessage(); product != nil {
		p := product.GetProduct()
		return joinLines(labelled("Product", p.GetTitle()), product.GetBody(), p.GetDescription(), product.GetFooter(), p.GetURL())
	}
	return businessText(msg)
}

func businessText(msg *waE2E.Message) string {
	if tmpl := msg.GetTemplateMessage(); tmpl != nil {
		return templateText(tmpl)
	}
	if hsm := msg.GetHighlyStructuredMessage(); hsm != nil {
		return templateText(hsm.GetHydratedHsm())
	}
	if m := msg.GetButtonsMessage(); m != nil {
		lines := []string{m.GetText(), m.GetContentText(), m.GetFooterText()}
		for _, b := range m.GetButtons() {
			lines = append(lines, button(b.GetButtonText().GetDisplayText(), ""))
		}
		return joinLines(lines...)
	}
	if m := msg.GetInteractiveMessage(); m != nil {
		return interactiveText(m)
	}
	if m := msg.GetListMessage(); m != nil {
		lines := []string{m.GetTitle(), m.GetDescription()}
		for _, sec := range m.GetSections() {
			for _, row := range sec.GetRows() {
				lines = append(lines, button(row.GetTitle(), row.GetDescription()))
			}
		}
		return joinLines(append(lines, m.GetFooterText())...)
	}
	// What someone picked from one of the above.
	if m := msg.GetButtonsResponseMessage(); m != nil {
		return m.GetSelectedDisplayText()
	}
	if m := msg.GetTemplateButtonReplyMessage(); m != nil {
		return m.GetSelectedDisplayText()
	}
	if m := msg.GetListResponseMessage(); m != nil {
		return m.GetTitle()
	}
	if m := msg.GetInteractiveResponseMessage(); m != nil {
		return m.GetBody().GetText()
	}
	return ""
}

func hydratedTemplate(tmpl *waE2E.TemplateMessage) *waE2E.TemplateMessage_HydratedFourRowTemplate {
	if h := tmpl.GetHydratedFourRowTemplate(); h != nil {
		return h
	}
	return tmpl.GetHydratedTemplate()
}

func templateText(tmpl *waE2E.TemplateMessage) string {
	h := hydratedTemplate(tmpl)
	if h == nil {
		return interactiveText(tmpl.GetInteractiveMessageTemplate())
	}
	lines := []string{h.GetHydratedTitleText(), h.GetHydratedContentText(), h.GetHydratedFooterText()}
	for _, b := range h.GetHydratedButtons() {
		switch {
		case b.GetUrlButton() != nil:
			lines = append(lines, button(b.GetUrlButton().GetDisplayText(), b.GetUrlButton().GetURL()))
		case b.GetCallButton() != nil:
			lines = append(lines, button(b.GetCallButton().GetDisplayText(), b.GetCallButton().GetPhoneNumber()))
		case b.GetQuickReplyButton() != nil:
			lines = append(lines, button(b.GetQuickReplyButton().GetDisplayText(), ""))
		}
	}
	return joinLines(lines...)
}

func interactiveText(m *waE2E.InteractiveMessage) string {
	if m == nil {
		return ""
	}
	lines := []string{m.GetHeader().GetTitle(), m.GetHeader().GetSubtitle(), m.GetBody().GetText(), m.GetFooter().GetText()}
	for _, b := range m.GetNativeFlowMessage().GetButtons() {
		var p struct {
			DisplayText string `json:"display_text"`
			URL         string `json:"url"`
			PhoneNumber string `json:"phone_number"`
			CopyCode    string `json:"copy_code"`
		}
		if json.Unmarshal([]byte(b.GetButtonParamsJSON()), &p) != nil {
			continue
		}
		target := p.URL
		if target == "" {
			target = p.PhoneNumber
		}
		if target == "" {
			target = p.CopyCode
		}
		lines = append(lines, button(p.DisplayText, target))
	}
	for _, card := range m.GetCarouselMessage().GetCards() {
		// One level only: a card inside a card is not something WhatsApp
		// shows, and following it would let a sender pick the depth.
		if card.GetCarouselMessage() == nil {
			lines = append(lines, interactiveText(card))
		}
	}
	return joinLines(lines...)
}

func eventText(ev *waE2E.EventMessage) string {
	label := "Event"
	if ev.GetIsCanceled() {
		label = "Cancelled event"
	}
	when := ""
	if start := ev.GetStartTime(); start > 0 {
		when = eventTime(time.Unix(start, 0))
		if end := ev.GetEndTime(); end > start {
			when += " to " + eventTime(time.Unix(end, 0))
		}
	}
	place := ev.GetLocation().GetName()
	if place == "" {
		place = ev.GetLocation().GetAddress()
	}
	return joinLines(labelled(label, ev.GetName()), when, place, ev.GetDescription(), ev.GetJoinLink())
}

func eventTime(t time.Time) string { return t.Local().Format("Mon 2 Jan 2006 15:04") }

func labelled(label, value string) string {
	if value = strings.TrimSpace(value); value == "" {
		return "[" + label + "]"
	}
	return "[" + label + ": " + value + "]"
}

func button(label, target string) string {
	label, target = strings.TrimSpace(label), strings.TrimSpace(target)
	switch {
	case label == "" && target == "":
		return ""
	case label == "":
		return "• " + target
	case target == "":
		return "• " + label
	}
	return "• " + label + ": " + target
}

func joinLines(lines ...string) string {
	kept := make([]string, 0, len(lines))
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			kept = append(kept, l)
		}
	}
	return strings.Join(kept, "\n")
}

// attachedMedia returns the photo, video or file at the top of a business
// message as a plain message of that kind, or nil.
func attachedMedia(msg *waE2E.Message) *waE2E.Message {
	type header interface {
		GetImageMessage() *waE2E.ImageMessage
		GetVideoMessage() *waE2E.VideoMessage
		GetDocumentMessage() *waE2E.DocumentMessage
	}
	pick := func(h header) *waE2E.Message {
		switch {
		case h.GetDocumentMessage() != nil:
			return &waE2E.Message{DocumentMessage: h.GetDocumentMessage()}
		case h.GetImageMessage() != nil:
			return &waE2E.Message{ImageMessage: h.GetImageMessage()}
		case h.GetVideoMessage() != nil:
			return &waE2E.Message{VideoMessage: h.GetVideoMessage()}
		}
		return nil
	}
	tmpl := msg.GetTemplateMessage()
	if tmpl == nil {
		tmpl = msg.GetHighlyStructuredMessage().GetHydratedHsm()
	}
	if h := hydratedTemplate(tmpl); h != nil {
		return pick(h)
	}
	if im := tmpl.GetInteractiveMessageTemplate(); im != nil {
		return pick(im.GetHeader())
	}
	if im := msg.GetInteractiveMessage(); im != nil {
		return pick(im.GetHeader())
	}
	if b := msg.GetButtonsMessage(); b != nil {
		return pick(b)
	}
	if img := msg.GetProductMessage().GetProduct().GetProductImage(); img != nil {
		return &waE2E.Message{ImageMessage: img}
	}
	return nil
}

// silentKinds are messages between apps, or about another message. WhatsApp
// shows no bubble for them either, so they get no placeholder.
var silentKinds = map[protoreflect.Name]bool{
	"senderKeyDistributionMessage": true, "fastRatchetKeySenderKeyDistributionMessage": true,
	// Text that is there but empty.
	"conversation": true, "extendedTextMessage": true,
	"messageContextInfo": true, "protocolMessage": true, "deviceSentMessage": true, "chat": true, "call": true,
	"reactionMessage": true, "encReactionMessage": true, "pollUpdateMessage": true, "pollAddOptionMessage": true,
	"encEventResponseMessage": true, "secretEncryptedMessage": true, "conditionalRevealMessage": true,
	"keepInChatMessage": true, "pinInChatMessage": true, "stickerSyncRmrMessage": true, "callLogMesssage": true,
	"bcallMessage": true, "scheduledCallEditMessage": true, "placeholderMessage": true,
	// The photos of an album, the HD copy of a photo and the picture of an
	// event or poll option belong to messages that arrive on their own.
	"albumMessage": true, "associatedChildMessage": true, "eventCoverImage": true, "pollCreationOptionImageMessage": true,
	"messageHistoryBundle": true, "messageHistoryNotice": true, "groupRootKeyShare": true, "rootSecretDistributeMessage": true,
	"limitSharingMessage": true, "statusNotificationMessage": true, "statusLinkPreviewMetadata": true,
	"botPlatformRegistrationSuccessMessage": true, "botTaskMessage": true, "acp2SettingMessage": true,
	"splitPaymentUpdateMessage": true, "requestLocationUpdateMessage": true, "vpcRequestMessage": true,
	"encCommentMessage": true, "newsletterAdminProfileMessage": true, "newsletterAdminProfileStatusMessage": true,
}

// unreadableKinds names what msg carries, split into kinds a person would see
// in WhatsApp and kinds nobody sees.
func unreadableKinds(msg *waE2E.Message) (visible, silent []string) {
	if msg == nil {
		return nil, nil
	}
	msg.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if silentKinds[fd.Name()] {
			silent = append(silent, string(fd.Name()))
		} else {
			visible = append(visible, string(fd.Name()))
		}
		return true
	})
	if len(msg.ProtoReflect().GetUnknown()) > 0 {
		// Newer than the library: no way to tell whether it is a message at all.
		silent = append(silent, "unknown field")
	}
	return visible, silent
}

// placeholderFor returns the text to store for a message that has no readable
// content, or "" when there is nothing to show. The kind is logged either way,
// never the content, so a dropped kind can be found.
func (c *Client) placeholderFor(chat types.JID, id string, msg *waE2E.Message) string {
	visible, silent := unreadableKinds(msg)
	if len(visible) == 0 || chat.Server == types.BroadcastServer {
		c.logger.Debugf("Not stored: message %s holds only %v %v", id, visible, silent)
		return ""
	}
	c.logger.Infof("Message %s has a kind the bridge cannot read: %v", id, visible)
	return unsupportedText
}

// HandleUndecryptable stores a stand-in for a view once message. WhatsApp keeps
// those from linked devices, so nothing else ever arrives for it. Other
// undecryptable messages are asked for again by whatsmeow and arrive later.
func (c *Client) HandleUndecryptable(messageStore *database.MessageStore, webhookManager interface{}, evt *events.UndecryptableMessage) {
	if !evt.IsUnavailable || evt.UnavailableType != events.UnavailableTypeViewOnce || evt.Info.Chat.Server == types.BroadcastServer {
		return
	}
	text := viewOnceText
	c.HandleMessage(messageStore, webhookManager, &events.Message{Info: evt.Info, Message: &waE2E.Message{Conversation: &text}})
}
