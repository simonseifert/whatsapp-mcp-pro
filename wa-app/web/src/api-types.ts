export type ChatKind = 'private' | 'group' | 'community_group' | 'announcement' | 'newsletter'

export type LastMessage = {
  id: string
  sender_name: string | null
  from_me: boolean
  preview: string
  media_type: string | null
  deleted: boolean
  timestamp_iso: string
  ticks: 'sent' | 'delivered' | 'read' | null
  /** The preview is a reaction newer than this message, complete with who reacted: no sender or ticks in front. */
  reaction?: boolean
}

export type ChatSummary = {
  jid: string
  name: string
  kind: ChatKind
  avatar_url: string
  last_message: LastMessage
  unread: number
  marked_unread: boolean
  pinned: boolean
  muted: boolean
  archived: boolean
  community_name: string | null
  /** Waits for my answer. Only known in the "To reply" filter and for a chat opened on its own; elsewhere false. */
  waiting?: boolean
}

/** One chip above the chat list: a built-in filter or `list:<id>` for a custom list. The server decides the set and order. */
export type FilterChip = { id: string; label: string }
/** A custom chat list. `member` is only present when the request named a chat. */
export type ChatList = { id: number; name: string; position: number; count: number; member?: boolean }

/** `about` is one line of the message it is on; null for a chat reminder or a message that is gone. Times in unix seconds. */
export type Reminder = {
  id: number
  chat_jid: string
  chat_name: string
  message_id: string | null
  about: string | null
  due_at: number
  due: boolean
}
/** `push`: a notification can reach at least one device. */
export type RemindersResponse = { reminders: Reminder[]; push: boolean }

export type QuickReply = { shortcut: string; text: string; used: number }

export type ChatsResponse = { chats: ChatSummary[]; archived_count: number; has_more: boolean }

export type GroupMember = {
  jid: string
  name: string
  phone: string | null
  admin: boolean
  me: boolean
  /** Set only when tapping the member can open a chat. */
  chat_jid: string | null
}
export type ChatInfo = {
  chat: ChatSummary
  photos: { id: string; chat_jid: string }[]
  contact: { phone: string | null; push_name: string | null; business: boolean } | null
  /** `members` is null when I am no longer in the group (`left`) or WhatsApp could not be asked. */
  group: { description: string | null; members: GroupMember[] | null; left: boolean } | null
}

export type MediaView = {
  type: string
  filename: string | null
  duration_s: number | null
  has_file: boolean
  /** Not stored yet, but the server can fetch it from the CDN on GET (never asks the phone). */
  downloadable: boolean
  size_bytes: number | null
}
export type QuoteView = { id: string; sender_name: string | null; preview: string }
export type ReactionView = { emoji: string; count: number; mine: boolean }
export type PollView = {
  question: string
  options: { text: string; votes: number; mine: boolean }[]
  total: number
  /** How many options one person may pick; 0 is no limit. */
  max_choices: number
}
export type ContactCardView = { name: string; phones: string[] }

export type MessageView = {
  id: string
  chat_jid: string
  sender_jid: string | null
  sender_name: string | null
  from_me: boolean
  timestamp_iso: string
  text: string | null
  media: MediaView | null
  reply_to: QuoteView | null
  forwarded: boolean
  edited: boolean
  deleted: boolean
  system: boolean
  reactions: ReactionView[]
  poll: PollView | null
  contact_cards: ContactCardView[] | null
  /** False for rows imported from a chat export: they have no WhatsApp message key. */
  actionable: boolean
  ticks: 'sent' | 'delivered' | 'read' | null
  /** Starred on the phone or here. Absent on an older server. */
  starred?: boolean
}

/** One call of the log. WhatsApp seldom tells a linked device about the calls I place; one it syncs later has an unknown direction. */
export type CallItem = {
  id: string
  chat_jid: string
  name: string
  kind: ChatKind
  avatar_url: string
  direction: 'incoming' | 'outgoing' | 'unknown'
  video: boolean
  outcome: string
  started_iso: string
}
export type CallsResponse = { calls: CallItem[]; next: string | null }
export type Community = { jid: string; name: string; avatar_url: string; chats: ChatSummary[]; quiet: QuietGroup[] }
/** A community group with no messages yet: there is no chat to open. */
export type QuietGroup = { jid: string; name: string; kind: ChatKind }

/** One row of the starred list: the message and the chat it is in. */
export type StarredItem = { message: MessageView; chat_name: string; chat_jid: string }
export type StarredResponse = { items: StarredItem[]; next: string | null }
/** The answer to a forward: one entry per target chat, never a single yes or no. */
export type ForwardResult = { to: string; ok: boolean; error?: string }


export type ChatDetail = { chat: ChatSummary; members_line: string | null }
/** `has_newer` is only sent for an `around` window: true when messages after it exist that it does not hold. */
export type MessagesResponse = { messages: MessageView[]; has_more: boolean; has_newer?: boolean }
/** The page after a given time, on from an `around` window. */
export type NewerResponse = { messages: MessageView[]; has_newer: boolean }
/** The message that "Go to date" lands on. */
export type DateTarget = { id: string; timestamp_iso: string }

/** One search result. `snippet` has the matched words in square brackets: show it with snippetParts, never as HTML. */
export type SearchHit = {
  chat_jid: string
  chat_name: string
  message_id: string
  ts: string
  sender_name: string | null
  snippet: string
}
export type SearchResponse = { hits: SearchHit[]; next: string | null }

/** A drafted reply the server prepared. Nothing in it is sent until the user taps Send. `quote` is set in groups. */
export type DraftView = {
  id: number
  chat_jid: string
  trigger_id: string
  status: 'pending' | 'ready' | 'failed' | 'dismissed' | 'superseded' | 'expired' | 'done'
  alternatives: string[]
  error: string | null
  quote: QuoteView | null
  created_at_iso: string
  /** 'agent' when Claude pushed the text (through the MCP server); 'ai' for the app's own drafts. */
  source: 'ai' | 'agent'
}

export type BackendCfg = {
  id: number
  kind: 'openai' | 'anthropic' | 'claude_cli'
  label: string
  base_url: string | null
  model: string
  has_key: boolean
  /** Decided by the server: on this machine or network, so a local-only chat may use it. */
  local: boolean
}
export type BackendInput = {
  id?: number
  kind: BackendCfg['kind']
  label: string
  base_url: string | null
  model: string
  /** Write-only. Omitted = keep the saved key, "" = remove it. */
  api_key?: string
}
export type BackendTestResult = { ok: true; ms: number; sample: string } | { ok: false; ms: number; error: string }
export type BackendsResponse = { backends: BackendCfg[]; default_id: number | null }

export type ChatAi = {
  chat_jid: string
  enabled: boolean
  backend_id: number | null
  local_only: boolean
  note: string | null
  rules: string | null
}

export type DraftContext = { context_messages: number; own_examples: number; about_me: string }

export type HistoryDepth = 'year' | '3y' | 'all'
export type HistoryChat = {
  jid: string
  name: string
  kind: string
  messages: number
  own_texts: number
  oldest: string | null
  last_active: string | null
  thin: boolean
  backfill_jid: string | null
}
export type HistoryCoverage = {
  totals: { messages: number; chats: number; oldest: string | null }
  chats: HistoryChat[]
  thin_threshold: number
}
export type HistoryDone = { jid: string; result: 'done' | 'more' | 'failed' | 'skipped'; detail: string; oldest: string | null }
export type HistoryStatus = {
  running: { jid: string; batches: number; oldest: string | null } | null
  queued: string[]
  done: HistoryDone[]
}

/** What /api/live pushes. `resync` means "refetch": the server could not replay what was missed (or the page has
 *  just come back to the foreground). */
export type LiveEvent =
  | { name: 'message'; data: { chat_jid: string; message: MessageView } }
  | { name: 'message_changed'; data: { chat_jid: string; id: string } }
  | { name: 'reaction'; data: { chat_jid: string; message_id: string } }
  | { name: 'chat'; data: { chat: ChatSummary } }
  | { name: 'draft'; data: { chat_jid: string; draft: DraftView | null } }
  | { name: 'reminder'; data: Record<string, never> }
  | { name: 'resync'; data: Record<string, never> }

export type SummaryPoint = { text: string; message_id: string | null; for_me: boolean }
export type ChatSummaryResponse = { points: SummaryPoint[]; messages: number; since_iso: string }
