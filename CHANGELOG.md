# Changelog

All notable changes to this fork are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Versions carry a
`-pro` suffix and name the upstream release they are based on.

## [Unreleased]

### Messages that went missing (2026-12-31)

The bridge dropped every message it found no text or media in, without a trace. The business message part follows
[openclaw/wacli](https://github.com/openclaw/wacli) (MIT).

- Business messages (templates, buttons, lists), events, group invites, live locations, orders, products and sticker
  packs are stored as text, with their buttons and links as lines and an attached file as a file. Round video messages
  are videos.
- A message somebody scheduled shows when it is due. It arrives encrypted and its key comes later; the bridge now keeps
  both until they meet (migration 017).
- Anything else a person would see in WhatsApp shows as "Unsupported message", and a view once message as "View once
  message", instead of nothing. Automatic AI drafts skip both. The log names the kind, never the content.
- Messages imported from history are unwrapped like live ones. Those in chats with disappearing messages and files with
  a caption were skipped. Messages missed earlier come back only when their history is loaded again.
- A group message from history keeps its author when WhatsApp names them outside the message key.
- The bridge reconnects when it was told "connected" but has no socket.

### Added

- wa-app: **Read without blue ticks** (Settings, off by default). Chats are read on my own devices and the sender is not
  told. Bridge and MCP: `receipt_type: "read-self"` on `/api/read` and `mark_read`; it does not show the account online.
- wa-app: **Undo send** (Settings, off by default, per device): a message, photo or voice note waits 5 seconds with an
  Undo button, and undoing puts the text or file back.
- wa-app: **Go to date** in a chat, and scrolling forward from an older message loads the rest instead of stopping
  after 30 messages.
- wa-app: **To reply** filter for the chats waiting for my answer, with "No reply needed" to take one out.
- wa-app: **Remind me** on a chat or a message, with a notification when it is due and a list above the chats.
- MCP: messages say what they reply to (`quoted_message_id`, `quoted_sender_name` or `quoted_from_me`,
  `quoted_text_preview`) and whether they were `forwarded`, in `list_messages`, `get_message_context`, `check_inbox` and
  the last interaction. The bridge already stored this; the tools left it out. Same idea as upstream #144. Author and
  text come from the stored original; a quote of a message that is not stored is marked `quoted_unverified`, because a
  sender's app can claim any text there.
- wa-app: Settings has a colour for my own messages (blue, grey, amber, brown) and a chat background (waves, dots, glow,
  plain), kept per device. Blue and waves are the default; before, it was brown and plain.
- wa-app: the app icon is now the dark mark on an amber tile, centred. Safari in dark mode put a white frame around the
  old dark tile.
- wa-app: "Local only" now counts for drafts, summaries and translations when it was set on a chat before WhatsApp
  joined it with its phone number (transcription already did this).
- wa-app: a voice message can be translated too: Show text, then Translate.
- wa-app: channels have their own tab with their real names and pictures, and are no longer mixed into the chat list
  (a custom list keeps a channel put in it). The bridge asks for the names of followed channels once a day.
- wa-app: photos sent in one go are one grid, and the photo viewer goes through all of them.
- wa-app, desktop: a tab rail on the left, a wider conversation, the open chat marked in the list, a search button in
  the chat header.
- wa-app: a reaction shows as "Ana reacted 👍 to: …" in the list. It was treated as a message: it had its own bubble,
  counted as unread, sent a notification, turned up in search and fed the AI's examples of my writing.

- wa-app: polls. Tap an option to vote, tap it again to take the vote back; the tally follows other people's votes
  live. Create poll is in the chat menu (2 to 12 options, one or several answers). `POST /api/poll/vote` on the bridge
  takes the whole selection. It is not an MCP tool: an answer in someone's poll is the user's to give.
- wa-app: contact and group info. Tap the name at the top of a chat (or Info in its menu) for the picture, phone
  number, group description, members with admins marked, and recent photos. A member opens their chat, a photo jumps
  to its message. Only photos already stored are listed. It shows only: leaving, blocking and editing are not there.

### Upstream sync and health pass (2026-12-29)

Reviewed FelixIsaac/whatsapp-mcp-extended up to 71bef7a (27 commits).

- whatsmeow 20261222190848 (was 20261017175727). WhatsApp refuses clients that are too old with a 405 "client
  outdated", so a stale library can stop the bridge from connecting at all.
- The bridge and MCP logs no longer hold names, file names, webhook paths or trigger values, and phone numbers and
  chat ids are cut to their last four digits (`internal/logsafe`, ported from upstream #141). Logs written before this
  update still hold them.
- The bridge API answers 503 when no `API_KEY` is configured instead of letting the request through.
  `DISABLE_AUTH_CHECK=true` stays the only opt-out.
- With `TRUST_PROXY_HEADERS=true` the client address is the right-most `X-Forwarded-For` hop. The first one is chosen
  by the caller.
- Status stories are not auto-downloaded any more. They stay fetchable through `/api/download`.
- wa-app: a login lasts 30 days from the last use, not from the login, so a device in daily use keeps its session and
  its notifications.
- Dependency updates for published advisories: filelock, transformers, setuptools and opentelemetry-api (MCP server);
  cross-spawn, zod and minimatch (web build tools only). Pillow's CVE-2026-137940 has no fixed release; wa-app does
  not use ImageMath or open TIFF files, which it needs.
- Already covered here before upstream had it: timestamped webhook signatures, a media size cap, MCP host allowlist.
  Not taken: media retention (`MEDIA_RETENTION_DAYS`) and the Docker shared folder.

### Fixed

- Polls from other people are stored. Current WhatsApp apps send them in newer message fields (V2 to V6) and only the
  first one was read, so every such poll was dropped and its votes showed as "never saw the original poll's options".
  Polls that arrive through history sync keep their options too. Polls dropped earlier are not brought back by this.
- A person who votes from two devices (LID and phone number) counts as one voter.
- wa-app: the speed button of a voice note stays inside its bubble on a phone.
- Mentions sent through the bridge now tag the person. `@digits` was always sent as a phone number, so a LID (what
  group messages show) tagged nobody and everyone saw the raw digits. Captions and edits carry mentions too, and
  sent mentions are stored.
- Go 1.27.5 and golang.org/x/net 0.64.0, for the HTTP/2 vulnerability GO-2026-7052.

### Security

App and MCP audit fixes (see DECISIONS.md D24):

- Voice notes from a chat marked local only never reach Groq or any cloud transcriber, automatically or on tap in
  wa-app: no cloud backend and no fallback, and the call fails with "Local transcription unavailable". The flag counts
  under every form of the chat (LID, phone JID, merged twin). New `TRANSCRIBE_CLOUD_FALLBACK=0` turns the Groq fallback
  off everywhere; the default is unchanged.
- `transcribe_audio_file` runs the same media path guard as `send_file` and is always local only.
- `send_file` and `send_audio_message` answer one generic "Media file not found or not allowed" for a missing and a
  forbidden path, so they no longer reveal which files exist.
- OAuth: client-supplied values are cleaned before they are logged (no log forgery); `/register` is limited to 10 per
  hour per source address (shared connector addresses make it generous) and `/authorize` to 20; the client cap is 200 and a full table drops the oldest never-used client instead of refusing; client names are cut at 200 characters; unused clients older than 30 days and expired
  pending requests are pruned; open pending requests are capped per client and per address and the oldest are
  evicted instead of refusing everyone. X-Forwarded-For is only read from `MCP_TRUSTED_PROXY` peers.
- wa-app sends a CSP, `X-Content-Type-Options`, `Referrer-Policy`, `X-Frame-Options` and COOP on every response, and
  answers 413 to a request body over 64 KB before reading it.
- wa-app's session cookie is `__Host-wa_session` when cookies are secure (this does not isolate ports: the own-hostname
  step in the wa-app README is still needed, so the shared-hostname finding stays open). The old name is accepted for one release;
  the next login sets the new one. Everyone is logged in again only if they clear cookies.

### Changed

- wa-app: switches are styled to the tokens (52 x 44, labelled), amber is limited to what DESIGN.md allows (header back
  and menu icons, sheet close, Log out, Cancel and the selected theme are neutral), the chat menu hangs off the kebab,
  the draft card follows the 760 px column on desktop, and the missing-local-AI notice is a visible warning. The theme
  bootstrap is now `/theme-init.js` instead of an inline script.

### Added (install on Linux, macOS and Windows)

- `wactl`: one stdlib-only command line tool (`./wactl`, `wactl.cmd` on Windows) with `doctor`, `setup`, `pair`,
  `run`, `start`, `stop`, `restart`, `status`, `logs`, `service install|uninstall|status` and `update`. Services are
  systemd user units (`wa-bridge`, `wa-app`, `wa-mcp`), LaunchAgents (`com.wactl.*`) or Task Scheduler tasks
  (`wactl-*`), and all call `wactl run`, which restarts with backoff and stops on exit code 3 (stream replaced) and 4
  (not paired). `wactl update` refuses a dirty tree or non-fast-forward, backs up the store, updates the bridge first
  and the app second, checks health and rolls the bridge binary back on failure; `--build-only` skips the restarts for
  installs run by your own units, and the last 5 backups are kept. Services find `uv` through an absolute path and a
  generated `PATH`, Windows tasks are per-user (PowerShell, no administrator rights), and pid files are checked against
  the process before anything is signalled. See DECISIONS D28.
- CI runs the Go, Python and wa-app tests and wactl's own tests on Linux, macOS and Windows, plus an install smoke test (`wactl doctor`,
  `setup`, start and stop the app, `service install --dry-run`) on all three.
- wa-app: a Getting started card at the top of Settings (notifications, load older messages, set up AI drafts), with a
  Dismiss button. `WA_APP_PUSH_SUBJECT` is explained in the wa-app README.
- `WA_DATA_DIR` and `WA_APP_PORT` in `.env.example`; the README Quickstart and SETUP.md cover the three systems, with a
  Windows notes section and an Updating section.

### Fixed (install on Linux, macOS and Windows)

- One temp folder per OS for uploads, converted audio and the bridge's media allowlist (`/tmp` on Linux, the
  symlink-resolved system temp folder on macOS and Windows). Voice notes no longer fail when `TMPDIR` differs. A missing
  ffmpeg now names the install command for the OS.
- Windows: the MCP server installs `tzdata` (no system tz database); POSIX-only calls (`os.getuid`, `fchmod`,
  `killpg`) no longer crash; the AI backend kills its process tree with `taskkill`.
- Bridge: a media path with a dangling symlink or one that cannot be resolved is refused instead of judged by its
  literal path.
- Bridge: marking a chat read in the same clock tick as "mark unread" now clears it (tie counts as newer).
- wa-app: dismissing a draft right after it appears always deletes it (the latest draft is tracked at commit time).
- MCP OAuth: request ids never start with a dash, which broke the `approve` command about 1 time in 64.

### Added

- wa-app M3b, find and organise: message search (SQLite FTS5 in `app.db`, accents ignored, text, captions and voice
  transcripts, backfilled at startup and resumable), custom lists and a Mentions and replies filter, edit (15 minutes),
  delete for everyone (48 hours), star and forward (5 chats, 10 messages), pin, mute, archive and mark unread, quick
  replies with a `/` picker, and a per-chat AI mode sheet. Bridge migration 015 adds starred messages and message
  mentions: deploy the bridge first, then the app. New opt-in MCP `chats` toolset (pin, mute, archive, mark unread),
  enabled through `WHATSAPP_MCP_TOOLSETS`. See DECISIONS.md D27.
- wa-app M3a: Web Push notifications for every incoming message (VAPID key made on first use, `WA_APP_PUSH_SUBJECT`
  required, iPhone needs the Home Screen app), sending photos and files (raw upload up to 64 MiB, streamed to a
  private temp folder, 2 at a time, captions and replies), recording and sending voice notes (15 minutes, sent as Ogg
  Opus), and "Reply privately" on group messages.
- Captions and quotes on media, and quoting across chats: `send_file` takes `caption`, `quoted_message_id` and
  `quoted_chat_jid`; `send_audio_message` takes the quote; `send_message` takes `quoted_chat_jid`. `/api/send` accepts
  `quoted_chat_jid` (private reply to a group message): the quote's `RemoteJID` is that chat, the quoted message is
  looked up by id and chat, and its author is kept as stored (a LID stays a LID).
- Drafts from Claude: wa-app's `/api/agent/*` routes (bearer `WA_APP_AGENT_TOKEN`, off without it) and an opt-in
  `drafts` MCP toolset (`push_draft`, `set_auto_drafts`, `get_auto_drafts`; 42 tools with every toolset). A pushed
  draft shows on the chat's draft card as "Draft · from Claude"; nothing is ever sent. `drafts.source` column added.
- `message_receipts` table (migration 014): highest delivered / read / played status per recipient per message,
  recorded from other people's receipts (status only rises). Own-device read receipts still feed `chat_state`.
- One-time full app-state resync on the first connect (`bridge_state` key `appstate_full_sync_v1`), with
  `EmitAppStateEventsOnFullSync` on, so pin, mute, archive and read state of already-paired accounts is filled in.
  `read_tracking_since` records when own read receipts started being stored.
- `wa-app/` (working name): a login-protected chat PWA for your own number that rides the bridge. M1 reads every
  chat (media, voice notes, replies, reactions, polls, live updates) and sends text, replies, reactions and read
  receipts through the bridge's safety checks. Listens on `127.0.0.1:8085`; see the README's App section.

- Shared contact cards keep their phone numbers: the stored content is `[Contact: <name>]` plus one
  `\n📞 <number>` line per vCard TEL (max 20), contact arrays are separated by a blank line, and the name falls
  back to the vCard FN. Control characters are stripped. Contact arrays keep at most 10 cards.
  Because the numbers are now part of the message text, they also reach MCP output, recall embeddings and
  webhook payloads.
- `message_reactions` table (migration 011): one row per reactor per message,
  newer change wins. Own reactions are stored; `[Reaction: X]` message rows are
  kept.
- `chat_state` table (migration 012): pinned, muted, archived, marked unread and
  last read time per chat, seeded from history sync.
- Community columns on `identities` (migration 013): `is_community`,
  `community_jid`, `is_default_subgroup`, `i_am_admin`.
- Stickers are downloaded like other media (`media_type` `sticker`, `.webp`),
  including auto-download, the sweep and `/api/download`.
- `/api/download` takes `no_phone_retry: true`, for bulk jobs that should take
  what's available and never notify the phone.
- A daily media sweep saves recent media with no copy on disk: media the bridge
  sent, media from history sync and failed auto-downloads, which used to be lost
  once WhatsApp purged them. It never asks the phone. `MEDIA_SWEEP_DAYS`
  (default 14, `0` to disable).
- `MEDIA_RETRY_QUIET_HOURS` (default `23-8`, local time, `off` to disable): the
  background queue sends nothing in those hours.

### Removed

- `wa-client/`, retired 2026-10-21 and replaced by wa-app.

### Changed

- `MEDIA_RETRY_MAX_PER_HOUR` now defaults to 5 instead of 20.
- The background queue waits 6 hours before asking about the same file again.
- CORS: the built-in origins (`localhost:8089`, `localhost:8090`, `127.0.0.1:8089`,
  `127.0.0.1:8090`) are gone. Only `CORS_ORIGINS` (comma-separated) is trusted, so a
  browser app on one of those ports now needs its origin listed there.
- A bare number in `SEND_ALLOWED_JIDS` or `WHATSAPP_ALLOWLIST_JIDS` matches only the
  phone JID (`@s.whatsapp.net`), never a LID or group with the same digits. List a
  LID or group by its full JID. `SEND_ALLOWED_JIDS` still lets a LID chat through
  when the bridge maps it to a listed phone JID.
- Group create, add members, rename, topic, `/api/disappearing`, `/api/typing` and
  newsletter create now answer a refused request with `/api/send`'s status, `code` and
  `retry_after` (403, 429, 400) instead of a flat 500. Other failures stay 500.
- Webhook deliveries run on a fixed worker pool (`WEBHOOK_WORKERS`, default 8) with a
  bounded queue (`WEBHOOK_QUEUE_SIZE`, default 1000); when the queue is full a delivery
  is dropped and logged instead of starting another goroutine.

### Fixed

- `MEDIA_RETRY_MAX_PER_HOUR` counted files rather than requests, so a file asked
  about several times in an hour counted once. Requests are now logged in
  `media_retry_receipts` (migration 010).

- Chat merges (`MergeLIDChats`) now move `message_reactions` and `chat_state`
  from the LID chat to the phone-JID chat, newer change winning, instead of
  leaving them stranded under the LID.
- History sync seeds `chat_state` only from full sync types (initial bootstrap,
  recent, full) and only the fields a conversation actually carries; on-demand
  backfills no longer mark chats read or reset pinned, archived and muted state.
- A removed reaction is kept as a tombstone (empty emoji) rather than deleted,
  so a stale add replayed later by history sync cannot bring it back.
- Reads made through `/api/read` (receipt type `read`) now update
  `chat_state.last_read_at`; our own receipts are not echoed back as events.
- A `message_reactions` table from a hand-applied migration 001 is renamed to
  `message_reactions_legacy` (data kept) so migration 011's table can be created.
- An identity sync that runs while disconnected no longer erases stored group
  metadata (participant count, announce flag, owner, community links, own admin
  status); those columns update only when live group data was read.
- Media retry: `/api/download` now obeys `MEDIA_RETRY_MAX_PER_HOUR`, which it
  used to bypass, so a bulk download can no longer flood the phone with
  "Finished syncing" notices. Over the limit it sends nothing, leaves the
  request to the paced queue and fails the download with a 502. It also no
  longer re-asks about media the phone already said it doesn't have, or sends a
  second request while one is still unanswered.
- Web UI lint is clean (it had 8 errors and 5 warnings, inherited from
  upstream) and now runs in CI. Data loading sets state from promise
  callbacks, dialogs reset their fields during render instead of in an
  effect, and unused imports are gone. No visible change.

### Security

- Go toolchain 1.27.3 to 1.27.4, which fixes GO-2026-6859 in `net/http`. The
  govulncheck scan failed on 1.27.3.
- A message that reuses the ID of a stored message from a different sender (or flips
  the own-message flag) no longer overwrites it. The original row stays, the attempt
  is logged at warn level with ids only, and the poll options are left alone; the event
  is still processed (chat row, webhooks). The sender's phone and LID forms count as
  one author through `identities`, the event's SenderAlt and whatsmeow's LID map.
  A colliding message starts no media download, stores no reaction or poll vote, and its
  webhook carries `"id_collision": true` and no `media_download_url` (docs/WEBHOOK.md).
  Download temp files older than an hour are removed at startup. Before this, any chat member could rewrite someone
  else's stored message by reusing its ID and then pass the edit/revoke author check.
  A failed author lookup refuses the overwrite too.
- Group create, add members, remove members, promote, demote, leave, group rename and
  topic, the disappearing timer, typing and newsletter create now go through both send allowlists, the antiban caps and the
  reachout gate like a send does, on every JID they contact. Typing checks the
  allowlists only. Creating a newsletter is refused while either allowlist is set,
  since it has no listed recipient.
- Media downloads are capped: a file whose message declares more than `MEDIA_MAX_BYTES`
  (default 100 MiB, shared with `/api/download`) is not downloaded by auto-download,
  the retry queue, the sweep or `/api/download` (413). Auto-download also skips a
  document or video that declares no length; `/api/download` still fetches those.
  Downloads stream to a 0600 temp file (`store/tmp`, or next to the auto-download
  target) through whatsmeow's `DownloadToFile` with the cap enforced as bytes arrive:
  a sender that declares a small `file_length` and serves more is aborted and the
  partial file deleted. At most `MEDIA_DOWNLOAD_CONCURRENCY` (default 3) run at once.
- Webhook address filter: blocks `::`, `0.0.0.0`, IPv4-mapped IPv6, 100.64.0.0/10,
  198.18.0.0/15, NAT64 and 6to4. Every resolved address is checked and the connection
  goes to the checked address, so DNS rebinding cannot swap it. A tailnet target now
  needs `WEBHOOK_ALLOWED_ADDRS` (for example `100.64.0.0/10`).
- Webhook replay: every delivery carries `X-Webhook-Timestamp`, and with a secret
  `X-Webhook-Signature-V2` signs `timestamp + "." + body`. `X-Webhook-Signature`
  (body only) is still sent for existing receivers. See docs/WEBHOOK.md.
- `webhook_logs` older than `WEBHOOK_LOG_RETENTION_DAYS` (default 30, 0 keeps all) are
  pruned at start and hourly. They hold message text.
- New `store/` directories are created 0700 and a new `messages.db` / `whatsapp.db`
  0600 (SQLite gives the -wal and -shm files the same mode). `scripts/wa-backup.sh`
  runs with umask 077. Existing files and directories are not changed. A systemd
  hardening snippet is in docs/REFERENCE.md.

## [v0.7.2-pro] - 2026-10-23

Dependency security update. No behaviour change.

### Security

- MCP server: cryptography 48.0.1 to 50.0.2, certifi to 2026.10.23 and
  opentelemetry-api 1.45.0 to 1.45.1, all with published advisories.
- `requirements.txt` is now exported from `uv.lock` and CI fails if the two
  drift. It had gone stale and still pinned older versions (and gradio, which
  nothing uses); the Docker image installs from it.
- Web UI: next 16.4.1 (with sharp 0.35.5) now actually installs. The pnpm lock
  still held 16.2.11, so `pnpm install --frozen-lockfile` in the Docker build
  failed. Overrides in `pnpm-workspace.yaml` lift postcss, nanoid, zod,
  brace-expansion, js-yaml and source-map-js past their advisories.
- `package-lock.json` is removed; the web UI is pnpm only.

## [v0.7.1-pro] - 2026-10-23

Two hardening fixes on v0.7.0-pro's new paths.

### Security

- A live or history message whose ID carries the importer's `import-` prefix
  is dropped. Message IDs are the sender's choice, and one matching an
  imported row would have overwritten it.
- Call events only take the claimed creator (and its alternate JID) and group
  from the stanza when the sending device backs them: our own device, the
  creator's own account, or a member of the group. A stranger claiming the
  call was ours is not believed. Otherwise an offer is filed as the sender's own
  call, and any other event may only update a call already recorded, so a
  forged offer can no longer plant a call in someone else's chat or in a
  group.

## [v0.7.0-pro] - 2026-10-23

Merges upstream through the media-filename/Opus fix (#99). Edit history,
revokes and a call log, with the trust rules a forged edit has to get past;
imports of WhatsApp's own chat exports; and an in-memory `recall`.

### Added

- **Chat export import** (`uv run python -m lib.chat_import EXPORT.zip --chat JID`):
  brings WhatsApp's own "Export chat" files (iOS and Android, any date order,
  12h/24h, English/German/Croatian placeholders) into `messages.db`, so history
  older than linked-device sync reaches `list_messages`, `recall`,
  `download_media` and transcription. Dry run by default; `--apply` backs up
  the store and writes in one short transaction, safe while the bridge runs.
  Rows already stored are matched by chat, sender, time window and text and
  never duplicated; imported rows get stable `import-<hash>` IDs, so re-runs
  are idempotent. Export names map to JIDs only on evidence; the rest are
  stored as `import:<name>`. Attachments are copied into `store/media/`. See
  `docs/IMPORT.md`. No schema change.
- **Edit history.** Edits (live, history sync and our own `/api/edit`) replace
  `messages.content` and are kept, with the text they replaced, in a new
  `message_edits` table. Replays are safe: edits apply only in edited-time
  order, and a late copy of the original never overwrites an edit. The recall
  index re-embeds an edited message.
- **Deleted for everyone is recorded, not erased.** A revoke sets
  `messages.deleted_at` / `deleted_by` and keeps the text.
- **Call log.** A new `calls` table records every call the bridge sees
  (direction, video, group, outcome, duration when known), filled from live
  call events, the phone's call-log messages and history "missed call" stubs,
  and seeded from the existing `call-…` pseudo-messages. The bridge never
  answers or rejects a call.
- MCP tools `get_message_edits` and `list_calls` (both read-only; 39 tools,
  21 read-only). Message output marks changed messages "(edited)" and
  "(deleted)".
- Webhook `event` trigger: opt in to `message_edited`, `message_deleted` and
  `call` events (see `docs/WEBHOOK.md`). `all` does not receive them.
- Migration `009_edits_calls.sql` (idempotent; the bridge also applies it on
  start).

### Changed

- **`recall` keeps its embeddings in memory instead of reading them all per
  call.** Every call used to SELECT every embedding blob that passed the
  filters and stack them, ~130 MB transient and linear in history. The vectors
  now live in one float32 matrix per model, loaded on the first call and
  extended with the rows the backfill adds; SQL still decides which messages
  match, so filters, merged LID chats, sender forms and edits behave exactly as
  before, and results are identical. At 32k messages an unfiltered search went
  from ~280 ms to ~60 ms with ~1 MB transient instead of ~66 MB; at a synthetic
  160k, ~1 s to ~210 ms and ~360 MB to ~25 MB. The cost is resident memory:
  1.5 KB per embedded message (~50 MB at 32k), held for the life of the
  process. Searches with a date or `is_from_me` filter are bound by the SQL
  filter and gain little. A covering index (`idx_msgemb_model_key`) is created
  on `message_embeddings` the first time recall runs. `scripts/bench_recall.py`
  reproduces the numbers against a copy of a store.
- SETUP.md: `MALLOC_ARENA_MAX=2` in the example MCP unit, and what the shared
  server's memory consists of.
- Bridge: `/api/download` serves an imported row's media from its saved,
  hash-checked copy (such rows have no media key) and never goes to the network
  for it. Reactions, quotes, edits and deletes targeting an `import-` ID are
  refused with 422, and on-demand history requests anchor on the oldest real
  message, not an imported one. `/api/read` drops `import-` IDs from the batch
  (reported as `skipped`), an explicit `import-` history anchor is refused, and
  the reconnect backfill no longer anchors on an imported row.
- Bridge: a newsletter post that arrives only as its edited version is stored
  as a post again instead of waiting as a pending edit.
- Bridge: merging a LID chat into its phone-JID twin also moves its edit
  history and calls, and keeps a revoke or edit that only the dropped
  duplicate had seen. An edit waiting under one chat form is applied when the
  original arrives under the other.

### Fixed

- Rows standing in for a revoked or edited message the store never saw, and
  imported text rows, no longer hold NULL sender/content/media columns, which
  made `/api/messages` fail for the whole chat (and the reconnect backfill skip
  it) and crashed `list_messages`. Readers on both sides now tolerate NULLs
  left by older versions.

### Security

- An edit is applied only when it comes from the message's author (phone JID
  and LID compared through `identities`; own messages only from own devices;
  newsletter posts only from the newsletter). Anything else is recorded as
  `rejected` and changes nothing; an edit for a message not stored yet waits as
  `pending` until the original arrives. Sender-claimed edit times are clamped
  to the server's receive time.
- A revoke is accepted only from the author or, in a group, an admin.
- Call-log messages are accepted only from the user's own devices, and a call
  event cannot attach to a call in another chat.
- `/api/edit` (`edit_message`) refuses a message not sent from this account
  (403 `not_own_message`), and `/api/delete` (`delete_message`) one that is
  neither ours nor in a group we administer (403 `not_group_admin`). Both
  refuse a message that is not stored (422 `message_not_stored`). WhatsApp
  relays such changes and recipients ignore them, so they used to report
  success while rewriting only the local store. Our own changes are now
  recorded through the same author check as everyone else's.

## [v0.6.0-pro] - 2026-10-23

Still based on upstream v0.4.0. Send caps that outlast warm-up, one JID form
per message and webhook, and a bridge that survives a panicking handler.

### Added

- **Send caps, on by default** (`ANTIBAN_CAPS_ENABLED`, independent of
  `ANTIBAN_ENABLED`): per chat 15/min and 60/h, 120/h overall, and 10 new
  contacts per rolling 24h for text, media and polls; reactions, edits and
  deletes get a looser separate budget (20/min per chat, 300/h). A cap hit is
  HTTP 429 `send_cap` with `Retry-After`, on every message-creating endpoint;
  the MCP marks it retryable with a "wait, don't loop" hint. A capped send is
  refused before any presence, upload or typing reaches WhatsApp, and leaves
  its idempotency key retryable. The phone JID and the LID of one person share
  a budget. The new-contact window persists in `store/antiban_caps.json`.
- Group metadata cache (`GROUP_METADATA_CACHE_TTL`, default 5m) in front of
  `GetJoinedGroups` / `GetGroupInfo`, invalidated by WhatsApp's group events.

### Changed

- **Webhook `chat_jid` is now the JID the store uses.** `message_received`
  payloads used to carry the raw chat JID off the wire, which for many 1:1
  chats is `<id>@lid`, while the store, the MCP tools and `list_chats` file the
  same chat under the phone JID. `chat_jid` is now that normalised JID, and a
  new `chat_jid_alt` carries the other identity of a 1:1 chat when the bridge
  knows it (omitted for groups and unmapped chats). **Compatibility:** a
  consumer that matched on the old `@lid` value of `chat_jid` now sees the
  phone JID there; match on `chat_jid` or `chat_jid_alt`, or switch to the
  phone JID. `chat_jid` webhook triggers match either identity, so existing
  trigger rules written against the LID keep firing.
- **`messages.sender` stores full JIDs.** Incoming messages used to store only
  the user part (`4915112345678`, or a LID's digits), which could not be told
  apart later. New rows hold `4915112345678@s.whatsapp.net` or
  `123456789012345@lid` (device suffix stripped). Migration
  `008_normalise_senders.sql` rewrites old bare rows the identity directory can
  classify; the bridge applies it on every start, so rows whose mapping arrives
  later are picked up too. Rows it cannot classify stay bare. Readers comparing
  `sender` to a bare number should match both forms; the MCP tools already do,
  and `recall(sender=...)` now matches every form of the person.
  `sender_name` still falls back to the bare number.
- `/api/send` refuses (400) a bare-number recipient that is a known LID's
  digits instead of sending it to `<digits>@s.whatsapp.net`, a stranger's
  phone number. Pass full JIDs; the MCP send tools now say so.

### Fixed

- Reactions and quoted replies to group messages whose stored sender was a
  bare number went out with a participant JID that had no server, reported
  success, and attached to nothing. The participant is now resolved (bare
  digits are a phone number unless they match a known LID), and a sender that
  cannot be resolved fails the request instead of sending a broken one.
- A corrupt warm-up or caps state file disabled protection. It is now moved
  aside as `.corrupt-<time>` and the strictest limit applies; an antiban that
  fails to start stops the bridge instead of running unprotected.
- Messages are ordered by instant (`datetime(timestamp)`), not timestamp text,
  which misordered the repeated hour on DST-change night.
- A panic in any whatsmeow event handler is logged with a stack instead of
  killing the bridge (whatsmeow runs handlers without a recover).
- `deploy-live.sh` keeps the running binary and every bridge's store in each
  of the last five backups (mode 700), and rolls back when a restart fails.

## [v0.5.0-pro] - 2026-10-22

Still based on upstream v0.4.0. This release is about not losing the account
or a message: the bridge now notices an offline phone before WhatsApp unlinks
it, sends are safe to retry, and first-contact restrictions are respected
instead of retried into a ban.

### Added

- Phone-offline detection. The bridge records when it last saw the primary
  phone (receipts and messages from device 0, media retry answers, pairing) in
  a new `phone_status` table. `GET /api/connection` gains `phone_last_seen` and
  `phone_offline_days`. The log gets a WARN once a day past 7 days and an ERROR
  past 12; WhatsApp unlinks companions after about 14 days without the phone,
  and a restart does not help. Alert on `phone_offline_days` in your health
  check (example in [SETUP.md](SETUP.md#linux-systemd)).
- Phone ping: once the phone has been silent for `PHONE_OFFLINE_PING_AFTER`
  (default `7d`), the bridge sends one app-state key request to your own phone
  at most once a day. Nothing goes to contacts. An idle phone answers and the
  clock resets. `PHONE_PING_ENABLED=false` turns it off; tracking and the API
  fields stay on.
- Persistent media retry queue (`media_requests` table). With
  `MEDIA_RETRY_ENABLED=true`, expired media is queued and a background loop
  asks the phone again later, so a restart or an offline phone no longer loses
  the request. Paced by `MEDIA_RETRY_MAX_PER_HOUR` (default 20, counting the
  receipts `/api/download` sends itself) and `MEDIA_RETRY_MAX_ATTEMPTS`
  (default 3); a NOT_FOUND answer from the phone fails the request at once.
  Recovered files are saved to `store/media/<jid>/<msgid><ext>`, and
  `/api/download` serves that copy (`via: "saved"`). `GET /api/media-requests`
  (optional `state`: pending, sent, succeeded, failed) shows the queue.
- Idempotent sends. `/api/send`, `/api/reaction` and `/api/poll/create` accept
  `idempotency_key` in the body or an `Idempotency-Key` header. A repeat after
  success returns the stored result with `Idempotent-Replay: true` and sends
  nothing; a repeat while the first is still running gets 409; the same key
  with a different payload gets 422; a repeat after a failure tries again with
  the same WhatsApp message ID, which recipients' devices de-duplicate if the
  first attempt did get through. Keys are scoped to endpoint and recipient and
  kept for 24 hours (`idempotency_keys` table).
- MCP send tools (`send_message`, `send_file`, `send_audio_message`,
  `create_poll`) use a fresh random key per call, retry a timed-out or dropped
  request once with that key, and return `idempotency_key` and `deduplicated`.
  Pass the key back to retry a whole call without risking a double send.
  `send_reaction` takes an optional key.
- Reachout timelock handling. WhatsApp answers error 463 when an account is
  temporarily barred from starting new chats. The bridge records the lock end
  (from WhatsApp's `NotifyAccountReachoutTimelock` notification, or
  `REACHOUT_TIMELOCK_DEFAULT`, default 24h), persists it, and refuses sends to
  contacts with no stored history until then, with 429 and `Retry-After`.
  Replies in existing chats and group messages still go out.
  `GET /api/connection` gains `reachout_timelock_until`.
- `list_unnamed_contacts` and `set_contact_names`: an agent-driven loop for
  naming people known only by number (37 tools now, 19 read-only). Names are
  stored in `contact_nicknames` (the `manage_nickname` store). Directory reads,
  `list_chats` and `list_messages` (new `sender_name` field) overlay live
  nicknames, so a name shows before the bridge's next directory rebuild. Names
  carry provenance (`contact_nicknames.source`, added by the MCP):
  `set_contact_names` requires `confirmed_by_user`; unconfirmed names are
  stored as `agent_inferred`, shown as "(unverified)", and can't replace a user
  nickname or an address-book name. Directory records expose `name_source`,
  messages `sender_name_source`.
- Opt-in OAuth 2.1 for the shared HTTP MCP server (`MCP_OAUTH_ENABLED`, off by
  default), so claude.ai and ChatGPT connectors can reach it without a static
  header. PKCE, dynamic client registration, refresh-token rotation, a consent
  page with a passphrase and a read-only or full choice, and a CLI path
  (`python -m lib.oauth approve|list|revoke`). Needs a public HTTPS URL. See
  [SETUP.md](SETUP.md#remote-connector-via-oauth-optional).
- `SEND_TIMEOUT_SECONDS` (25) and `SEND_MEDIA_TIMEOUT_SECONDS` (150) bound a
  send, including upload and pacing, so the bridge answers 504 before the
  client's own timeout and records the outcome against the idempotency key.

### Changed

- Send endpoints return distinct status codes instead of a blanket 500, which
  callers read as "retry" and so delivered slow sends twice: 400 bad input,
  403 refused (allowlist, media path), 409 duplicate in flight, 422 key reused
  with a different payload, 429 rate limit / antiban pause / reachout
  timelock, 502 WhatsApp error, 503 not connected, 504 timeout. Edit and
  delete use the same mapping.
- Sends run on the request context, so a client that disconnects cancels the
  send.
- Media retries now go through the paced queue; `/api/download` still tries
  once inline.
- The media file layout moved to `internal/mediastore`, shared by
  `/api/download` and the retry queue.

### Fixed

- Contact naming's nickname lookup failed with "no such column: raw.jid" on SQLite builds that reject an outer column in a subquery's ORDER BY (e.g. Ubuntu 24.04's 3.45).
- The bridge's directory rebuild and webhook sender names ignore
  `agent_inferred` nicknames, so a stranger's self-claimed name never shows up
  as if you had set it.
- An agent write can no longer delete a user nickname stored under the other
  JID form (LID vs phone JID) of the same person.
- A 463 on a send addressed to a bare LID no longer arms the reachout timelock.
  WhatsApp also answers 463 when it can't route a LID that has no phone
  mapping yet, and treating that as a lock blocked every new contact for a day.

### Security

- `SEND_ALLOWED_JIDS` and `WHATSAPP_ALLOWLIST_JIDS` now gate reactions, polls,
  edits and deletes as well as sends. Before, a sender confined to one chat
  could still react, poll, edit or revoke in any other.
- OAuth hardening: redirect URIs must point at a host in
  `MCP_OAUTH_ALLOWED_REDIRECT_HOSTS` (exact match, checked at registration and
  every sign-in); wrong passphrases cost a growing per-address wait (per IPv4
  address or IPv6 /64) and three of them end the consent request; a global
  failure budget (`MCP_OAUTH_FAILURE_BUDGET` per `MCP_OAUTH_FAILURE_WINDOW`)
  stops guessing from many addresses; consent is bound to the browser that
  started the sign-in, so a forwarded consent link can't be approved;
  `X-Forwarded-For` is honoured only from `MCP_TRUSTED_PROXY`; clients and
  hashed tokens live in `oauth.db` with mode 600.

## [v0.4.0-pro] - 2026-10-22

Based on upstream [v0.4.0](https://github.com/FelixIsaac/whatsapp-mcp-extended/tree/v0.4.0)
(FelixIsaac/whatsapp-mcp-extended). Everything upstream ships is included; this
entry lists what the pro layer adds on top, and the fixes from the October 2026
review.

### Added

- `recall`: multilingual semantic search over the full history, vectors stored
  in the bridge's SQLite, kept current by a background indexer. Model-scoped,
  CPU by default.
- `transcribe_audio` with pluggable backends: whisper.cpp server
  (`WHISPER_SERVER_URL`), mlx-whisper, faster-whisper and Groq.
  `WHISPER_BACKEND=auto` tries them in that order. `AUTO_TRANSCRIBE_VOICE`
  transcribes incoming voice notes in the background into the store.
- `check_inbox`: "what arrived since I last asked", with a cursor that starts
  at now.
- Identity directory: an `identities` table joining phone JIDs and LIDs into one
  row per person, group, newsletter or broadcast list, exposed as
  `lookup_identity`, `search_directory` and the `whatsapp://directory` resource.
- LID chat merging (`MERGE_LID_CHATS`, on by default): chats split across a LID
  and a phone JID are folded into one; merged rows are kept and stamped with
  `chats.merged_into`.
- Shared streamable-HTTP MCP server (`serve_http.py`) with scoped bearer
  tokens: full, and read-only limited to tools annotated `readOnlyHint=true`.
- Media retry for expired media (`MEDIA_RETRY_ENABLED`, opt-in): asks the
  sender's phone to re-upload when the CDN copy is gone.
- Headless pairing: the current QR payload is written to `store/pair-qr.txt`
  while the bridge waits for a scan.
- Poll votes decrypted and stored, `get_poll_results` tool.
- `request_history` finds its anchor message automatically, and history can be
  backfilled in the background.
- `WEBHOOK_ALLOWED_ADDRS`: allow specific private webhook targets without
  turning off the SSRF check.
- `scripts/deploy-live.sh`: build to a side file, run Go and Python tests, back
  up the store online, swap the binary, restart, and roll back if any bridge on
  the binary fails to report `connected` within two minutes. Covers every bridge
  that runs the binary, not only the primary.
- Quote and forward context stored for every message.

### Changed

- MCP server ported to mcp 2.x (`MCPServer`).
- whatsmeow updated to 2026-10-17; bridge built with Go 1.26, toolchain 1.27.3.
- The bridge exits with code 3 on "Stream replaced", so a supervisor can stop
  restarting into a session another process has taken
  (`RestartPreventExitStatus=3`).
- Media retry is opt-in, since every retry shows "Finished syncing" on the
  user's phone.
- Authenticated loopback callers are exempt from the bridge's rate limit.
- CI builds golangci-lint v2 with the toolchain from `go.mod`; the errcheck and
  govet findings it surfaced are fixed.
- Stale macOS binaries and `.bak` files are no longer tracked.

### Fixed

- Message writes are upserts that keep existing transcripts and refreshed media
  fields when WhatsApp re-delivers a message.
- `recall` date filters compare UTC instants, and the embedding model loads from
  the local cache instead of contacting the hub at startup.
- Message timestamp filters in the MCP server compare instants, not text.
- Forced reconnects go through `ResetConnection()`, so auto-reconnect and the
  watchdog stay armed afterwards.
- The first connect after boot retries with backoff and hands a failure to the
  watchdog, instead of leaving a live process that ingests nothing when DNS was
  not ready yet.
- Two media files saved in the same second no longer serve the wrong message:
  saved files are checked against their hash, and a colliding name gets the
  message ID added.
- Auto-download paths stay inside the chat's directory and never overwrite the
  alternate file.
- Every MCP entry point that takes a chat JID follows `chats.merged_into`, so a
  merged LID still finds its messages.
- `check_inbox` cursor writes are atomic and locked, so concurrent calls can't
  lose or corrupt the cursor.
- `deploy-live.sh` tests the bridge before replacing the live binary.

### Security

- Media guard in both the bridge and the MCP server: local paths for
  `send_file` and `send_audio_message` must be in `/tmp` or `MEDIA_ALLOWED_DIRS`,
  and even there dotfiles, dot-directories, `.env`, `.pem`, `.key`, SSH keys,
  credential files, any SQLite database and its WAL/SHM/journal sidecars, and
  files at the top level of a `store/` directory are refused. Symlinks are
  resolved before checking; `store/` segments match case-insensitively.
- `send_audio_message` validates its source file before converting it.
- Two exact-match send allowlists (`SEND_ALLOWED_JIDS`,
  `WHATSAPP_ALLOWLIST_JIDS`); no substring or prefix matching.

[Unreleased]: https://github.com/simonseifert/whatsapp-mcp-pro/compare/v0.7.1-pro...main
[v0.7.1-pro]: https://github.com/simonseifert/whatsapp-mcp-pro/compare/v0.7.0-pro...v0.7.1-pro
[v0.7.0-pro]: https://github.com/simonseifert/whatsapp-mcp-pro/compare/v0.6.0-pro...v0.7.0-pro
[v0.6.0-pro]: https://github.com/simonseifert/whatsapp-mcp-pro/compare/v0.5.0-pro...v0.6.0-pro
[v0.5.0-pro]: https://github.com/simonseifert/whatsapp-mcp-pro/compare/v0.4.0-pro...v0.5.0-pro
[v0.4.0-pro]: https://github.com/simonseifert/whatsapp-mcp-pro/compare/v0.4.0...v0.4.0-pro
