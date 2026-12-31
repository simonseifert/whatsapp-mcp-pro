package whatsapp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"
	"unicode"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// ExtractTextContent extracts text content from a WhatsApp message.
//
// Reactions and poll votes are stored as text rows with a marker in front, and
// readers leave those rows out of the chat. A person can type the same marker,
// so typed text that starts with one gets an invisible character in front:
// nobody can send a message that the chat then does not show.
func ExtractTextContent(msg *waE2E.Message) string {
	text := extractText(msg)
	// Only the reaction's own text is exempt: a crafted message can carry a
	// reaction next to words.
	if r := msg.GetReactionMessage(); r != nil && text == fmt.Sprintf("[Reaction: %s]", r.GetText()) {
		return text
	}
	for _, marker := range []string{"[Reaction:", "[Poll Vote:"} {
		if len(text) >= len(marker) && strings.EqualFold(text[:len(marker)], marker) {
			return "\u200b" + text
		}
	}
	return text
}

func extractText(msg *waE2E.Message) string {
	if msg == nil {
		return ""
	}

	// Plain text
	if text := msg.GetConversation(); text != "" {
		return text
	}

	// Rich text / links
	if ext := msg.GetExtendedTextMessage(); ext != nil {
		if text := ext.GetText(); text != "" {
			return text
		}
	}

	// Media captions
	if img := msg.GetImageMessage(); img != nil {
		if caption := img.GetCaption(); caption != "" {
			return caption
		}
	}
	if vid := msg.GetVideoMessage(); vid != nil {
		if caption := vid.GetCaption(); caption != "" {
			return caption
		}
	}
	if doc := msg.GetDocumentMessage(); doc != nil {
		if caption := doc.GetCaption(); caption != "" {
			return caption
		}
		if title := doc.GetTitle(); title != "" {
			return title
		}
	}

	// Location
	if loc := msg.GetLocationMessage(); loc != nil {
		if name := loc.GetName(); name != "" {
			return fmt.Sprintf("[Location: %s]", name)
		}
		return fmt.Sprintf("[Location: %.5f, %.5f]", loc.GetDegreesLatitude(), loc.GetDegreesLongitude())
	}

	// Contact card
	if contact := msg.GetContactMessage(); contact != nil {
		return contactCardContent(contact)
	}
	if arr := msg.GetContactsArrayMessage(); arr != nil {
		var blocks []string
		for _, c := range arr.GetContacts() {
			if len(blocks) >= maxContactCards {
				break // the wa-app parser takes no trailer line, so extra cards are simply dropped
			}
			if c != nil {
				blocks = append(blocks, contactCardContent(c))
			}
		}
		if len(blocks) > 0 {
			return strings.Join(blocks, "\n\n")
		}
	}

	// Sticker
	if msg.GetStickerMessage() != nil {
		return "[Sticker]"
	}

	// Poll
	if poll := pollCreation(msg); poll != nil {
		if q := poll.GetName(); q != "" {
			return fmt.Sprintf("[Poll: %s]", q)
		}
	}

	// Reaction (stores emoji + referenced message)
	if reaction := msg.GetReactionMessage(); reaction != nil {
		if emoji := reaction.GetText(); emoji != "" {
			return fmt.Sprintf("[Reaction: %s]", emoji)
		}
	}

	return extractRichText(msg)
}

// ExtractMediaInfo extracts media information from a WhatsApp message
func ExtractMediaInfo(msg *waE2E.Message) (mediaType string, filename string, url string, directPath string, mediaKey []byte, fileSHA256 []byte, fileEncSHA256 []byte, fileLength uint64) {
	if msg == nil {
		return "", "", "", "", nil, nil, nil, 0
	}

	// Check for image message
	if img := msg.GetImageMessage(); img != nil {
		return "image", "image_" + time.Now().Format("20060102_150405") + ".jpg",
			img.GetURL(), img.GetDirectPath(), img.GetMediaKey(), img.GetFileSHA256(), img.GetFileEncSHA256(), img.GetFileLength()
	}

	// Check for video message
	if vid := msg.GetVideoMessage(); vid != nil {
		return "video", "video_" + time.Now().Format("20060102_150405") + ".mp4",
			vid.GetURL(), vid.GetDirectPath(), vid.GetMediaKey(), vid.GetFileSHA256(), vid.GetFileEncSHA256(), vid.GetFileLength()
	}

	// A round video message is encrypted and downloaded like any video
	if ptv := msg.GetPtvMessage(); ptv != nil {
		return ExtractMediaInfo(&waE2E.Message{VideoMessage: ptv})
	}

	// Check for audio message
	if aud := msg.GetAudioMessage(); aud != nil {
		return "audio", "audio_" + time.Now().Format("20060102_150405") + ".ogg",
			aud.GetURL(), aud.GetDirectPath(), aud.GetMediaKey(), aud.GetFileSHA256(), aud.GetFileEncSHA256(), aud.GetFileLength()
	}

	// Check for sticker message (WebP; encrypted with the image media keys)
	if st := msg.GetStickerMessage(); st != nil {
		return "sticker", "sticker_" + time.Now().Format("20060102_150405") + ".webp",
			st.GetURL(), st.GetDirectPath(), st.GetMediaKey(), st.GetFileSHA256(), st.GetFileEncSHA256(), st.GetFileLength()
	}

	// Check for document message
	if doc := msg.GetDocumentMessage(); doc != nil {
		filename := doc.GetFileName()
		if filename == "" {
			filename = "document_" + time.Now().Format("20060102_150405")
		}
		return "document", filename,
			doc.GetURL(), doc.GetDirectPath(), doc.GetMediaKey(), doc.GetFileSHA256(), doc.GetFileEncSHA256(), doc.GetFileLength()
	}

	if attached := attachedMedia(msg); attached != nil {
		return ExtractMediaInfo(attached)
	}

	return "", "", "", "", nil, nil, nil, 0
}

// messageContextInfo returns the ContextInfo (quote, forward flags) of whichever message kind carries it.
func messageContextInfo(msg *waE2E.Message) *waE2E.ContextInfo {
	if msg == nil {
		return nil
	}
	switch {
	case msg.GetExtendedTextMessage() != nil:
		return msg.GetExtendedTextMessage().GetContextInfo()
	case msg.GetImageMessage() != nil:
		return msg.GetImageMessage().GetContextInfo()
	case msg.GetVideoMessage() != nil:
		return msg.GetVideoMessage().GetContextInfo()
	case msg.GetDocumentMessage() != nil:
		return msg.GetDocumentMessage().GetContextInfo()
	case msg.GetAudioMessage() != nil:
		return msg.GetAudioMessage().GetContextInfo()
	case msg.GetStickerMessage() != nil:
		return msg.GetStickerMessage().GetContextInfo()
	case msg.GetPtvMessage() != nil:
		return msg.GetPtvMessage().GetContextInfo()
	case msg.GetLocationMessage() != nil:
		return msg.GetLocationMessage().GetContextInfo()
	case msg.GetContactMessage() != nil:
		return msg.GetContactMessage().GetContextInfo()
	case msg.GetEventMessage() != nil:
		return msg.GetEventMessage().GetContextInfo()
	case msg.GetButtonsMessage() != nil:
		return msg.GetButtonsMessage().GetContextInfo()
	case msg.GetInteractiveMessage() != nil:
		return msg.GetInteractiveMessage().GetContextInfo()
	case msg.GetListMessage() != nil:
		return msg.GetListMessage().GetContextInfo()
	case msg.GetTemplateMessage() != nil:
		return msg.GetTemplateMessage().GetContextInfo()
	case msg.GetButtonsResponseMessage() != nil:
		return msg.GetButtonsResponseMessage().GetContextInfo()
	case msg.GetTemplateButtonReplyMessage() != nil:
		return msg.GetTemplateButtonReplyMessage().GetContextInfo()
	case msg.GetListResponseMessage() != nil:
		return msg.GetListResponseMessage().GetContextInfo()
	case msg.GetInteractiveResponseMessage() != nil:
		return msg.GetInteractiveResponseMessage().GetContextInfo()
	}
	return nil
}

// ExtractQuotedContext returns the stanza ID and participant of the quoted/replied-to message.
func ExtractQuotedContext(msg *waE2E.Message) (stanzaID string, participant string) {
	ctx := messageContextInfo(msg)
	return ctx.GetStanzaID(), ctx.GetParticipant()
}

// ReplyContext is what gets persisted next to a message so readers of the store can see what it
// replied to and whether it was forwarded. Before this, only webhooks ever saw the quote.
type ReplyContext struct {
	QuotedID     string
	QuotedSender string
	QuotedText   string // text/caption of the quoted message, or "[image]" etc. when it has none
	IsForwarded  bool
	// MentionedJIDs are the people the message @-mentioned: bare user JIDs
	// (device and agent dropped, a LID kept as a LID), de-duplicated. nil when none.
	MentionedJIDs []string
}

// bareMentions normalises ContextInfo.MentionedJID for storage. Entries that
// do not parse as a user JID are dropped.
func bareMentions(raw []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range raw {
		jid, err := types.ParseJID(r)
		if err != nil || jid.User == "" || jid.Server == "" {
			continue
		}
		s := jid.ToNonAD().String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ensureContextInfo returns the message's ContextInfo, creating it when there
// is none; nil for a kind that cannot carry one. A plain Conversation has
// nowhere to put it, so it becomes an ExtendedTextMessage.
func ensureContextInfo(msg *waE2E.Message) *waE2E.ContextInfo {
	if msg == nil {
		return nil
	}
	if msg.Conversation != nil {
		msg.ExtendedTextMessage = &waE2E.ExtendedTextMessage{Text: msg.Conversation}
		msg.Conversation = nil
	}
	var ci **waE2E.ContextInfo
	switch {
	case msg.ExtendedTextMessage != nil:
		ci = &msg.ExtendedTextMessage.ContextInfo
	case msg.ImageMessage != nil:
		ci = &msg.ImageMessage.ContextInfo
	case msg.VideoMessage != nil:
		ci = &msg.VideoMessage.ContextInfo
	case msg.DocumentMessage != nil:
		ci = &msg.DocumentMessage.ContextInfo
	case msg.AudioMessage != nil:
		ci = &msg.AudioMessage.ContextInfo
	case msg.StickerMessage != nil:
		ci = &msg.StickerMessage.ContextInfo
	default:
		return nil
	}
	if *ci == nil {
		*ci = &waE2E.ContextInfo{}
	}
	return *ci
}

// applyForwarded marks a message as forwarded (the "Forwarded" label) by
// setting IsForwarded and ForwardingScore 1 on its ContextInfo.
func applyForwarded(msg *waE2E.Message) {
	if ci := ensureContextInfo(msg); ci != nil {
		ci.IsForwarded = proto.Bool(true)
		ci.ForwardingScore = proto.Uint32(1)
	}
}

// applyMentions tags jids in a text message or media caption, keeping whatever
// the ContextInfo already holds. Without jids the message is left untouched.
func applyMentions(msg *waE2E.Message, jids []string) {
	if len(jids) == 0 {
		return
	}
	if ci := ensureContextInfo(msg); ci != nil {
		ci.MentionedJID = jids
	}
}

// ExtractReplyContext reads quote and forward info from a message's ContextInfo.
func ExtractReplyContext(msg *waE2E.Message) ReplyContext {
	ctx := messageContextInfo(msg)
	if ctx == nil {
		return ReplyContext{}
	}
	rc := ReplyContext{QuotedID: ctx.GetStanzaID(), QuotedSender: ctx.GetParticipant(), IsForwarded: ctx.GetIsForwarded(),
		MentionedJIDs: bareMentions(ctx.GetMentionedJID())}
	if q := ctx.GetQuotedMessage(); q != nil {
		rc.QuotedText = ExtractTextContent(q)
		if rc.QuotedText == "" {
			if mt, _, _, _, _, _, _, _ := ExtractMediaInfo(q); mt != "" {
				rc.QuotedText = "[" + mt + "]"
			}
		}
	}
	return rc
}

// AnalyzeOggOpus tries to extract duration and generate a simple waveform from an Ogg Opus file
func AnalyzeOggOpus(data []byte) (duration uint32, waveform []byte, err error) {
	// Try to detect if this is a valid Ogg file by checking for the "OggS" signature
	// at the beginning of the file
	if len(data) < 4 || string(data[0:4]) != "OggS" {
		return 0, nil, fmt.Errorf("not a valid Ogg file (missing OggS signature)")
	}

	// Parse Ogg pages to find the last page with a valid granule position
	var lastGranule uint64
	var sampleRate uint32 = 48000 // Default Opus sample rate
	var preSkip uint16 = 0
	var foundOpusHead bool

	// Scan through the file looking for Ogg pages
	for i := 0; i < len(data); {
		// Check if we have enough data to read Ogg page header
		if i+27 >= len(data) {
			break
		}

		// Verify Ogg page signature
		if string(data[i:i+4]) != "OggS" {
			// Skip until next potential page
			i++
			continue
		}

		// Extract header fields
		granulePos := binary.LittleEndian.Uint64(data[i+6 : i+14])
		pageSeqNum := binary.LittleEndian.Uint32(data[i+18 : i+22])
		numSegments := int(data[i+26])

		// Extract segment table
		if i+27+numSegments >= len(data) {
			break
		}
		segmentTable := data[i+27 : i+27+numSegments]

		// Calculate page size
		pageSize := 27 + numSegments
		for _, segLen := range segmentTable {
			pageSize += int(segLen)
		}

		// Check if we're looking at an OpusHead packet (should be in first few pages)
		if !foundOpusHead && pageSeqNum <= 1 {
			// Look for "OpusHead" marker in this page
			pageData := data[i : i+pageSize]
			headPos := bytes.Index(pageData, []byte("OpusHead"))
			if headPos >= 0 && headPos+12 < len(pageData) {
				// Found OpusHead, extract sample rate and pre-skip
				// OpusHead format: Magic(8) + Version(1) + Channels(1) + PreSkip(2) + SampleRate(4) + ...
				headPos += 8 // Skip "OpusHead" marker
				// PreSkip is 2 bytes at offset 10
				if headPos+12 <= len(pageData) {
					preSkip = binary.LittleEndian.Uint16(pageData[headPos+10 : headPos+12])
					sampleRate = binary.LittleEndian.Uint32(pageData[headPos+12 : headPos+16])
					foundOpusHead = true
				}
			}
		}

		// Keep track of last valid granule position
		if granulePos != 0 {
			lastGranule = granulePos
		}

		// Move to next page
		i += pageSize
	}

	// Calculate duration based on granule position
	if lastGranule > 0 {
		// Formula for duration: (lastGranule - preSkip) / sampleRate
		durationSeconds := float64(lastGranule-uint64(preSkip)) / float64(sampleRate)
		duration = uint32(math.Ceil(durationSeconds))
	} else {
		// Fallback to rough estimation if granule position not found
		durationEstimate := float64(len(data)) / 2000.0 // Very rough approximation
		duration = uint32(durationEstimate)
	}

	// Make sure we have a reasonable duration (at least 1 second, at most 300 seconds)
	if duration < 1 {
		duration = 1
	} else if duration > 300 {
		duration = 300
	}

	// Generate waveform
	waveform = placeholderWaveform(duration)

	return duration, waveform, nil
}

// min returns the smaller of x or y
func min(x, y int) int {
	if x < y {
		return x
	}
	return y
}

// placeholderWaveform generates a synthetic waveform for WhatsApp voice messages
// that appears natural with some variability based on the duration
func placeholderWaveform(duration uint32) []byte {
	// WhatsApp expects a 64-byte waveform for voice messages
	const waveformLength = 64
	waveform := make([]byte, waveformLength)

	// Seed the random number generator for consistent results with the same duration
	rng := rand.New(rand.NewSource(int64(duration))) //nolint:gosec

	// Create a more natural looking waveform with some patterns and variability
	// rather than completely random values

	// Base amplitude and frequency - longer messages get faster frequency
	baseAmplitude := 35.0
	frequencyFactor := float64(min(int(duration), 120)) / 30.0

	for i := range waveform {
		// Position in the waveform (normalized 0-1)
		pos := float64(i) / float64(waveformLength)

		// Create a wave pattern with some randomness
		// Use multiple sine waves of different frequencies for more natural look
		val := baseAmplitude * math.Sin(pos*math.Pi*frequencyFactor*8)
		val += (baseAmplitude / 2) * math.Sin(pos*math.Pi*frequencyFactor*16)

		// Add some randomness to make it look more natural
		val += (rng.Float64() - 0.5) * 15

		// Add some fade-in and fade-out effects
		fadeInOut := math.Sin(pos * math.Pi)
		val = val * (0.7 + 0.3*fadeInOut)

		// Center around 50 (typical voice baseline)
		val = val + 50

		// Ensure values stay within WhatsApp's expected range (0-100)
		if val < 0 {
			val = 0
		} else if val > 100 {
			val = 100
		}

		waveform[i] = byte(val)
	}

	return waveform
}

// maxContactPhones caps the phone numbers kept per contact card, so a hostile vCard cannot bloat a stored message.
const maxContactPhones = 20

// maxContactCards caps the cards kept from one contacts array message.
const maxContactCards = 10

// contactCardContent renders a shared contact as "[Contact: <name>]" followed by one "\n📞 <number>" line per
// TEL entry of its vCard. The wa-app chat view parses exactly this format.
func contactCardContent(c *waE2E.ContactMessage) string {
	name, phones := parseVCard(c.GetVcard())
	if n := cleanContactField(c.GetDisplayName()); n != "" {
		name = n
	}
	if name == "" {
		name = "Contact"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Contact: %s]", name)
	for _, p := range phones {
		b.WriteString("\n📞 " + p)
	}
	return b.String()
}

// parseVCard returns the FN value and up to maxContactPhones TEL values of a vCard. It unfolds RFC 6350 continuation
// lines, ignores property groups ("item1.TEL") and parameters, and takes a TEL value after the last colon so that
// "TEL;VALUE=uri:tel:+385..." yields the bare number.
func parseVCard(vcard string) (fn string, phones []string) {
	vcard = strings.ReplaceAll(vcard, "\r\n", "\n")
	vcard = strings.ReplaceAll(vcard, "\n ", "")
	vcard = strings.ReplaceAll(vcard, "\n\t", "")
	for _, line := range strings.Split(vcard, "\n") {
		head, _, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		prop, _, _ := strings.Cut(head, ";")
		if i := strings.LastIndex(prop, "."); i >= 0 {
			prop = prop[i+1:]
		}
		switch strings.ToUpper(strings.TrimSpace(prop)) {
		case "FN":
			if fn == "" {
				_, v, _ := strings.Cut(line, ":")
				fn = cleanContactField(v)
			}
		case "TEL":
			if len(phones) >= maxContactPhones {
				continue
			}
			v := line[strings.LastIndex(line, ":")+1:]
			if v = cleanContactField(v); v != "" {
				phones = append(phones, v)
			}
		}
	}
	return fn, phones
}

// cleanContactField replaces control characters and line separators with spaces and trims, so a vCard value can
// never start a new line in the stored card format.
func cleanContactField(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}
