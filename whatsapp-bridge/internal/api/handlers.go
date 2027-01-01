package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	waTypes "go.mau.fi/whatsmeow/types"

	"whatsapp-bridge/internal/database"
	"whatsapp-bridge/internal/types"
	"whatsapp-bridge/internal/whatsapp"
)

// handleWebhooks handles GET/POST /api/webhooks for webhook management.
//
// GET: List all webhook configurations (secrets are masked)
// POST: Create a new webhook configuration
//
// POST Request body:
//   - name: Webhook name (required)
//   - webhook_url: HTTP(S) URL to POST to (required)
//   - secret_token: HMAC-SHA256 signing secret (optional)
//   - enabled: boolean (default true)
//   - triggers: array of trigger configurations
//
// Response: { success: bool, data: WebhookConfig[] | WebhookConfig }
func (s *Server) handleWebhooks(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	switch r.Method {
	case http.MethodGet:
		// List all webhook configurations (with masked secrets)
		configs := s.webhookManager.GetWebhookConfigs()
		responses := make([]types.WebhookConfigResponse, len(configs))
		for i := range configs {
			responses[i] = configs[i].ToResponse()
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"data":    responses,
		})

	case http.MethodPost:
		// Create new webhook configuration
		var config types.WebhookConfig
		if err := json.NewDecoder(r.Body).Decode(&config); err != nil {
			SendJSONError(w, "Invalid request format", http.StatusBadRequest)
			return
		}

		// Validate configuration
		if err := s.webhookManager.ValidateWebhookConfig(&config); err != nil {
			SendJSONError(w, err.Error(), http.StatusBadRequest)
			return
		}

		// Store configuration
		if err := s.messageStore.StoreWebhookConfig(&config); err != nil {
			SendJSONError(w, fmt.Sprintf("Failed to store webhook config: %v", err), http.StatusInternalServerError)
			return
		}

		// Reload configurations
		_ = s.webhookManager.LoadWebhookConfigs()

		// ToResponse masks secret_token — the caller already knows the secret it
		// just sent, and nobody else should learn it from this endpoint.
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"data":    config.ToResponse(),
		})

	default:
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleWebhookByID handles operations on individual webhooks.
//
// Routes:
//   - GET    /api/webhooks/{id}        - Get webhook config
//   - PUT    /api/webhooks/{id}        - Update webhook config
//   - DELETE /api/webhooks/{id}        - Delete webhook
//   - POST   /api/webhooks/{id}/test   - Test webhook delivery
//   - GET    /api/webhooks/{id}/logs   - Get delivery logs
//   - POST   /api/webhooks/{id}/enable - Enable/disable webhook
func (s *Server) handleWebhookByID(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Parse webhook ID from URL path
	pathParts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/webhooks/"), "/")
	if len(pathParts) == 0 || pathParts[0] == "" {
		SendJSONError(w, "Webhook ID is required", http.StatusBadRequest)
		return
	}

	webhookIDStr := pathParts[0]
	webhookID := 0
	if _, err := fmt.Sscanf(webhookIDStr, "%d", &webhookID); err != nil {
		SendJSONError(w, "Invalid webhook ID", http.StatusBadRequest)
		return
	}

	// Handle different sub-paths
	switch {
	case len(pathParts) == 1: // /api/webhooks/{id}
		switch r.Method {
		case http.MethodGet:
			// Get specific webhook configuration (with masked secret)
			config, err := s.messageStore.GetWebhookConfig(webhookID)
			if err != nil {
				SendJSONError(w, fmt.Sprintf("Webhook not found: %v", err), http.StatusNotFound)
				return
			}

			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true,
				"data":    config.ToResponse(),
			})

		case http.MethodPut:
			// Update webhook configuration
			var config types.WebhookConfig
			if err := json.NewDecoder(r.Body).Decode(&config); err != nil {
				SendJSONError(w, "Invalid request format", http.StatusBadRequest)
				return
			}

			config.ID = webhookID // Ensure ID matches URL

			// Validate configuration
			if err := s.webhookManager.ValidateWebhookConfig(&config); err != nil {
				SendJSONError(w, err.Error(), http.StatusBadRequest)
				return
			}

			// Update configuration
			if err := s.messageStore.UpdateWebhookConfig(&config); err != nil {
				SendJSONError(w, fmt.Sprintf("Failed to update webhook config: %v", err), http.StatusInternalServerError)
				return
			}

			// Reload configurations
			_ = s.webhookManager.LoadWebhookConfigs()

			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true,
				"data":    config.ToResponse(),
			})

		case http.MethodDelete:
			// Delete webhook configuration
			if err := s.messageStore.DeleteWebhookConfig(webhookID); err != nil {
				SendJSONError(w, fmt.Sprintf("Failed to delete webhook config: %v", err), http.StatusInternalServerError)
				return
			}

			// Reload configurations
			_ = s.webhookManager.LoadWebhookConfigs()

			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true,
				"message": "Webhook deleted successfully",
			})

		default:
			SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		}

	case len(pathParts) == 2 && pathParts[1] == "test": // /api/webhooks/{id}/test
		if r.Method != http.MethodPost {
			SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Get webhook configuration
		config, err := s.messageStore.GetWebhookConfig(webhookID)
		if err != nil {
			SendJSONError(w, fmt.Sprintf("Webhook not found: %v", err), http.StatusNotFound)
			return
		}

		// Test webhook
		if err := s.webhookManager.TestWebhook(config); err != nil {
			SendJSONError(w, fmt.Sprintf("Webhook test failed: %v", err), http.StatusInternalServerError)
			return
		}

		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"message": "Webhook test successful",
		})

	case len(pathParts) == 2 && pathParts[1] == "logs": // /api/webhooks/{id}/logs
		if r.Method != http.MethodGet {
			SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Get webhook logs
		logs, err := s.messageStore.GetWebhookLogs(webhookID, 100) // Limit to 100 recent logs
		if err != nil {
			SendJSONError(w, fmt.Sprintf("Failed to get webhook logs: %v", err), http.StatusInternalServerError)
			return
		}

		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"data":    logs,
		})

	case len(pathParts) == 2 && pathParts[1] == "enable": // /api/webhooks/{id}/enable
		if r.Method != http.MethodPost {
			SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Parse request body to get enabled status
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			SendJSONError(w, "Invalid request format", http.StatusBadRequest)
			return
		}

		// Get current config
		config, err := s.messageStore.GetWebhookConfig(webhookID)
		if err != nil {
			SendJSONError(w, fmt.Sprintf("Webhook not found: %v", err), http.StatusNotFound)
			return
		}

		// Update enabled status
		config.Enabled = req.Enabled
		if err := s.messageStore.UpdateWebhookConfig(config); err != nil {
			SendJSONError(w, fmt.Sprintf("Failed to update webhook config: %v", err), http.StatusInternalServerError)
			return
		}

		// Reload configurations
		_ = s.webhookManager.LoadWebhookConfigs()

		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"message": fmt.Sprintf("Webhook %s successfully", map[bool]string{true: "enabled", false: "disabled"}[req.Enabled]),
			// Masked: the enable toggle must not hand the signing secret to
			// every caller with API access.
			"data": config.ToResponse(),
		})

	default:
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleWebhookLogs handles GET /api/webhook-logs for all webhook delivery logs.
//
// Returns the last 100 webhook delivery attempts across all webhooks.
// For logs of a specific webhook, use GET /api/webhooks/{id}/logs instead.
func (s *Server) handleWebhookLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	// Get all webhook logs
	logs, err := s.messageStore.GetWebhookLogs(0, 100) // Get last 100 logs for all webhooks
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to get webhook logs: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"data":    logs,
	})
}

// handleEditMessage handles POST /api/edit for editing sent messages.
//
// Request body:
//   - chat_jid: Chat containing the message (required)
//   - message_id: Message to edit (required, must be your own message)
//   - new_content: Updated message text (required)
//
// Response: { success: bool, message: string }
func (s *Server) handleEditMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.EditMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.ChatJID == "" || req.MessageID == "" || req.NewContent == "" {
		SendJSONError(w, "chat_jid, message_id, and new_content are required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlisted(w, req.ChatJID) {
		return
	}

	if refuseImportedTarget(w, req.MessageID) {
		return
	}
	target, ok := s.changeTarget(w, req.ChatJID, req.MessageID)
	if !ok {
		return
	}
	if !target.IsFromMe {
		refuseChange(w, http.StatusForbidden, codeNotOwnMessage,
			"message "+req.MessageID+" was not sent from this account; WhatsApp only shows edits from a message's author")
		return
	}

	stanzaID, err := s.sender.EditMessage(req.ChatJID, req.MessageID, req.NewContent)
	if err != nil {
		writeSendFailure(w, "Failed to edit message: ", err)
		return
	}
	// WhatsApp does not echo our own edit back to this device, so it would
	// never reach the edit history unless recorded here. As an own-device
	// edit, not a trusted one: ApplyEdit's author check stays the backstop.
	s.recordOwnChange(func(chats []string, me string) error {
		_, err := s.messageStore.ApplyEdit(database.Edit{
			MessageID:  req.MessageID,
			ChatJIDs:   chats,
			NewContent: req.NewContent,
			EditedAt:   time.Now(),
			Editor:     database.Actor{JID: me, IsMe: true},
			StanzaID:   stanzaID,
			Source:     database.SourceAPI,
		})
		return err
	}, req.ChatJID)

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Message edited",
	})
}

// handleDeleteMessage handles POST /api/delete for revoking messages.
//
// Request body:
//   - chat_jid: Chat containing the message (required)
//   - message_id: Message to delete (required)
//   - sender_jid: Original sender, for a group admin revoking someone else's
//     message (optional: the stored sender is used when it is left out)
//
// Only our own messages, or any message in a group we administer, can be
// deleted; anything else is refused with 403, and a message not in the store
// with 422.
//
// Response: { success: bool, message: string }
func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.DeleteMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.ChatJID == "" || req.MessageID == "" {
		SendJSONError(w, "chat_jid and message_id are required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlisted(w, req.ChatJID) {
		return
	}

	if refuseImportedTarget(w, req.MessageID) {
		return
	}
	target, ok := s.changeTarget(w, req.ChatJID, req.MessageID)
	if !ok {
		return
	}
	admin := false
	if target.IsFromMe {
		// The revoke key names our own JID; a sender_jid naming anyone else
		// would aim it at a different message than the one checked.
		req.SenderJID = ""
	} else {
		if !isGroupChat(req.ChatJID) {
			refuseChange(w, http.StatusForbidden, codeNotOwnMessage,
				"message "+req.MessageID+" was not sent from this account; only its author can delete it in a 1:1 chat")
			return
		}
		if admin = s.sender.OwnGroupAdmin(req.ChatJID); !admin {
			refuseChange(w, http.StatusForbidden, codeNotGroupAdmin,
				"message "+req.MessageID+" was sent by someone else and this account is not an admin of the group")
			return
		}
		if req.SenderJID == "" {
			req.SenderJID = target.Sender
		}
		if req.SenderJID == "" {
			refuseChange(w, http.StatusUnprocessableEntity, codeSenderUnknown,
				"the sender of message "+req.MessageID+" is not stored; pass sender_jid")
			return
		}
	}

	if err := s.sender.DeleteMessage(req.ChatJID, req.MessageID, req.SenderJID); err != nil {
		writeSendFailure(w, "Failed to delete message: ", err)
		return
	}
	s.recordOwnChange(func(chats []string, me string) error {
		// Checked like a revoke from another device (author, or admin as
		// established above), not trusted outright.
		_, err := s.messageStore.MarkDeleted(database.Revoke{
			MessageID: req.MessageID,
			ChatJIDs:  chats,
			At:        time.Now(),
			By:        database.Actor{JID: me, IsMe: true},
			IsAdmin:   func() bool { return admin },
		})
		return err
	}, req.ChatJID)

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Message deleted",
	})
}

// handleGetGroupInfo handles GET /api/group/{jid} for group metadata.
//
// URL parameter:
//   - jid: Group JID (e.g., "123456789@g.us")
//
// Response includes: jid, name, topic, owner_jid, participant_count,
// participants (with is_admin, is_owner flags), created_at
func (s *Server) handleGetGroupInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	// Parse group JID from URL path: /api/group/{jid}
	pathParts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/group/"), "/")
	if len(pathParts) == 0 || pathParts[0] == "" {
		SendJSONError(w, "Group JID is required", http.StatusBadRequest)
		return
	}

	groupJID := pathParts[0]

	groupInfo, err := s.client.GetGroupInfo(groupJID)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to get group info: %v", err), http.StatusInternalServerError)
		return
	}

	// Convert participants to a more JSON-friendly format
	participants := make([]map[string]interface{}, len(groupInfo.Participants))
	for i, p := range groupInfo.Participants {
		participants[i] = map[string]interface{}{
			"jid":      p.JID.String(),
			"is_admin": p.IsAdmin,
			"is_owner": p.IsSuperAdmin,
		}
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"data": map[string]interface{}{
			"jid":               groupInfo.JID.String(),
			"name":              groupInfo.Name,
			"topic":             groupInfo.Topic,
			"owner_jid":         groupInfo.OwnerJID.String(),
			"participant_count": len(groupInfo.Participants),
			"participants":      participants,
			"created_at":        groupInfo.GroupCreated,
			// A community parent and its announcement group share the
			// community's name and never hold ordinary messages, so without
			// these they look like empty duplicates of the real group chat.
			"is_community":          groupInfo.IsParent,
			"community_jid":         linkedParent(groupInfo.LinkedParentJID),
			"is_announcement_group": groupInfo.IsDefaultSubGroup,
			"is_announce_only":      groupInfo.IsAnnounce,
		},
	})
}

func linkedParent(jid waTypes.JID) string {
	if jid.IsEmpty() {
		return ""
	}
	return jid.String()
}

// handleMarkRead handles POST /api/read for sending read receipts (blue ticks).
//
// Request body:
//   - chat_jid: Chat containing the messages (required)
//   - message_ids: Array of message IDs to mark read (required)
//   - sender_jid: Sender JID (required for group chats)
//   - receipt_type: "read" (default); "read-self" to clear the unread state on
//     our own devices without blue ticks; or "played" to mark voice messages as
//     listened to (blue microphone icon); "played" also sends the read receipt
//
// Response: { success: bool, message: string }
func (s *Server) handleMarkRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.MarkReadRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.ChatJID == "" || len(req.MessageIDs) == 0 {
		SendJSONError(w, "chat_jid and message_ids are required", http.StatusBadRequest)
		return
	}
	// An imported row was never unread on WhatsApp, and a receipt naming its
	// synthetic ID would go to the sender's devices for nothing. Dropped
	// rather than refused: a caller marking a chat read passes whatever it
	// listed, imports included.
	ids, skipped := withoutImportedIDs(req.MessageIDs)
	if len(ids) == 0 {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"message": "Nothing to mark: every message ID was imported from a chat export",
			"skipped": skipped,
		})
		return
	}
	req.MessageIDs = ids

	receiptType := strings.ToLower(strings.TrimSpace(req.ReceiptType))
	switch receiptType {
	case "", "read", "read-self":
		mark := s.sender.MarkMessagesRead
		if receiptType == "read-self" {
			mark = s.sender.MarkMessagesReadQuietly
		}
		if err := mark(req.ChatJID, req.MessageIDs, req.SenderJID); err != nil {
			SendJSONError(w, fmt.Sprintf("Failed to mark messages as read: %v", err), http.StatusInternalServerError)
			return
		}
		// Our own receipts are not echoed back as events, so record the read
		// here; otherwise chat_state.last_read_at ignores reads made through
		// the bridge. A played receipt alone is not a chat read.
		if err := s.messageStore.MarkChatReadAt(s.sender.NormalizeChat(req.ChatJID), time.Now()); err != nil {
			log.Printf("record chat read for %s: %v", req.ChatJID, err)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"message": "Messages marked as read",
			"skipped": skipped,
		})
	case "played":
		if err := s.sender.MarkMessagesPlayed(req.ChatJID, req.MessageIDs, req.SenderJID); err != nil {
			SendJSONError(w, fmt.Sprintf("Failed to mark messages as played: %v", err), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"skipped": skipped,
			"message": "Messages marked as played",
		})
	default:
		SendJSONError(w, "receipt_type must be 'read', 'read-self' or 'played'", http.StatusBadRequest)
	}
}

// Phase 2: Group Management Handlers

// handleCreateGroup handles POST /api/group/create for creating WhatsApp groups.
//
// Request body:
//   - name: Group name (required)
//   - participants: Array of JIDs to add (optional)
//
// Response: { success: bool, group_jid: string, name: string }
func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.CreateGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.Name == "" {
		SendJSONError(w, "Group name is required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlistedAll(w, req.Participants...) {
		return
	}
	if len(req.Participants) == 0 && sendAllowlistActive() {
		SendJSONError(w, "Group creation is not allowed while SEND_ALLOWED_JIDS is set and no listed participant is given", http.StatusForbidden)
		return
	}

	groupInfo, err := s.client.CreateGroup(req.Name, req.Participants)
	if err != nil {
		writeActionFailure(w, "Failed to create group: ", err)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":   true,
		"group_jid": groupInfo.JID.String(),
		"name":      groupInfo.Name,
	})
}

// handleAddGroupMembers handles POST /api/group/add for adding group members.
//
// Request body:
//   - group_jid: Target group (required)
//   - participants: Array of JIDs to add (required)
//
// Response: { success: bool, participants: [{jid, error}] }
func (s *Server) handleAddGroupMembers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.GroupParticipantsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.GroupJID == "" || len(req.Participants) == 0 {
		SendJSONError(w, "group_jid and participants are required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlistedAll(w, append([]string{req.GroupJID}, req.Participants...)...) {
		return
	}

	results, err := s.client.AddGroupParticipants(req.GroupJID, req.Participants)
	if err != nil {
		writeActionFailure(w, "Failed to add members: ", err)
		return
	}

	// Convert results to JSON-friendly format
	added := make([]map[string]interface{}, len(results))
	for i, p := range results {
		added[i] = map[string]interface{}{
			"jid":   p.JID.String(),
			"error": p.Error,
		}
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":      true,
		"participants": added,
	})
}

// handleRemoveGroupMembers handles POST /api/group/remove for removing members.
//
// Request body:
//   - group_jid: Target group (required)
//   - participants: Array of JIDs to remove (required)
//
// Response: { success: bool, participants: [{jid, error}] }
func (s *Server) handleRemoveGroupMembers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.GroupParticipantsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.GroupJID == "" || len(req.Participants) == 0 {
		SendJSONError(w, "group_jid and participants are required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlistedAll(w, append([]string{req.GroupJID}, req.Participants...)...) {
		return
	}

	results, err := s.client.RemoveGroupParticipants(req.GroupJID, req.Participants)
	if err != nil {
		writeActionFailure(w, "Failed to remove members: ", err)
		return
	}

	removed := make([]map[string]interface{}, len(results))
	for i, p := range results {
		removed[i] = map[string]interface{}{
			"jid":   p.JID.String(),
			"error": p.Error,
		}
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":      true,
		"participants": removed,
	})
}

// handlePromoteAdmin handles POST /api/group/promote for promoting to admin.
//
// Request body:
//   - group_jid: Target group (required)
//   - participant: JID to promote (required)
//
// Response: { success: bool, group_jid, participant, action: "promoted" }
func (s *Server) handlePromoteAdmin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.GroupAdminRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.GroupJID == "" || req.Participant == "" {
		SendJSONError(w, "group_jid and participant are required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlistedAll(w, req.GroupJID, req.Participant) {
		return
	}

	_, err := s.client.PromoteGroupParticipant(req.GroupJID, req.Participant)
	if err != nil {
		writeActionFailure(w, "Failed to promote admin: ", err)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":     true,
		"group_jid":   req.GroupJID,
		"participant": req.Participant,
		"action":      "promoted",
	})
}

// handleDemoteAdmin handles POST /api/group/demote for demoting admins.
//
// Request body:
//   - group_jid: Target group (required)
//   - participant: Admin JID to demote (required)
//
// Response: { success: bool, group_jid, participant, action: "demoted" }
func (s *Server) handleDemoteAdmin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.GroupAdminRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.GroupJID == "" || req.Participant == "" {
		SendJSONError(w, "group_jid and participant are required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlistedAll(w, req.GroupJID, req.Participant) {
		return
	}

	_, err := s.client.DemoteGroupParticipant(req.GroupJID, req.Participant)
	if err != nil {
		writeActionFailure(w, "Failed to demote admin: ", err)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":     true,
		"group_jid":   req.GroupJID,
		"participant": req.Participant,
		"action":      "demoted",
	})
}

// handleLeaveGroup handles POST /api/group/leave for leaving a group.
//
// Request body:
//   - group_jid: Group to leave (required)
//
// Response: { success: bool, group_jid, action: "left" }
func (s *Server) handleLeaveGroup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.LeaveGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.GroupJID == "" {
		SendJSONError(w, "group_jid is required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlisted(w, req.GroupJID) {
		return
	}

	err := s.client.LeaveGroup(req.GroupJID)
	if err != nil {
		writeActionFailure(w, "Failed to leave group: ", err)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":   true,
		"group_jid": req.GroupJID,
		"action":    "left",
	})
}

// handleUpdateGroup handles POST /api/group/update for modifying group settings.
//
// Request body:
//   - group_jid: Target group (required)
//   - name: New group name (optional)
//   - topic: New group description (optional)
//
// At least one of name or topic must be provided.
func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.UpdateGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.GroupJID == "" {
		SendJSONError(w, "group_jid is required", http.StatusBadRequest)
		return
	}

	if req.Name == "" && req.Topic == "" {
		SendJSONError(w, "name or topic is required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlisted(w, req.GroupJID) {
		return
	}

	var errors []string

	if req.Name != "" {
		if err := s.client.SetGroupName(req.GroupJID, req.Name); err != nil {
			if gateRefusal(err) {
				writeActionFailure(w, "Failed to rename group: ", err)
				return
			}
			errors = append(errors, fmt.Sprintf("name: %v", err))
		}
	}

	if req.Topic != "" {
		if err := s.client.SetGroupTopic(req.GroupJID, req.Topic); err != nil {
			if gateRefusal(err) {
				prefix := "Failed to set group topic: "
				if req.Name != "" && len(errors) == 0 {
					prefix = "Group name was changed, but setting the topic failed: "
				}
				writeActionFailure(w, prefix, err)
				return
			}
			errors = append(errors, fmt.Sprintf("topic: %v", err))
		}
	}

	if len(errors) > 0 {
		SendJSONError(w, fmt.Sprintf("Partial failure: %v", errors), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":   true,
		"group_jid": req.GroupJID,
	})
}

// Phase 3: Polls

// handleGetPollResults handles GET /api/poll/results for reading a poll's current tally.
//
// Query params:
//   - chat_jid: Chat the poll was sent in (required)
//   - message_id: The poll creation message's own ID (required)
//
// Returns each voter's current selection directly from local state — no need to decrypt
// anything live or reconstruct it from message history. A voter who retracted their vote is
// still listed, with an empty selected_options array, distinct from a voter who never voted at
// all (who simply won't appear).
//
// Response: { success, chat_jid, message_id, votes: [{voter_jid, selected_options, vote_timestamp_ms}] }
func (s *Server) handleGetPollResults(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	chatJID := r.URL.Query().Get("chat_jid")
	messageID := r.URL.Query().Get("message_id")
	if chatJID == "" || messageID == "" {
		SendJSONError(w, "chat_jid and message_id are required", http.StatusBadRequest)
		return
	}

	votes, err := s.messageStore.GetPollCurrentVotes(messageID, chatJID)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to get poll results: %v", err), http.StatusInternalServerError)
		return
	}

	results := make([]map[string]interface{}, len(votes))
	for i, v := range votes {
		results[i] = map[string]interface{}{
			"voter_jid":         v.VoterJID,
			"selected_options":  v.SelectedOptions,
			"vote_timestamp_ms": v.VoteTimestampMS,
		}
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":    true,
		"chat_jid":   chatJID,
		"message_id": messageID,
		"votes":      results,
	})
}

// Phase 4: History Sync

// handleRequestHistory handles POST /api/history for requesting older messages.
//
// Request body:
//   - chat_jid: Target chat (required)
//   - oldest_msg_id: ID of oldest known message (required)
//   - oldest_msg_timestamp: Unix timestamp in ms of oldest message (required)
//   - oldest_msg_from_me: Whether oldest message was sent by you (default false)
//   - count: Number of messages to request (max 50, default 50)
//
// Note: Messages arrive asynchronously via HistorySync events.
func (s *Server) handleRequestHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.RequestHistoryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.ChatJID == "" {
		SendJSONError(w, "chat_jid is required", http.StatusBadRequest)
		return
	}
	// The phone looks the anchor up by ID; a synthetic one finds nothing.
	if req.OldestMsgID != "" && refuseImportedTarget(w, req.OldestMsgID) {
		return
	}
	// Without an explicit anchor, ask for what precedes the oldest stored
	// message. Callers used to have to look that up themselves, sender included,
	// and group requests silently failed when they left the sender out.
	if req.OldestMsgID == "" {
		anchor, err := s.client.OldestHistoryAnchor(s.messageStore, req.ChatJID)
		if err != nil {
			SendJSONError(w, fmt.Sprintf("Cannot find an anchor message: %v", err), http.StatusBadRequest)
			return
		}
		req.OldestMsgID = anchor.MsgID
		req.OldestMsgFromMe = anchor.FromMe
		req.OldestMsgSender = anchor.Sender
		req.OldestMsgTimestamp = anchor.Timestamp.UnixMilli()
	}
	if req.OldestMsgTimestamp == 0 {
		SendJSONError(w, "oldest_msg_timestamp is required with oldest_msg_id", http.StatusBadRequest)
		return
	}

	if req.Count <= 0 || req.Count > 50 {
		req.Count = 50
	}

	err := s.client.RequestChatHistory(req.ChatJID, req.OldestMsgID, req.OldestMsgFromMe, req.OldestMsgSender, req.OldestMsgTimestamp, req.Count)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to request history: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":           true,
		"message":           "History request sent. Messages will arrive via HistorySync event.",
		"chat_jid":          req.ChatJID,
		"count":             req.Count,
		"oldest_msg_id":     req.OldestMsgID,
		"oldest_msg_before": time.UnixMilli(req.OldestMsgTimestamp).Format(time.RFC3339),
	})
}

// handleHistoryBackfill starts (POST) or reports (GET) background backfills
// that keep requesting older history until the phone has nothing older.
//
// POST body: chat_jid (required), until (YYYY-MM-DD, optional), max_batches
// (optional, default 40, max 200). Each batch is 50 messages.
func (s *Server) handleHistoryBackfill(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "jobs": whatsapp.BackfillStatuses()})
	case http.MethodPost:
		var req struct {
			ChatJID    string `json:"chat_jid"`
			Until      string `json:"until"`
			MaxBatches int    `json:"max_batches"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ChatJID == "" {
			SendJSONError(w, "chat_jid is required", http.StatusBadRequest)
			return
		}
		var until time.Time
		if req.Until != "" {
			t, err := time.Parse("2006-01-02", req.Until)
			if err != nil {
				SendJSONError(w, "until must be YYYY-MM-DD", http.StatusBadRequest)
				return
			}
			until = t
		}
		job, err := s.client.StartBackfill(s.messageStore, req.ChatJID, until, req.MaxBatches)
		if err != nil {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": err.Error(), "job": job})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "job": job})
	default:
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// Phase 5: Advanced Features

// handleSetPresence handles POST /api/presence for setting online status.
//
// Request body:
//   - presence: "available" or "unavailable" (required)
//
// Response: { success: bool, presence: string }
func (s *Server) handleSetPresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.SetPresenceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.Presence == "" {
		SendJSONError(w, "presence is required ('available' or 'unavailable')", http.StatusBadRequest)
		return
	}

	err := s.client.SetPresence(req.Presence)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to set presence: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"presence": req.Presence,
	})
}

// handleSubscribePresence handles POST /api/presence/subscribe for presence updates.
//
// Request body:
//   - jid: Contact JID to subscribe to (required)
//
// After subscribing, presence events will arrive via event handlers.
func (s *Server) handleSubscribePresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.SubscribePresenceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.JID == "" {
		SendJSONError(w, "jid is required", http.StatusBadRequest)
		return
	}

	err := s.client.SubscribeToPresence(req.JID)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to subscribe to presence: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"jid":     req.JID,
		"message": "Subscribed to presence updates. Use event handler to receive updates.",
	})
}

// handleGetProfilePicture handles GET/POST /api/profile-picture for avatars.
//
// GET query params or POST body:
//   - jid: User or group JID (required)
//   - preview: Return thumbnail instead of full image (default false)
//
// Response: { success, jid, has_picture, url, id, type, direct_path }
func (s *Server) handleGetProfilePicture(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var jid string
	var preview bool

	if r.Method == http.MethodGet {
		jid = r.URL.Query().Get("jid")
		preview = r.URL.Query().Get("preview") == "true"
	} else {
		var req types.GetProfilePictureRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			SendJSONError(w, "Invalid request format", http.StatusBadRequest)
			return
		}
		jid = req.JID
		preview = req.Preview
	}

	if jid == "" {
		SendJSONError(w, "jid is required", http.StatusBadRequest)
		return
	}

	info, err := s.client.GetProfilePicture(jid, preview)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to get profile picture: %v", err), http.StatusInternalServerError)
		return
	}

	if info == nil {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":     true,
			"jid":         jid,
			"has_picture": false,
		})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":     true,
		"jid":         jid,
		"has_picture": true,
		"url":         info.URL,
		"id":          info.ID,
		"type":        info.Type,
		"direct_path": info.DirectPath,
	})
}

// handleGetBlocklist handles GET /api/blocklist for listing blocked users.
//
// Response: { success: bool, users: [{jid}], count: int }
func (s *Server) handleGetBlocklist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	users, err := s.client.GetBlockedUsers()
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to get blocklist: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"users":   users,
		"count":   len(users),
	})
}

// handleUpdateBlocklist handles POST /api/blocklist for blocking/unblocking.
//
// Request body:
//   - jid: User JID to block/unblock (required)
//   - action: "block" or "unblock" (required)
//
// Response: { success: bool, jid, action }
func (s *Server) handleUpdateBlocklist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.BlocklistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.JID == "" || req.Action == "" {
		SendJSONError(w, "jid and action ('block' or 'unblock') are required", http.StatusBadRequest)
		return
	}

	err := s.client.UpdateBlockedUser(req.JID, req.Action)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to update blocklist: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"jid":     req.JID,
		"action":  req.Action,
	})
}

// handleFollowNewsletter handles POST /api/newsletter/follow for joining channels.
//
// Request body:
//   - jid: Newsletter/channel JID (required)
//
// Response: { success: bool, jid, message }
func (s *Server) handleFollowNewsletter(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.NewsletterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.JID == "" {
		SendJSONError(w, "jid is required", http.StatusBadRequest)
		return
	}

	err := s.client.FollowNewsletterChannel(req.JID)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to follow newsletter: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"jid":     req.JID,
		"message": "Successfully followed newsletter",
	})
}

// handleUnfollowNewsletter handles POST /api/newsletter/unfollow for leaving channels.
//
// Request body:
//   - jid: Newsletter/channel JID (required)
//
// Response: { success: bool, jid, message }
func (s *Server) handleUnfollowNewsletter(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.NewsletterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.JID == "" {
		SendJSONError(w, "jid is required", http.StatusBadRequest)
		return
	}

	err := s.client.UnfollowNewsletterChannel(req.JID)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to unfollow newsletter: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"jid":     req.JID,
		"message": "Successfully unfollowed newsletter",
	})
}

// handleCreateNewsletter handles POST /api/newsletter/create for new channels.
//
// Request body:
//   - name: Newsletter name (required)
//   - description: Newsletter description (optional)
//
// Response: { success: bool, jid, name, description }
func (s *Server) handleCreateNewsletter(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.CreateNewsletterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.Name == "" {
		SendJSONError(w, "name is required", http.StatusBadRequest)
		return
	}

	// Creating a channel contacts nobody, so no listed recipient can authorise
	// it: with an allowlist set it is refused (the client repeats this for
	// WHATSAPP_ALLOWLIST_JIDS and applies the antiban caps).
	if sendAllowlistActive() {
		SendJSONError(w, "Recipient not in SEND_ALLOWED_JIDS allowlist", http.StatusForbidden)
		return
	}

	info, err := s.client.CreateNewsletterChannel(req.Name, req.Description)
	if err != nil {
		writeActionFailure(w, "Failed to create newsletter: ", err)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":     true,
		"jid":         info.JID,
		"name":        info.Name,
		"description": info.Description,
	})
}

// Phase 6: Chat Features

// handleSendTyping handles POST /api/typing for sending typing indicators.
//
// Request body:
//   - chat_jid: Target chat (required)
//   - state: "typing", "paused", or "recording" (default: "typing")
//
// Response: { success: bool, chat_jid, state }
func (s *Server) handleSendTyping(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.SendTypingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.ChatJID == "" {
		SendJSONError(w, "chat_jid is required", http.StatusBadRequest)
		return
	}

	// Default to "typing" if not specified
	if req.State == "" {
		req.State = "typing"
	}

	if s.refuseUnlisted(w, req.ChatJID) {
		return
	}

	err := s.client.SendTypingIndicator(req.ChatJID, req.State)
	if err != nil {
		writeActionFailure(w, "Failed to send typing indicator: ", err)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"chat_jid": req.ChatJID,
		"state":    req.State,
	})
}

// handleSetAbout handles POST /api/set-about for updating profile status text.
//
// Request body:
//   - text: The new "About" text for the profile (required)
//
// Response: { success: bool, text: string }
func (s *Server) handleSetAbout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.SetAboutRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	err := s.client.SetAboutText(req.Text)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to set about text: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"text":    req.Text,
	})
}

// handleSetDisappearingTimer handles POST /api/disappearing for setting disappearing messages timer.
//
// Request body:
//   - chat_jid: Target chat JID (required)
//   - duration: "off", "24h", "7d", or "90d" (required)
//
// Response: { success: bool, chat_jid, duration }
func (s *Server) handleSetDisappearingTimer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.SetDisappearingTimerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.ChatJID == "" {
		SendJSONError(w, "chat_jid is required", http.StatusBadRequest)
		return
	}

	if req.Duration == "" {
		SendJSONError(w, "duration is required", http.StatusBadRequest)
		return
	}

	if s.refuseUnlisted(w, req.ChatJID) {
		return
	}

	err := s.client.SetDisappearingTimer(req.ChatJID, req.Duration)
	if err != nil {
		writeActionFailure(w, "Failed to set disappearing timer: ", err)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"chat_jid": req.ChatJID,
		"duration": req.Duration,
	})
}

// handleGetPrivacySettings handles GET /api/privacy for fetching privacy settings.
//
// Response: { success: bool, settings: { group_add, last_seen, status, profile, read_receipts, call_add, online } }
func (s *Server) handleGetPrivacySettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	settings, err := s.client.GetPrivacySettings()
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to fetch privacy settings: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"settings": settings,
	})
}

// handlePinChat handles POST /api/pin for pinning/unpinning chats.
//
// Request body:
//   - chat_jid: Target chat JID (required)
//   - pin: true to pin, false to unpin (required)
//
// Response: { success: bool, chat_jid, pin: bool }
func (s *Server) handlePinChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.PinChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.ChatJID == "" {
		SendJSONError(w, "chat_jid is required", http.StatusBadRequest)
		return
	}

	var err error
	if req.Pin {
		err = s.client.PinChat(req.ChatJID)
	} else {
		err = s.client.UnpinChat(req.ChatJID)
	}

	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to pin chat: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"chat_jid": req.ChatJID,
		"pin":      req.Pin,
	})
}

// handleMuteChat handles POST /api/mute for muting/unmuting chats.
//
// Request body:
//   - chat_jid: Target chat JID (required)
//   - mute: true to mute, false to unmute (required)
//   - duration: "forever", "15m", "1h", "8h", "1w" (required if mute=true)
//
// Response: { success: bool, chat_jid, mute: bool, duration?: string }
func (s *Server) handleMuteChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.MuteChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.ChatJID == "" {
		SendJSONError(w, "chat_jid is required", http.StatusBadRequest)
		return
	}

	var err error
	if req.Mute {
		if req.Duration == "" {
			SendJSONError(w, "duration is required when muting", http.StatusBadRequest)
			return
		}
		err = s.client.MuteChat(req.ChatJID, req.Duration)
	} else {
		err = s.client.UnmuteChat(req.ChatJID)
	}

	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to mute chat: %v", err), http.StatusInternalServerError)
		return
	}

	response := map[string]interface{}{
		"success":  true,
		"chat_jid": req.ChatJID,
		"mute":     req.Mute,
	}
	if req.Mute {
		response["duration"] = req.Duration
	}

	_ = json.NewEncoder(w).Encode(response)
}

// handleArchiveChat handles POST /api/archive for archiving/unarchiving chats.
//
// Request body:
//   - chat_jid: Target chat JID (required)
//   - archive: true to archive, false to unarchive (required)
//
// Response: { success: bool, chat_jid, archive: bool }
func (s *Server) handleArchiveChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.ArchiveChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	if req.ChatJID == "" {
		SendJSONError(w, "chat_jid is required", http.StatusBadRequest)
		return
	}

	var err error
	if req.Archive {
		err = s.client.ArchiveChat(req.ChatJID)
	} else {
		err = s.client.UnarchiveChat(req.ChatJID)
	}

	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to archive chat: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"chat_jid": req.ChatJID,
		"archive":  req.Archive,
	})
}

// handlePairPhone initiates phone number pairing
// POST /api/pair
// Request: { phone_number: string }
// Response: { success: bool, code: string, expires_in: int, error?: string }
func (s *Server) handlePairPhone(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if r.URL.Query().Get("reset") == "true" || r.URL.Query().Get("force") == "true" {
		s.client.ResetPairing()
	}

	var req types.PairPhoneRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.PhoneNumber == "" {
		SendJSONError(w, "phone_number is required", http.StatusBadRequest)
		return
	}

	code, err := s.client.PairWithPhone(req.PhoneNumber)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(types.PairPhoneResponse{
			Success: false,
			Error:   err.Error(),
		})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(types.PairPhoneResponse{
		Success:   true,
		Code:      code,
		ExpiresIn: 160,
	})
}

// handlePairReset forces clearing of any stuck pairing state
// POST /api/pair/reset
func (s *Server) handlePairReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.client.ResetPairing()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Pairing state reset successfully",
	})
}

// handlePairingStatus returns current pairing state
// GET /api/pairing
// Response: { success: bool, in_progress: bool, code?: string, expires_in?: int, complete: bool, error?: string }
func (s *Server) handlePairingStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	inProgress, code, expiresIn, complete, err := s.client.GetPairingStatus()

	resp := types.PairingStatusResponse{
		Success:    true,
		InProgress: inProgress,
		Code:       code,
		ExpiresIn:  expiresIn,
		Complete:   complete,
	}

	if err != nil {
		resp.Error = err.Error()
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// handleHealth returns 200 if connected, 503 if not. No auth required.
// GET /api/health
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	connected := s.client.IsConnected()
	needsPairing := s.client.Store.ID == nil
	startedAt, lastConn, discAt, reconnErrs := s.client.ConnectionState()

	resp := map[string]interface{}{
		"connected":      connected,
		"needs_pairing":  needsPairing, // true when Store.ID == nil: QR or pairing code required
		"uptime":         time.Since(startedAt).Round(time.Second).String(),
		"reconnect_errs": reconnErrs,
	}
	if !lastConn.IsZero() {
		resp["last_connected"] = lastConn.Format(time.RFC3339)
	}
	if !discAt.IsZero() {
		resp["disconnected_for"] = time.Since(discAt).Round(time.Second).String()
	}

	w.Header().Set("Content-Type", "application/json")
	if !connected {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// handleReconnect forces a disconnect and reconnect of the WhatsApp client.
// POST /api/reconnect
func (s *Server) handleReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.client.ForceReconnect("POST /api/reconnect")

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Reconnecting...",
	})
}

// handleConnectionStatus returns WhatsApp connection state
// GET /api/connection
func (s *Server) handleConnectionStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	connected := s.client.IsConnected()
	linked := s.client.Store.ID != nil
	startedAt, lastConn, discAt, reconnErrs := s.client.ConnectionState()

	resp := types.ConnectionStatusResponse{
		Success:             true,
		Connected:           connected,
		Linked:              linked,
		NeedsPairing:        !linked,
		Uptime:              time.Since(startedAt).Round(time.Second).String(),
		AutoReconnectErrors: reconnErrs,
	}

	if linked {
		resp.JID = s.client.Store.ID.String()
	}
	if !lastConn.IsZero() {
		resp.LastConnected = lastConn.Format(time.RFC3339)
	}
	if !discAt.IsZero() {
		resp.DisconnectedFor = time.Since(discAt).Round(time.Second).String()
	}
	resp.PhoneLastSeen, resp.PhoneOfflineDays = phoneStatusFields(s.client.PhoneStatus())
	if until := s.client.ReachoutTimelockUntil(); !until.IsZero() {
		formatted := until.Format(time.RFC3339)
		resp.ReachoutTimelockUntil = &formatted
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// enrichMessageWithMetadata populates metadata fields for a message.
// Calculates character/word counts, extracts URLs and mentions, and queries database for rich metadata.
func enrichMessageWithMetadata(msg *types.Message, store *database.MessageStore, chatJID string) {
	if msg == nil {
		return
	}

	// Calculate simple metadata from content
	if msg.Content != "" {
		msg.CharacterCount = len([]rune(msg.Content))
		msg.WordCount = len(strings.Fields(msg.Content))
		msg.URLList = extractURLsFromContent(msg.Content)
		msg.Mentions = extractMentionsFromContent(msg.Content)
	}

	// Populate sender contact info (Tier 1)
	if msg.Sender != "" && store != nil {
		if contactInfo, err := store.GetContactInfo(msg.Sender); err == nil && contactInfo != nil {
			msg.SenderContactInfo = contactInfo
		}
	}

	// Populate reaction summary (Tier 1)
	if msg.ID != "" && chatJID != "" && store != nil {
		if reactions, err := store.GetMessageReactionSummary(chatJID, msg.ID); err == nil {
			msg.ReactionSummary = reactions
			msg.HasReactions = len(reactions) > 0
		}
	}

	// Compute response time to previous message (Tier 2)
	if !msg.Time.IsZero() && chatJID != "" && store != nil {
		if prevTime, err := store.GetPreviousMessageTime(chatJID, msg.Time); err == nil && !prevTime.IsZero() {
			msg.ResponseTimeSeconds = msg.Time.Sub(prevTime).Seconds()
		}
	}

	// Initialize empty collections instead of nil
	if msg.ReactionSummary == nil {
		msg.ReactionSummary = make(map[string]int)
	}
	if msg.URLList == nil {
		msg.URLList = []string{}
	}
	if msg.Mentions == nil {
		msg.Mentions = []string{}
	}
}

// enrichChatWithMetadata populates metadata fields for a chat.
// Queries database for rich metadata about chat activity and participants.
func enrichChatWithMetadata(chat *types.Chat, store *database.MessageStore) {
	if chat == nil {
		return
	}

	// Initialize empty collections instead of nil
	if chat.MediaCountByType == nil {
		chat.MediaCountByType = make(map[string]int)
	}
	if chat.ParticipantNames == nil {
		chat.ParticipantNames = []string{}
	}
	if chat.ParticipantList == nil {
		chat.ParticipantList = []*types.ContactInfo{}
	}
	if chat.AdminList == nil {
		chat.AdminList = []string{}
	}
	if chat.RecentMedia == nil {
		chat.RecentMedia = []string{}
	}
	if chat.MessageVelocityLast7Days == nil {
		chat.MessageVelocityLast7Days = &types.MessageVelocity{}
	}

	if store == nil {
		return
	}

	// Populate last_sender_contact_info (Tier 1)
	if chat.LastSender != "" {
		if contactInfo, err := store.GetContactInfo(chat.LastSender); err == nil && contactInfo != nil {
			chat.LastSenderContactInfo = contactInfo
		}
	}

	// Populate most_active_member (Tier 2)
	if chat.IsGroup {
		if name, count, err := store.GetMostActiveGroupMember(chat.JID); err == nil && name != "" {
			chat.MostActiveMemberName = name
			chat.MostActiveMemberMsgCount = count
		}
	}

	// Populate media stats (Tier 2)
	if mediaCountByType, err := store.GetMediaCountByType(chat.JID); err == nil {
		chat.MediaCountByType = mediaCountByType
		chat.HasMedia = len(mediaCountByType) > 0
	}

	// Populate recent media (Tier 2)
	if recentMedia, err := store.GetRecentMedia(chat.JID, 5); err == nil {
		chat.RecentMedia = recentMedia
	}

	// Populate message velocity (Tier 2)
	if chat.MessageCountLast7Days > 0 {
		chat.MessageVelocityLast7Days.MessagesPerDay = float64(chat.MessageCountLast7Days) / 7.0
		// Determine trend direction based on today vs 7-day average
		if chat.MessageCountToday > 0 {
			avgPerDay := float64(chat.MessageCountLast7Days) / 7.0
			if float64(chat.MessageCountToday) > avgPerDay*1.2 {
				chat.MessageVelocityLast7Days.TrendDirection = "increasing"
			} else if float64(chat.MessageCountToday) < avgPerDay*0.8 {
				chat.MessageVelocityLast7Days.TrendDirection = "decreasing"
			} else {
				chat.MessageVelocityLast7Days.TrendDirection = "stable"
			}
		}
	}

	// Set recently_active flag (Tier 2)
	now := time.Now()
	if !chat.LastMessageTime.IsZero() {
		chat.IsRecentlyActive = now.Sub(chat.LastMessageTime) < 24*time.Hour
		chat.SilentDurationSeconds = int(now.Sub(chat.LastMessageTime).Seconds())
	}

	// Set chat_type based on JID format (already set in getChatsWithMetadata)
	if chat.IsGroup {
		chat.ChatType = "group"
	} else {
		chat.ChatType = "individual"
	}

	// TODO: Phase 2 - populate these fields when group_members table is added:
	// - participant_list (from group_members query)
	// - admin_list (from group_members WHERE is_admin=true)
	// - participant_count (from len(participant_list))
	// - participant_names (from participant_list names)
}

// extractURLsFromContent extracts URLs from message content
func extractURLsFromContent(content string) []string {
	if content == "" {
		return []string{}
	}
	urlPattern := regexp.MustCompile(`(?:https?|ftp)://[^\s]+|www\.[^\s]+`)
	matches := urlPattern.FindAllString(content, -1)
	if matches == nil {
		return []string{}
	}
	return matches
}

// extractMentionsFromContent extracts @mentions from message content
func extractMentionsFromContent(content string) []string {
	if content == "" {
		return []string{}
	}
	mentionPattern := regexp.MustCompile(`@[a-zA-Z0-9._-]+(?:@[a-z.]+)?`)
	matches := mentionPattern.FindAllString(content, -1)
	if matches == nil {
		return []string{}
	}
	return matches
}

// handleGetMessages handles GET /api/messages for retrieving message history.
// Query parameters:
//   - chat_jid: Target chat (required)
//   - limit: Max messages to return (default 100)
//
// Response includes new metadata fields for each message.
func (s *Server) handleGetMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	chatJID := r.URL.Query().Get("chat_jid")
	if chatJID == "" {
		SendJSONError(w, "chat_jid is required", http.StatusBadRequest)
		return
	}

	limit := 100
	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		if parsedLimit, err := fmt.Sscanf(limitStr, "%d", &limit); err != nil || parsedLimit == 0 {
			limit = 100
		}
	}
	// Clamp: SQLite treats LIMIT -1 (or 0 here) as "no limit", which would let
	// limit=-1 dump an entire chat's history in one response.
	if limit <= 0 || limit > 1000 {
		limit = 100
	}

	messages, err := s.messageStore.GetMessages(chatJID, limit)
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to retrieve messages: %v", err), http.StatusInternalServerError)
		return
	}

	// Enrich messages with metadata
	enrichedMessages := make([]interface{}, len(messages))
	for i := range messages {
		enrichMessageWithMetadata(&messages[i], s.messageStore, chatJID)
		enrichedMessages[i] = messages[i]
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"count":    len(enrichedMessages),
		"messages": enrichedMessages,
	})
}

// handleGetChats handles GET /api/chats for retrieving chat list.
// Response includes new metadata fields for each chat.
func (s *Server) handleGetChats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	chatMap, err := s.messageStore.GetChats()
	if err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to retrieve chats: %v", err), http.StatusInternalServerError)
		return
	}

	// Convert to Chat structs with metadata
	chats := make([]interface{}, 0, len(chatMap))
	for jid, lastTime := range chatMap {
		chat := &types.Chat{
			JID:             jid,
			LastMessageTime: lastTime,
			IsGroup:         strings.HasSuffix(jid, "@g.us"),
		}
		enrichChatWithMetadata(chat, s.messageStore)
		chats = append(chats, chat)
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"count":   len(chats),
		"chats":   chats,
	})
}

// handleSyncStatus returns current sync state and recommendations
// GET /api/sync-status
func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Get counts from database
	msgCount, _ := s.messageStore.GetMessageCount()
	chatCount, _ := s.messageStore.GetChatCount()

	// Get last synced message timestamp
	var lastSync string
	var lastSyncStr sql.NullString
	err := s.messageStore.GetDB().QueryRow("SELECT MAX(timestamp) FROM messages").Scan(&lastSyncStr)
	if err == nil && lastSyncStr.Valid {
		// Parse the timestamp string and reformat as RFC3339
		if t, parseErr := time.Parse("2006-01-02 15:04:05-07:00", lastSyncStr.String); parseErr == nil {
			lastSync = t.Format(time.RFC3339)
		}
	}

	resp := types.SyncStatusResponse{
		Success:           true,
		Syncing:           false,
		SyncProgress:      100,
		LastSync:          lastSync,
		MessageCount:      msgCount,
		ConversationCount: chatCount,
	}

	// Provide sync troubleshooting recommendations
	resp.Recommendations = []string{
		"If sync is still syncing, wait 2-3 minutes for completion",
		"Ensure phone has stable internet throughout sync process",
		"Do not switch WiFi/data networks during sync",
		"If sync fails, clear WhatsApp cache and restart phone",
		"Check linked device status in WhatsApp Settings > Linked devices",
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// handleStarMessage handles POST /api/star for starring/unstarring a message.
//
// Request body:
//   - chat_jid: Chat the message is in (required)
//   - message_id: Message to (un)star (required)
//   - sender_jid: Author in a group, only needed for a message the bridge never stored
//   - from_me: true when the message is the account's own
//   - star: true to star, false to unstar
//
// Response: { success: bool, chat_jid, message_id, star: bool }
func (s *Server) handleStarMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.StarMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}
	if req.ChatJID == "" || req.MessageID == "" {
		SendJSONError(w, "chat_jid and message_id are required", http.StatusBadRequest)
		return
	}

	if err := s.client.StarMessage(s.messageStore, req.ChatJID, req.MessageID, req.SenderJID, req.FromMe, req.Star); err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to star message: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":    true,
		"chat_jid":   req.ChatJID,
		"message_id": req.MessageID,
		"star":       req.Star,
	})
}

// handleMarkUnread handles POST /api/mark-unread for marking a chat unread or read.
//
// Request body:
//   - chat_jid: Target chat JID (required)
//   - unread: true to mark unread, false to mark read
//
// Response: { success: bool, chat_jid, unread: bool }
func (s *Server) handleMarkUnread(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		SendJSONError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	var req types.MarkUnreadRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSONError(w, "Invalid request format", http.StatusBadRequest)
		return
	}
	if req.ChatJID == "" {
		SendJSONError(w, "chat_jid is required", http.StatusBadRequest)
		return
	}

	if err := s.client.MarkChatUnread(s.messageStore, req.ChatJID, req.Unread); err != nil {
		SendJSONError(w, fmt.Sprintf("Failed to mark chat: %v", err), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"chat_jid": req.ChatJID,
		"unread":   req.Unread,
	})
}
