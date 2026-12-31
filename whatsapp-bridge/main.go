package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"whatsapp-bridge/internal/antiban"
	"whatsapp-bridge/internal/api"
	"whatsapp-bridge/internal/config"
	"whatsapp-bridge/internal/database"
	"whatsapp-bridge/internal/logsafe"
	localTypes "whatsapp-bridge/internal/types"
	"whatsapp-bridge/internal/webhook"
	"whatsapp-bridge/internal/whatsapp"
)

// exitStreamReplaced is the exit code when another client took over this
// session. It differs from the generic 1 (watchdog, fatal startup) so a
// systemd unit can set RestartPreventExitStatus=3: restarting here would just
// steal the session back and the two bridges would evict each other forever.
const exitStreamReplaced = 3

// fireConnectionEvent broadcasts a connection state change to all configured webhooks.
func fireConnectionEvent(wm *webhook.Manager, client *whatsapp.Client, eventType, reason string) {
	jid := ""
	if client.Store.ID != nil {
		jid = client.Store.ID.String()
	}
	wm.DeliverConnectionEvent(&localTypes.ConnectionEventPayload{
		EventType:    eventType,
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		JID:          jid,
		NeedsPairing: client.Store.ID == nil,
		Reason:       reason,
	})
}

func main() {
	// Set up logger. See package logsafe for what may go in this log.
	logger := logsafe.Wrap(waLog.Stdout("Client", "INFO", true))
	logger.Infof("Starting WhatsApp client...")

	// Security: Require API_KEY in production
	apiKey := os.Getenv("API_KEY")
	if apiKey == "" {
		if os.Getenv("DISABLE_AUTH_CHECK") != "true" {
			logger.Errorf("SECURITY: API_KEY environment variable is required")
			logger.Errorf("Set API_KEY or DISABLE_AUTH_CHECK=true for development")
			os.Exit(1)
		}
		logger.Warnf("WARNING: Running without API authentication (DISABLE_AUTH_CHECK=true)")
	} else {
		logger.Infof("API authentication enabled")
	}

	// Load configuration
	cfg := config.NewConfig()

	// Initialize database
	messageStore, err := database.NewMessageStore()
	if err != nil {
		logger.Errorf("Failed to initialize message store: %v", err)
		os.Exit(1)
	}
	defer func() { _ = messageStore.Close() }()

	// Old rows stored bare sender numbers (migrations/008). A failure here only
	// means those rows keep being resolved at use time, so it must not block start.
	if n, err := messageStore.NormaliseBareSenders(); err != nil {
		logger.Warnf("Sender normalisation failed: %v", err)
	} else if n > 0 {
		logger.Infof("Normalised %d bare message senders to full JIDs", n)
	}

	// Create WhatsApp client with config (Phase 4: HistorySyncConfig)
	client, err := whatsapp.NewClientWithConfig(logger, cfg)
	if err != nil {
		logger.Errorf("Failed to create WhatsApp client: %v", err)
		os.Exit(1)
	}

	// Initialize webhook manager
	webhookManager := webhook.NewManager(messageStore, logger)
	err = webhookManager.LoadWebhookConfigs()
	if err != nil {
		logger.Errorf("Failed to load webhook configs: %v", err)
		os.Exit(1)
	}

	// Fire a connection webhook just before AutoReconnect gives up, so external monitors
	// get an out-of-band alert before the watchdog exits the process.
	client.SetCircuitBreakerCallback(func() {
		fireConnectionEvent(webhookManager, client, "circuit_breaker_exhausted", "30 consecutive reconnect failures")
	})

	// A crash mid-download leaves a temp file behind; drop those older than an hour.
	if n := whatsapp.CleanStaleDownloadTemps("store", time.Hour); n > 0 {
		logger.Infof("Removed %d stale download temp files", n)
	}

	// Identity directory: keeps the unified users/chats table in messages.db in
	// step with the contact store, the LID map and our own chat history.
	identitySyncer := client.NewIdentitySyncer(messageStore, cfg.IdentitySyncInterval, cfg.MergeLIDChats)
	identityCtx, stopIdentitySync := context.WithCancel(context.Background())
	defer stopIdentitySync()
	identitySyncer.Start(identityCtx)

	// Phone-offline detection: tracks when the primary phone was last seen,
	// warns before WhatsApp's ~14-day unlink, and nudges a silent phone.
	if err := client.StartPhoneMonitor(identityCtx, messageStore); err != nil {
		logger.Warnf("Phone-offline monitor disabled: %v", err)
	}

	// Persistent media retry queue: paced re-requests of purged media that
	// survive restarts and offline phones. Each one pings the user's phone.
	if whatsapp.MediaRetryEnabled() {
		mediaRetryCtx, stopMediaRetry := context.WithCancel(context.Background())
		defer stopMediaRetry()
		client.StartMediaRetryQueue(mediaRetryCtx, messageStore, whatsapp.MediaRetryConfigFromEnv())
	}

	// Saves recent media with no copy on disk, while the servers still hold it.
	if cfg, on := whatsapp.MediaSweepConfigFromEnv(); on {
		mediaSweepCtx, stopMediaSweep := context.WithCancel(context.Background())
		defer stopMediaSweep()
		client.StartMediaSweep(mediaSweepCtx, messageStore, cfg)
	}

	// Reachout timelock (WhatsApp error 463): restore persisted state, watch notifications.
	client.EnableReachoutTracking(messageStore)

	client.EnsureReadTrackingSince(messageStore)

	// Setup event handling for messages and history sync
	client.AddEventHandler(func(evt interface{}) {
		switch v := evt.(type) {
		case *events.Message:
			// Process regular messages with webhook support
			client.HandleMessage(messageStore, webhookManager, v)

		case *events.UndecryptableMessage:
			client.HandleUndecryptable(messageStore, webhookManager, v)

		case *events.ScheduledMessageReveal:
			client.HandleScheduledReveal(messageStore, webhookManager, v)

		case *events.GroupInfo:
			if v.Name != nil && v.Name.Name != "" {
				if err := messageStore.RenameChat(v.JID.String(), v.Name.Name); err != nil {
					logger.Warnf("Failed to rename chat %s: %v", v.JID, err)
				} else {
					logger.Infof("Renamed chat %s", v.JID)
				}
			}

		case *events.HistorySync:
			// Process history sync events with detailed logging
			logger.Infof("[SYNC] Starting HistorySync (Type: %v, Conversations: %d)", v.Data.SyncType, len(v.Data.Conversations))
			client.HandleHistorySync(messageStore, v)
			logger.Infof("[SYNC] ✓ Completed (Type: %v, %d conversations)", v.Data.SyncType, len(v.Data.Conversations))
			identitySyncer.Trigger()

		case *events.Pin, *events.Mute, *events.Archive, *events.MarkChatAsRead, *events.Star, *events.Receipt:
			// Pinned, muted, archived, starred and read state per chat. Receipt is also
			// consumed by the phone monitor's own handler.
			client.HandleChatStateEvent(messageStore, evt)

		case *events.MediaRetry:
			// A phone answering a request to re-upload purged media.
			client.HandleMediaRetry(v)

		case *events.Contact, *events.PushName, *events.BusinessName:
			// Names changed upstream; coalesced into the next directory rebuild.
			identitySyncer.Trigger()

		case *events.Connected:
			_, _, discAt, _ := client.ConnectionState()
			client.MarkConnected()
			client.Antiban().RecordEvent(antiban.EventConnected)
			// Human flow: stay offline by default. Being permanently "available"
			// is a bot tell. The presence manager goes online only around real
			// outgoing activity and drops back to unavailable afterwards.
			//
			// This replaces our older PresencePingEnabled gate on the initial
			// SetPresence. It reaches the same goal — do not sit permanently
			// "available", which both looks like a bot and suppresses push
			// notifications on the paired phone — but dynamically rather than as a
			// static on/off. PresenceModeAlwaysOnline restores the old behaviour,
			// and PresencePingEnabled still governs the periodic ping below.
			client.ApplyConnectedPresence()
			logger.Infof("✓ Connected to WhatsApp")
			go fireConnectionEvent(webhookManager, client, "connected", "")
			identitySyncer.Trigger()
			client.StartAppStateFullSync(messageStore)

			// If we were disconnected for >30s, attempt best-effort history backfill
			// for recently active chats to recover any messages missed during the gap.
			if !discAt.IsZero() {
				gap := time.Since(discAt)
				if gap > 30*time.Second {
					logger.Warnf("[RECONNECT] Gap detected: offline for %v — attempting history backfill", gap.Round(time.Second))
					go func() {
						time.Sleep(5 * time.Second) // let WA session stabilise first
						chats, err := messageStore.GetChats()
						if err != nil {
							logger.Warnf("[RECONNECT] Failed to get chats for backfill: %v", err)
							return
						}
						cutoff := time.Now().Add(-24 * time.Hour)
						requested := 0
						for chatJID, lastMsgTime := range chats {
							if lastMsgTime.Before(cutoff) {
								continue // skip inactive chats
							}
							// Not GetMessages: an imported row can be the newest, and
							// its synthetic ID anchors the request on nothing.
							newest, err := client.NewestHistoryAnchor(messageStore, chatJID)
							if err != nil {
								continue
							}
							err = client.RequestChatHistory(chatJID, newest.MsgID, newest.FromMe, newest.Sender, newest.Timestamp.UnixMilli(), 50)
							if err != nil {
								logger.Warnf("[RECONNECT] History request failed for %s: %v", chatJID, err)
							} else {
								logger.Infof("[RECONNECT] History requested for %s (last active: %v)", chatJID, lastMsgTime.Format("15:04:05"))
								requested++
							}
							time.Sleep(500 * time.Millisecond) // avoid rate limiting
						}
						logger.Infof("[RECONNECT] Backfill requested for %d active chats", requested)
					}()
				}
			}

		case *events.LoggedOut:
			client.Antiban().RecordEvent(antiban.EventLoggedOut)
			logger.Warnf("✗ Device logged out - credentials wiped, re-pairing required (open http://localhost:8090)")
			// MarkDisconnected so the watchdog triggers and Docker restarts the container,
			// which will display a fresh QR / pairing code.
			client.MarkDisconnected()
			go fireConnectionEvent(webhookManager, client, "logged_out", "session revoked by WhatsApp server")

		case *events.PairSuccess:
			logger.Infof("✓ Phone pairing successful!")
			client.HandlePairingSuccess()
			go fireConnectionEvent(webhookManager, client, "pair_success", "")

		case *events.PairError:
			logger.Errorf("✗ Phone pairing failed: %v", v.Error)
			client.HandlePairingError(v.Error)
			errMsg := ""
			if v.Error != nil {
				errMsg = v.Error.Error()
			}
			go fireConnectionEvent(webhookManager, client, "pair_error", errMsg)

		case *events.KeepAliveTimeout:
			client.Antiban().RecordEvent(antiban.EventKeepAliveTimeout)
			logger.Warnf("⚠ KeepAlive timeout (errors: %d)", v.ErrorCount)
			// whatsmeow reconnects by itself once keepalives have failed for
			// KeepAliveMaxFailTime (3 min). Three misses is ~1.5 min of a
			// half-dead socket that ingests nothing, so cut it short here.
			// ForceReconnect keeps auto-reconnect armed; the old
			// Disconnect()+Connect() cancelled it.
			if v.ErrorCount >= 3 {
				client.ForceReconnect(fmt.Sprintf("%d consecutive keepalive failures", v.ErrorCount))
			}

		case *events.KeepAliveRestored:
			logger.Infof("✓ KeepAlive restored after timeout")

		case *events.StreamReplaced:
			// Another process has taken over this session (e.g. duplicate docker-compose up).
			// Exit immediately — two processes sharing one WhatsApp session causes split-brain.
			logger.Errorf("✗ Stream replaced — another process took this session, exiting with code %d", exitStreamReplaced)
			client.MarkDisconnected()
			os.Exit(exitStreamReplaced)

		case *events.StreamError:
			client.Antiban().RecordEvent(antiban.EventStreamError)
			logger.Errorf("✗ Stream error: %v", v.Code)

		case *events.Disconnected:
			client.MarkDisconnected()
			client.ResetPresenceState()
			client.Antiban().RecordEvent(antiban.EventDisconnected)
			logger.Warnf("⚠ Disconnected from WhatsApp - attempting reconnect")
			go fireConnectionEvent(webhookManager, client, "disconnected", "")

		case *events.CallOffer, *events.CallOfferNotice, *events.CallAccept, *events.CallTerminate, *events.CallReject:
			// Logged to the calls table and the chat's call-<id> message. Never
			// answered or rejected from here.
			client.HandleCallEvent(messageStore, webhookManager, v)
		}
	})

	// Connection watchdog: exit process if disconnected >3 min (forces container restart)
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		lost := 0
		for range ticker.C {
			// whatsmeow can report Connected for a socket that closed meanwhile.
			// That clears the disconnect time below, so nothing would notice.
			// Two checks in a row, to leave a normal reconnect alone.
			if client.SocketLost() {
				if lost++; lost >= 2 {
					lost = 0
					client.ForceReconnect("marked connected without a socket")
				}
			} else {
				lost = 0
			}
			_, _, discAt, _ := client.ConnectionState()
			if !discAt.IsZero() && time.Since(discAt) > 3*time.Minute {
				logger.Errorf("WATCHDOG: disconnected for %v, exiting to force container restart", time.Since(discAt).Round(time.Second))
				os.Exit(1)
			}
		}
	}()

	// Periodic presence ping to keep the WhatsApp session active.
	// Controlled by PRESENCE_PING_ENABLED and PRESENCE_PING_INTERVAL env vars.
	// Default: enabled, every 20 minutes. In human presence mode the ping sends
	// "unavailable" so the session stays alive without showing the account online.
	if cfg.PresencePingEnabled {
		pingPresence := "available"
		if client.PresenceMode() == whatsapp.PresenceModeHuman {
			pingPresence = "unavailable"
		}
		go func() {
			ticker := time.NewTicker(cfg.PresencePingInterval)
			defer ticker.Stop()
			for range ticker.C {
				// Never override an active online window with a keepalive ping.
				if client.IsConnected() && !client.PresenceOnline() {
					if err := client.SetPresence(pingPresence); err != nil {
						logger.Debugf("Presence ping failed: %v", err)
					} else {
						logger.Debugf("Presence ping sent as %s (interval: %v)", pingPresence, cfg.PresencePingInterval)
					}
				}
			}
		}()
	} else {
		logger.Infof("Presence ping disabled (PRESENCE_PING_ENABLED=false)")
	}

	// Start REST API server with webhook support (BEFORE connecting to avoid blocking)
	server := api.NewServer(client, messageStore, webhookManager, cfg.APIPort, cfg.APIBindHost)
	server.Start()
	fmt.Println("✓ REST API server started on port " + fmt.Sprintf("%d", cfg.APIPort))

	// Connect to WhatsApp in background (non-blocking so server can start)
	go func() {
		if err := client.Connect(); err != nil {
			logger.Errorf("Failed to connect to WhatsApp: %v", err)
		} else {
			fmt.Println("\n✓ Connected to WhatsApp!")
		}
	}()

	// Create a channel to keep the main goroutine alive
	exitChan := make(chan os.Signal, 1)
	signal.Notify(exitChan, syscall.SIGINT, syscall.SIGTERM)

	fmt.Println("REST server is running. Press Ctrl+C to disconnect and exit.")
	fmt.Println("=" + fmt.Sprintf("%150s", ""))
	fmt.Println("Monitor sync progress:")
	// Print the shape of the command, never the key itself: this banner goes to
	// stdout, which for a service means a plaintext logfile that outlives the
	// process and is trivially readable by anything on the box.
	fmt.Println("  curl -H \"X-API-Key: $API_KEY\" http://localhost:" + fmt.Sprintf("%d", cfg.APIPort) + "/api/sync-status")
	fmt.Println("=" + fmt.Sprintf("%150s", ""))

	// Periodically log sync stats
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	// The same loop prunes old webhook_logs (they hold message text): once at
	// start, then hourly. WEBHOOK_LOG_RETENTION_DAYS sets the window.
	go func() {
		webhookManager.PruneLogs()
		ticks := 0
		for range ticker.C {
			logger.Debugf("[STATS] Connected: %v, JID: %v", client.IsConnected(), client.Store.ID)
			if ticks++; ticks%120 == 0 {
				webhookManager.PruneLogs()
			}
			if ticks%10 == 0 {
				client.RetryScheduled(messageStore, webhookManager)
			}
		}
	}()

	// Wait for termination signal
	<-exitChan

	fmt.Println("Disconnecting...")
	// Flush antiban state before disconnect
	if err := client.Antiban().Close(); err != nil {
		logger.Warnf("Antiban close error: %v", err)
	}
	// Disconnect client
	client.Disconnect()
}
