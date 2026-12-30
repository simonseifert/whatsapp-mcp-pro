# Decisions

## D1 — 2026-10-21 — Review fixes deployed (Claude, approved by Simon)
A three-part review (bridge, MCP server, add-ons and ops) produced a prioritized list.
These were fixed, tested and deployed the same day:
- the message upsert;
- recall's UTC date filters;
- loading the recall model from the local cache;
- `deploy-live.sh`: test before swapping the binary, roll back on failure;
- untracking the macOS binaries.

The rest of the list is open in BRIEF.md.

## D2 — 2026-10-21 — wa-client retired, not moved (Simon)
It had shown data frozen at 2026-08-25 since the code/data split, with no login on
the tailnet, and nobody noticed. Simon: "if we need it then move to debian". The
evidence said it isn't needed, so it was retired:
- its LaunchAgent was renamed `.disabled-20261021`;
- bridge webhook 2 was disabled, not deleted.

To revive it: rename the plist back, re-enable the webhook, and first fix its store path and add auth.

## D3 — 2026-10-21 — MEDIA_RETRY_ENABLED=true (Simon)
Expired media is re-requested from the phone. Each retry shows "Finished syncing" on the
phone, which is acceptable because auto-transcription only looks back 3 days, so nothing
retries in bulk. Tested: the request round-trips, but it only recovers media the phone
still has.

## D4 — 2026-10-21 — Ops docs live outside this repo (Claude)
The ops runbook (machines, units, consumers, failover) went into Simon's private infra
folder, not `docs/`, because this repo is public and the runbook names hosts, IPs and the
ntfy topic.

## D5 — 2026-10-22 — Fix-first batch from the full review deployed (Simon: "Deploy all")
Source: `docs/reviews/2026-10-21-full-review.md`, kept local and untracked because it
names hosts and paths.

Code fixes, 14 commits:
- **Media guard:** secret and database files are refused in both layers (including
  `.db-*` sidecars and the top level of any `store/`, matched case-insensitively).
  `send_audio_message` validates its source file before converting.
- **Reconnects:** use `ResetConnection()`, so auto-reconnect and the watchdog stay armed.
- **Media collisions:** saved files are checked against their hash, and a colliding
  file gets the message ID added to its name.
- **StreamReplaced** exits with code 3.
- **Merged LID chats:** every chat-JID entry follows `merged_into`.
- **Timestamp filters** compare UTC instants.
- **`check_inbox`:** cursor writes are atomic and under a lock.

Live config:
- `MEDIA_ALLOWED_DIRS` dropped `~/Code` and gained `~/wa-outbox`. Downloads, Pictures,
  Documents and attachments stay, because the denylist now covers secrets inside them.
  The strict option (attachments + outbox only) was offered and declined.
- Both bridge units got `RestartPreventExitStatus=3` via drop-ins. Friday's unit also
  got the DNS wait, `ExecStartPre=wa-bridge-fix.sh`.
- `friday-warm` stopped and taken out of the failover and recover scripts.

## D6 — 2026-10-22 — Multiple numbers: one process per number, no template rename (Simon: "if you think that's the best way")
Approved as "template units per number". The template rename was dropped because
`whatsapp-bridge.service` is referenced by:
- the health timer, deploy, failover, the M1 recovery script and friday-core;
- the MCP unit's dependencies.

Renaming all of that is risk without payoff at two numbers. The goal itself was
delivered by making everything around the units treat every number alike:
- one health check (`wa-bridge-health.sh`, with ntfy alerts and backoff), which
  replaced the separate Friday timer;
- `deploy-live.sh` restarts and verifies every bridge and rolls them back together;
- `standby-sync` snapshots every number;
- an "add a number" runbook in Simon's private ops doc.

Also done:
- **Fence:** :8082 is limited to loopback and the tailnet (a Docker container
  could reach it before).
- **Key rotation:** the bridge API key was rotated after it turned up in a vault
  note, and the note was redacted.

## D7 — 2026-10-22 — Public-repo privacy scrub, forward only (Simon: no history rewrite)
Real phone numbers, LIDs, a tailnet IP and personal paths were replaced in tracked
code, tests and comments with obvious fakes (`4915112345678`, `123456789012345@lid`,
`100.64.0.10`, `/home/alice`). Git history is not rewritten. The handoff note and
`.coverage` were untracked; `docs/reviews/` and `docs/handoff-*.md` are gitignored.
Checked again 2026-10-23: no tracked file holds a number from the live contact
store; the deploy.env example below still named a real home path and now uses
`/home/alice`. History kept 8 real numbers (Simon's own among them) in old
commits; D12 rewrote it.

**Action for Simon before the next deploy:** `deploy-live.sh` no longer hard-codes the
Friday bridge. It reads other bridges from `$OTHER_BRIDGES` or, if unset, from
`~/.local/share/whatsapp-mcp-pro/deploy.env`. Create that file with:

```
OTHER_BRIDGES=friday|whatsapp-bridge-friday|8083|/home/alice/.local/share/whatsapp-friday/.env
```

One `OTHER_BRIDGES=` line per extra bridge. The file is parsed, not sourced, so the
line needs no quoting. Without it the script still deploys the main bridge, but it
won't restart or verify Friday's.

## D8 — 2026-10-22 — Group C features shipped as v0.5.0-pro (Simon: "keep going until finished")
Phone-offline detection, persistent media-retry queue, idempotent sends with
distinct HTTP codes, reachout-timelock (463) handling, allowlist parity for
reactions/polls/edits/deletes, contact naming with provenance, and opt-in OAuth.
Built by five parallel agents; the automated security review found a real issue in
almost every batch, and each was fixed before merge. A fresh-context review against
a copy of the live store found no blockers. Two of its should-fixes were changed
before deploy:
- **Duplicate-send keys:** a content-derived key would have swallowed deliberate
  repeats (a second "ok"). Keys are now random per call, and the MCP retries a
  timed-out request once with the same key.
- **Media sends:** they get a 150s budget instead of 25s.

Also decided:
- **463 on a LID recipient** doesn't arm the timelock (it usually means no phone
  mapping).
- **The bridge ignores agent-inferred nicknames.**
- **OAuth stays disabled live.** Turning it on requires exposing the MCP on a public
  HTTPS URL, which is Simon's call.

Deployed and verified live:
- the new `/api/connection` fields;
- `/api/media-requests`;
- all four new tables;
- a real duplicate send to the self-chat, which was deduplicated;
- `list_unnamed_contacts` on live data.

## D9 — 2026-10-22 — OAuth tried for real, exposed via Tailscale Funnel (Simon: "we can try just for fun")
The opt-in OAuth is enabled on the live MCP and published on Tailscale Funnel at
port 8443 only, so claude.ai or ChatGPT can add it as a remote connector. The
operator approves each client on the consent page and approves read-only by default.
Static tokens are unchanged. The README demo GIF was recorded on fictional data, and
the M1 standby was brought to v0.5.0-pro after its Xcode licence was accepted. How
to connect, revoke and turn it off is in Simon's private ops doc.

## D10 — 2026-10-23 — Send caps, JID normalisation, v0.6.0-pro (Simon: "lets do that")
Shipped from the review's "Then" list, built by two parallel agents, then a
fresh-context review (no blockers) whose should-fixes were applied before deploy:
- **Send caps on by default**, separate from pacing: 15/chat/min, 60/chat/h,
  120/h, 10 new contacts per 24h; looser budget for reactions/edits/deletes.
  Capped sends are refused before any presence/upload/typing. The per-chat
  default went 8 → 15/min so "send these 12 photos" works. Friday's bridge got
  30/min, 300/h in its own `.env`: it may only message Simon, so the per-chat
  cap there only guards against drowning one chat.
- **Senders stored as full JIDs**; migration 008 runs on every start (23,113 rows
  on main, 22 on Friday; 26 unclassifiable rows stay bare). LIDs stay `@lid`
  rather than being converted, so no information is lost.
- **Webhook `chat_jid` = the store's JID**, plus `chat_jid_alt`. The only live
  `chat_jid` triggers (FIDIT → n8n) are groups, which have no LID form.
- Also: corrupt state fails safe; clock steps don't; group cache never holds its
  lock across a fetch (it used to stall whatsmeow's event loop); panicking
  handlers are recovered; ORDER BY instant (DST night 25 Oct); deploy keeps a
  binary + every bridge's store per backup.
- **Not done, on purpose:** media retry stays enabled. The docs refresh found
  WhatsApp broke re-uploaded media keys for linked devices around 2026-09-29, so
  retries likely can't succeed; the queue has never run here (table empty), so
  leaving it costs nothing until it does.

Ops (outside this repo): ig-saves config files made 600; `~/Code/personal/infra`
pushed to a private GitHub repo.

## D11 — 2026-10-23 — Edits, calls, chat import, recall matrix; v0.7.0/v0.7.1-pro (Simon: "continue on the nect batch pls")
Three parallel agents, merged with the upstream media fix (#99), then a
fresh-context review whose findings were fixed before deploy:
- **Edit history, revokes, call log** (migration 009; 170 old call messages
  became `calls` rows). The store treats an edit or revoke as a claim, not a
  fact: edits only from the stored author, revokes from the author or a group
  admin, call-log messages only from own devices, LID↔phone only through
  `identities`/the LID map, never equal digits. Our own `/api/edit` and
  `/api/delete` refuse other people's messages up front (WhatsApp relays such
  an edit and recipients silently ignore it, so it was only rewriting our store).
- **Chat-export import** (`lib/chat_import.py`), dry run by default, no schema
  change. Imported rows carry `import-<hash>` IDs that never go to WhatsApp, and
  incoming messages with that prefix are dropped (IDs are sender-chosen).
- **recall** keeps vectors in one in-memory matrix: identical top-10 on 20 live
  queries, ~5x faster, ~50 MB resident at 32k messages.
- **Call stanzas:** only `From` is the server's; creator, alt JID and group are
  believed only when From backs them, otherwise an event may only update a call
  already recorded. Cost: an outgoing call placed on the phone that this device
  only sees through the callee's events is not logged live (the phone's
  call-log message still records it).
- **DST:** item 5 of the 2026-10-21 review was already live in v0.6.0-pro; the
  webhook's previous-message lookup was the last text compare and is fixed.
  Storing UTC stays a later migration.

## D12 — 2026-10-23 — History rewritten to finish the D7 scrub (Simon: "rewrite the history")
`git filter-repo` replaced the 8 real numbers and group IDs, a tailnet IP, home
paths and the host name with fakes across our commits and messages, and dropped
files that were only ever ours: the handoff note, two committed macOS bridge
binaries and a `.bak` file. Only commits not on upstream were rewritten
(`--refs ... ^upstream/main`): filter-repo drops commit signatures, so touching
upstream's signed commits would have changed their IDs and cut the fork off
from upstream (a first attempt did exactly that). The final tree is unchanged.
`main` and the six `-pro` tags were force-pushed (annotated tags re-signed);
releases follow their tags. Old commits can still be fetched by SHA from GitHub
(merged PR #4's ref and the fork network keep them) until GitHub Support purges
them. Any other clone of this repo must be re-cloned, not pulled.

## D13 — 2026-11-02 — /api/download obeys the media retry budget (Claude)
D3 assumed nothing retries in bulk. A nightly archive job did: 345 receipts in 15 minutes
through the synchronous path, which skipped the hourly cap, with 344 ending in "the phone
doesn't have it", and it would have re-asked weekly. Now that path shares the budget, sends
nothing for media the phone already said is gone (`NOT_FOUND`, "no longer available") and
nothing while a receipt is unanswered. A request that failed only by running out of
attempts may still be asked again by an explicit download, under budget, because the phone
may just have been offline. Trade-off: a download can fail immediately when an interactive
caller used to wait. Refusals are 502, not 429, so callers don't sleep on them.
This also corrects D10's note that retries likely can't succeed: 46 of 402 did.

## D14 — 2026-11-02 — Media retry is for people, not jobs (Simon: "yes pls")
Only 46 of 402 asks ever brought a file back, and every ask notifies the phone. So the
default cap drops from 20 to 5 an hour, the queue keeps quiet from 23:00 to 08:00 and waits
6 hours between asks about a file, and bulk callers opt out with `no_phone_retry`. The cap
now counts receipts, not files: 12 files once sent 24 receipts in 8 minutes unnoticed.
Quiet hours cover the background queue only, because a download someone is waiting for
should still work at night. Cost: a bulk job no longer recovers purged media by itself; a
person can still ask for a single file.

## D15 — 2026-11-02 — Save media while it exists (Simon: "yes")
About 3,900 of 5,800 media messages had no copy on the live box. Auto-download only ever
covered live incoming messages, so everything the bridge sent or got through history sync
was a row with keys, and it became unrecoverable when the servers purged it. A daily sweep
now fetches recent media with no copy, without asking the phone. Files older than the
window are not chased, because almost none of them were still on the servers.

## D16 — 2026-11-22 — wa-app design directions, round 1 (waiting on Simon's pick)
Three directions on fictional sample data, published at
https://wa-app-directions.vercel.app (throwaway Vercel project; its GitHub link,
added by the Vercel CLI, was disconnected straight away). A: familiar, quiet and
native (amber). B: dark statement, one loud accent (lime only on drafts and
unread, Geist Mono labels). C: reading, not chatting (serif transcript, ink red).
Recommended B: it is Simon's recorded taste and its accent makes a draft
impossible to mistake for a sent message (RESEARCH.md F2, F5). No pick yet.

## D17 — 2026-11-22 — Direction A picked (Simon: "A pls")
Simon picked A, "Familiar, quiet and native", against my recommendation of B.
Its contract is `wa-app/DESIGN.md` (linted, 0 errors, every text pair passes AA in
both themes). B and C are in its "Already tried" list. The two-strangers "does it
look AI-made" check from the skill was not done: there was nobody to ask in-session.
Key components (list rows, chat bottom with draft card and composer, tab bar) and
three symbol-mark options are at https://wa-app-directions.vercel.app/key-components/
and /marks/sheet.html, waiting on Simon's ok and mark pick before the design-lock tag.

## D18 — 2026-11-22 — App icon: option 2 (Simon: "icon 2")
The amber bubble with a solid dot inside (wa-app/docs/brand/src/options/option-2.svg),
against my recommendation of option 1. Masters and the icon set are made from it at
the lock. Key components not yet okayed in Simon's words.

## D19 — 2026-11-22 — Key components okayed, design locked (Simon: "pieces are ok")
Simon okayed the key components page (chat rows, chat bottom with the draft card and
composer, tab bar) as shown. `wa-app/DESIGN.md` is the locked contract (tag
`design-lock`), with the brand masters and icon set in `wa-app/docs/brand/`. The
favicon uses the dark tile, because the bare amber mark is too faint on light tabs.
The public name is still open: Simon turned down Understudy; I advised against
WhatsUp (Meta enforces the "Whats-" prefix, and the PRD rules out a WhatsApp-like
name) and ClaudeChat (the app also runs on local models and other APIs, and
Anthropic's brand rules don't allow "Claude" in third-party product names).

## D20 — 2026-11-22 — wa-app chats list: how the store reader decides things
Task 2 of the M1 plan. Choices the plan left open, all in `wa-app/server/wa_app/store.py`:
- Favourites are the pinned chats (no favourites store exists yet).
- `whatsapp-mcp-server` is flat modules, not a package, so `wa_app/mcp_lib.py` puts its
  directory on `sys.path` (repo sibling, or `WA_MCP_SERVER_DIR`) and re-exports
  `chat_forms`, `resolve_display_names`, `canonical_chat_jid`. The helpers used so far
  (`lib.naming`, `lib.changes`, `lib.utils`) need only the standard library, so no new
  dependencies yet. `lib.utils` insists on a messages.db at import time; `WA_SKIP_DB_CHECK`
  is set so nothing resolves to a store, and every call passes the app's own connection.
- A person filed under both `@lid` and `@s.whatsapp.net` is one conversation (JID forms
  joined through `chat_forms`, the phone form is the chat's `jid`); states merge (pinned,
  archived, marked-unread, muted: any; last read: newest; history count: sum).
- Kinds: `@newsletter` is `newsletter`; a group that is announce-only or a community's
  default subgroup is `announcement`; any other community member is `community_group`.
- Voice-note length is not stored. It is read from the downloaded Ogg/Opus file when
  there is one, else the preview is "Voice message" with no length. Receipts are not
  stored either, so `ticks` is always null for now.

## D21 — 2026-11-22 — M1 build rulings
Choices made while building wa-app M1 (the number D20 above covers only the chats list):
- Favourites are the pinned chats in M1.
- Announcement kind precedence: announce-only or a community's default subgroup counts as
  announcement before the community-member rule applies.
- No TanStack Query. The front end uses plain fetch hooks.
- `contact_cards` is a list, since one message can carry several cards.
- Polls are read from the store, and poll-vote rows are hidden from the chat.
- The members line is built from who has written in the chat, because no participant list is stored.
- Ticks are not shown, because there is no receipt data.
- The chat pane does not follow the finger yet (the DESIGN.md Motion row). Deferred.
- Receipts are capped at the newest 200 per read.

## D22 — 2026-11-23 — M2 build rulings
Choices made while building wa-app M2 (AI drafts), where the plan was silent or unclear:
- R1: Use the installed `httpx2` package (added to runtime dependencies next to
  `cryptography`) for async HTTP and `MockTransport`, because the plan named httpx but only
  `httpx2` was installed. Cost if wrong: a dependency swap.
- R2: A "local" backend is an `openai` kind whose base URL host passes the same loopback or
  private check as the local-only gate; everything else is cloud. This keeps one definition
  of local. Cost if wrong: the wrong worker semaphore (1 for local, 3 for cloud) is chosen.
- R3: The send route and `sending.send_text` accept an optional `draft_id`, kept as a hint
  for outcome matching. `ai.drafts` and `ai.learning` never import `sending`, so the
  "no send path" test stays valid. Cost if wrong: outcomes link by time window only.
- R4: Task 7 also adds a server test route for a backend (`POST /api/ai/backends/{id}/test`)
  with a test, because the Settings screen needs it. Cost if wrong: an extra route to remove.
- R5: The `claude` CLI runs from `<WA_APP_DATA>/claude-cwd`, an empty directory (mode 700),
  so it picks up no project files or settings. Cost if wrong: a different working
  directory, and the CLI might load project context.
- R6: Only eligible triggers restart the debounce. Ineligible incoming messages (stickers,
  polls, contact cards, media without a caption, system rows) do not. Text, voice notes and
  media with a caption are eligible; the manual Draft button accepts any renderable
  incoming message. The spec's "a new message" is read as "a new triggering message".
  Cost if wrong: a reply is drafted for an earlier message while a sticker followed.
- R7: Any own message (text or media, from any device) supersedes the chat's live draft
  (pending, ready or failed). An outcome is recorded only when the message can be linked to
  a draft. This follows "phone replies first removes the card". Cost if wrong: a draft
  disappears that the user still wanted; they can tap Draft again.
- R8: "Last distilled time" is dropped from the chat AI sheet. The API has no distill
  timestamp, and adding one needs an `app.db` column migration. Cost if wrong: the user
  cannot see when the rules were last updated automatically.
- Changing a backend's kind or base URL without sending a new API key drops the saved key,
  so a saved key can never be redirected to a different server. The form says so first.
  Cost if wrong: the user retypes the key after moving a server.
- Prompt hardening stopped after the fourth automated security finding (homoglyph brackets
  in message bodies). Rounds one to three closed the real holes: fenced examples, the
  trigger not repeated outside the fence, no marker or label spoofing, bracket look-alikes
  and invisible characters stripped. The rest is bounded: body text always follows the real
  numbered sender label on its own line, there is no path from a draft to a send, and a
  draft cannot reach another chat. The worst case is a degraded draft the user can ignore.
  Cost if wrong: a crafted message steers one draft, never a send.
- Deferred minors worth knowing:
  - The 03:30 distillation uses naive local time, so it fires an hour off once at a DST change.
  - The send hint can be taken by an unrelated phone message within 120 s, and then falls
    back to the latest ready draft.
  - The chat name sits outside the prompt fence (flattened, 80 characters). The note
    and rules are now fenced as data like the examples.
  - The worker reads whether the app is open once at job start, and the inbox is unbounded
    with one read-only open per candidate under backfill bursts.
  - Save is disabled without a message when a chat is local only, the default is a cloud
    backend and a local one exists.
  - Missing tests: a trigger that renders to nothing, a deleted trigger, and sheet focus
    restore with Escape.
  - AI routes now take `db_lock` and `ai.key` is created with `O_EXCL`; what remains is
    that sqlite errors in AI routes map to generic 503/500.
  - The browser check of the settings screen is left for deploy.
  - The optional thumbs UI is deferred: the feedback route exists (server only) and the
    card has no thumb buttons.
- D22: Local-only calls connect to the address that was checked. For an `http://` base URL with
  a hostname, the name is resolved once, every address must be loopback or private, and the
  request goes to one of those addresses with the original Host header, so a name that changes
  its answer cannot send chat content to a public server. An `https://` hostname is refused on a
  local-only chat, because connecting to a bare address breaks the certificate name check; a
  private IP address over `https://` stays allowed. The server tells the web app which backends
  are local (a `local` flag on each backend), so the sheet and the server always agree. Cost if
  wrong: a local server behind an https name has to be reached by its IP address or over http.

## D23 — 2026-11-23 — Agent drafts: Claude pushes a draft into wa-app
- A bearer-token API for non-browser callers: `POST /api/agent/drafts` and `GET`/`PUT /api/agent/chats/{jid}/ai`.
  The token is `WA_APP_AGENT_TOKEN`, compared with `hmac.compare_digest`; those routes skip the session cookie and the
  Origin check (browsers never attach a bearer token themselves, so CSRF does not apply). Everything else under
  `/api/*` is unchanged.
- Off without a token: the routes answer 404, as if they did not exist.
- No send path. The agent module never imports `sending` (a test pins it), a pushed draft is a `ready` row with
  `source='agent'` and makes no AI call, and the user's tap and Send stay the only way out. The MCP tools live in
  the opt-in `drafts` toolset and write only to wa-app.
- The draft worker stays the only writer of `drafts` (`DraftWorker.push`). A push replaces the chat's live draft and
  cancels a running automatic job. Learning needed no change: it links outcomes to any ready draft.
- Cost if wrong: a leaked token lets its holder put text on draft cards and flip the AI switch, never send.

## D24 - 2026-11-24 - App and MCP audit: what we ruled
- Local only means local, for voice too. A voice note from a chat marked local only never goes to Groq or any other
  cloud transcriber, whether it is transcribed automatically or on tap in wa-app. If local whisper fails, the call
  fails with "Local transcription unavailable" and does not fall back. The flag counts under every form of the chat
  (LID, phone JID, merged twin), and a flag that cannot be read counts as set. `transcribe_audio_file` takes an
  arbitrary file whose chat we cannot know, so it is always local only. `TRANSCRIBE_CLOUD_FALLBACK=0` switches the Groq
  fallback off for everyone; the default stays on, as before. Cost if wrong: a down whisper server means no transcript
  for those chats until it is back.
- Tool errors do not describe the file system. `send_file`, `send_audio_message` and `transcribe_audio_file` check the
  allowed directories first and give one answer for missing and forbidden.
- Open registration stays open, but small. Connectors have to register themselves, so `/register` stays public with
  100 registrations and 20 authorizations per address per hour (connectors register from shared addresses, so a
  tight limit would let anyone lock the owner out of adding one), 200 clients, a full table dropping the oldest client
  that never got a token instead of refusing, and clients unused for 30 days dropped.
  Open consent requests are capped per client and per address, and a full table drops its oldest rows, so one flooder
  cannot lock the owner out. The address comes from X-Forwarded-For only when the peer is in `MCP_TRUSTED_PROXY`.
  Client-supplied text is cleaned before it is logged.
- wa-app gets browser hardening. A strict CSP with no inline script or style, nosniff, same-origin referrer, no framing
  and COOP on every response. The theme bootstrap moved to a file for that. Request bodies are capped at 64 KB and
  refused with 413 before they are read.
- The cookie is `__Host-wa_session` when cookies are secure; the old name works for one release. That does not make
  sharing a hostname with other services safe: cookies ignore ports, so the other services on the host still receive
  and can set it. The shared-hostname finding (L3) stays OPEN until wa-app has its own hostname. wa-app should get its own hostname; that is a deployment change, not
  code, and is left to the owner.
- Design: amber is for unread, the active tab, links and drafts only, so header icons, sheet close, Log out, Cancel and
  the selected theme are neutral. Switches are 44 px high and labelled. A message that blocks Save, such as "Add a
  local AI in Settings first", is shown as a warning with an icon.
- Local-only voice notes that fail because whisper is down are retried every 10 minutes, and the MCP server fails
  closed (everything counts as local only) when wa-app is configured but its app.db cannot be read. The default of
  `TRANSCRIBE_CLOUD_FALLBACK` stays on; whether to make it opt-in is the owner's decision.
- Not done here: network and account items from the audit (public Funnel exposure of the MCP, send allowlists, a
  separate env file for wa-app) are deployment settings for the owner.

## D25 - 2026-11-25 - M3 notifications and the M3 split

- **Notifications (Simon, 2026-11-25):** the app notifies on every incoming message with sender and text, like
  WhatsApp, except muted chats and the chat open in a visible app window. This replaces the 21 Nov rule (a push only
  when a draft is ready): the M3 goal is a week without WhatsApp on the phone, which needs the app to notify. Web Push
  payloads are encrypted end to end (RFC 8291), so Apple and Google relay ciphertext only. Turn off the phone
  WhatsApp's own notifications to avoid doubles.
- **Split:** M3a (notifications, photos and files, voice notes, private reply) is planned in
  `docs/superpowers/plans/2026-11-25-wa-app-m3a-notify-and-send.md`; M3b (search, contacts, groups and Communities,
  call log, polls) gets its own plan after M3a, so it can use what M3a taught.
- **Started before the M1/M2 week of real use** (Simon, 2026-11-25: notifications are what he needs to use the app
  daily). The M1 and M2 "Done when" weeks stay open and run alongside.
- **Built 2026-11-27, deploy pending:** M3a is built: notifications, photos and files, voice notes and private reply. Live checks are
  still open; see `docs/reviews/milestone-3a.md`.

## D26 - 2026-11-27 - WhatsApp-parity backlog and the M3b/M3c/M3d split

- **Why:** WhatsApp Business now ships Meta Business Agent (per chat: My reply / Suggestions / AI agent, learns from
  past chats, part of a paid Meta One tier). wa-app keeps its own angle (personal account, any model including local,
  learns from edits, never sends by itself) and closes the everyday feature gap instead.
- **M3b, find and organise** (`docs/superpowers/plans/2026-11-27-wa-app-m3b-find-and-organise.md`): message search,
  custom lists plus a Mentions and replies filter, edit, delete for everyone, star, forward, pin, mute, archive, mark
  unread, quick replies, and a per-chat AI mode sheet (My reply / Suggestions; Auto shown as coming later).
- **M3c:** polls (create and vote), contact and group info, Communities, catch-me-up summaries, translation.
- **M3d:** call log (view only; linked devices cannot place WhatsApp calls), status viewing, Auto mode replies last,
  since it is the only feature that sends without a tap.
- **Left out:** catalogs and shop features, broadcast lists (ban risk for an unofficial client), ads, Meta Verified.
- **Order:** M3a first (live since 2026-11-27); M3b after.

## D27 - 2026-11-28 - M3b find and organise: build rulings

- **Search lives in `app.db`** as an FTS5 table with `tokenize = "unicode61 remove_diacritics 2"`, so "cesto" finds
  "često". It indexes text, captions and stored voice transcripts, including local-only chats, because the index never
  leaves the server. Backfill is resumable; edits replace the row and revokes remove it.
- **R1:** the quick reply picker does not open in edit mode, and Enter never sends while it is open.
- **No bridge idempotency key for edit and revoke.** A retried revoke of an own message that is already deleted is
  answered 200 on the app side (nothing is sent again). A repeated edit is harmless, so it stays as it is.
- **Mentions only cover messages stored after deploy:** the bridge records mentions from migration 015 on; older rows
  have none. **Starred messages** fill from star events after the bridge update; earlier stars are not imported.
- **Forwarded voice notes go as audio files**, not as voice notes. **Contact cards are not forwardable**: the menu
  hides Forward and the server refuses them.
- **Sending from a jump window:** sending while the chat shows a window around an old message first returns to the
  latest messages, so the new bubble lands at the bottom.

## D28 - 2026-11-28 - Cross-platform install: wactl

- **Why:** the install was a hand-written systemd recipe for one Linux layout. A new user on macOS or Windows had no path
  from a clone to the app on their phone, and updating meant remembering the order.
- **stdlib only, one file** (`scripts/wactl.py`, Python 3.11+, launched by `uv run --no-project` through `wactl` and
  `wactl.cmd`). Nothing to install before it, no dependency to break on a fresh machine. It never prints secret values
  (`API_KEY=<set>`) and embeds none in units, plists or tasks; it reads `.env` itself.
- **`run` is the one supervisor.** Every service on every OS runs `wactl run <component> --data <dir> --service`, so the
  restart rules live in one place instead of three (systemd `Restart=`, launchd `KeepAlive`, Task Scheduler has none):
  backoff 2 to 60 s, reset after 10 minutes up, stop signals forwarded, a pid file in `<data>/run`.
- **Exit codes 3 and 4 stop restarts.** 3 is the bridge's "stream replaced" (another process took the session; restarting
  steals it back and ping-pongs). 4 is wactl's "not paired" (restarting only creates a fresh QR each time). Both are also
  in the systemd `RestartPreventExitStatus=3 4 5`; 5 means the program could not be started at all (for example uv is not
  found), which also must not loop. A second copy of any component on the same pid file or port is refused, and
  `update` and `start` refuse over components that something other than wactl runs.
- **Unit name prefixes avoid clashes.** systemd `wa-bridge`, `wa-app`, `wa-mcp`; launchd `com.wactl.*`; Task Scheduler
  `wactl-*`. wactl marks what it writes and refuses to overwrite or remove anything without the marker: install
  refuses if a non-wactl unit of the same name exists (for example a hand-made `wa-app.service`), and the maintainer's
  `whatsapp-bridge` and `whatsapp-mcp` units do not share a name with anything wactl writes. `scripts/deploy-live.sh` is
  unchanged.
- **Default layout unchanged.** Without `WA_DATA_DIR` or `--data` the data directory is `whatsapp-bridge/` and the store
  `whatsapp-bridge/store`, as before.
- **`update` order and rollback.** Refuse on a dirty tree (tracked files only), no upstream or a non-fast-forward. Back up
  both databases with the sqlite backup API (dirs 0700, files 0600) and the bridge binary. Pull, rebuild, then bridge
  first (the app and MCP server read the store the bridge migrates), health check, app second, health check. The binary is
  swapped by rename on every OS because Windows cannot overwrite a running exe. On failure the old binary goes back and
  the components it touched are restarted. Databases are never restored automatically, since the new bridge may have
  migrated them; the message says where the backup is.
- **cgo stays, a C compiler on Windows.** The bridge keeps `mattn/go-sqlite3`. Switching to a pure Go driver would change
  the engine under a store with years of history and its FTS and migration behaviour for a one-time install step.
  `wactl doctor` detects the compiler and prints the winget command.
- **Temp dir rule.** Uploads (wa-app), converted audio (MCP) and the bridge media allowlist agree on one root per OS:
  `/tmp` on Linux (`TMPDIR` never widens it), the symlink-resolved system temp dir on macOS (`/private/var/...`) and
  Windows (TMP, TEMP, then USERPROFILE as Go does, compared case-insensitively). Paths outside it are refused, and a path
  with an unresolvable symlink is refused. `MEDIA_ALLOWED_DIRS` stays the override.
- **What CI proves.** Build, vet, unit tests for the bridge, MCP server and wa-app, and an install smoke test on Linux,
  macOS and Windows runners: `doctor`, `setup`, start/health/stop of the app, pid files gone, `service install --dry-run`
  rendering the right systemctl, launchctl or PowerShell task commands, and it runs `setup --minimal` only (the default
  recall extras are untested on Windows). **What it does not prove:** a real `launchctl bootstrap`
  or `Register-ScheduledTask`, a login-time start, a real WhatsApp pairing, the bridge running on macOS or Windows, `update`
  against a real remote, and the rollback path end to end (unit tested with fake runners). Those need a person on each OS
  once; the first report from one is worth more than more mocks.


## D29 - 2026-12-30 - App icon: same mark, amber tile
Simon sent a screenshot of the icon in a white frame ("fix the icon pls"). Safari in dark mode adds that frame to icons it
finds too dark, and ours was a near-black tile. The mark he picked in D18 is unchanged; the colours are swapped (near-black
on amber) and it is centred. This replaces the dark tile named in D19. My choice, not one he picked from options.
