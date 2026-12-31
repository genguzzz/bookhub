# AI 助手

A chat assistant in the web app (side panel) and the iPhone app (floating orb → sheet). It recommends books from the
reader's taste and reading history, finds books from vague descriptions, reads progress, highlights and notes,
searches every usable online source, downloads a pick into a library and organises collections when asked. Each user
has their own chats and memory. HTTP contract: [API.md](API.md) §13.

## Server (`server/internal/ai/`)

- **Runtime: agentd.** The model runs in agentd, the host's shared Claude Agent SDK runtime (also serving 影库 and OKX
  Helper; `github.com/genguzzz/agentd`, Go client `clients/go`). agentd holds the credential (subscription OAuth
  token), sends every model request through the residential proxy and queues turns across apps. A turn POSTs the
  `query()` options to `/v1/query` and reads the SDK's messages back as NDJSON. Session transcripts live in agentd's
  home for the `bookhub` tenant, so `resume` works across turns. `compat.go` drops the SDK's `system/status` lines,
  which the Go client v0.1.0 cannot parse (remove when the client is fixed).
- **Config** (`config.go`, the single list): `AGENTD_URL` (default `http://127.0.0.1:8795`), `AGENTD_TOKEN` (this
  app's tenant token; empty = assistant off, the clients show why), `AI_MCP_BASE` (the URL agentd's CLI uses to reach
  our tools, default `http://<BOOKHUB_LISTEN>/internal/mcp/`), `AI_MODEL` (default `sonnet`: agentd runs the newest version of the line, checked daily; the menu also
  offers `opus`), `AI_EFFORT` (`low` / `medium` / `high`, default `medium`), `AI_WEB_SEARCH`
  (`0` = off). The chat's model menu (`GET /api/ai/options`) picks model, effort and web search per question.
  `GET /api/ai/status` shows what agentd reports ("订阅 …abcd"), never the credential.
- **Tools over MCP** (`tools.go`): each turn registers its tools with the per-turn MCP endpoint
  (`/internal/mcp/<token>`, `clients/go/mcp`; names reach the model as `mcp__bookhub__<tool>`) and passes the URL to
  agentd; the token is retired when the turn ends. The endpoint answers only 127.0.0.1 without proxy headers, and
  production nginx must return 404 for `location /internal/`. Every tool calls this server's own `/api` routes
  in-process as the asking user (`Service.API` = the router, the user's principal in the request context — the only
  way `requireAuth` accepts a request without a token), so validation, per-user progress and admin checks are the
  routes' own. Outputs are slimmed (12k characters max). Tiers:
  - read: `library_search`, `list_books` (genre / tag / author / series / collection / my status / sort), `book_detail`,
    `series_detail`, `person_detail`, `reading_overview` (继续阅读, recently finished, recently added, libraries),
    `taste_summary` (top genres, authors, tags of finished + reading books), `annotations`, `genres_tags`,
    `source_list`, `source_search` (every enabled source that can search and is set up — the clients'
    `searchableSources` rule — in parallel, 30 s each, per-source errors; a source added to the registry shows up
    automatically), `source_item` (editions / chapters numbered), `tasks`, `memory_search`, `list_chats`, `read_chat`.
  - write (only when asked): `download` (by the short ref `source_search` gave, `s1`…; edition or chapters by number —
    the model never handles raw ids, links or magnets), `collection_add` (creates a manual collection on request),
    `memory_save`, `memory_forget`.
  - never: nothing deletes books, cancels tasks, or changes settings, sources, libraries or users.
  - plus WebSearch / WebFetch unless web search is off.
- **Cards** (`cards.go`): tool results carry a `card` ref (`book:12`, `series:3`, `person:7`, `item:s4`, `task:31`) and
  register the card's data (shape cover / avatar / row, title, sub, image, target, badge) in the chat's card store
  (newest 400, stored on `ai_chat`). Answers list refs in a ```` ```cards ```` block; while it streams the server sends
  each ref's card as a `card` event (a ref no tool registered is looked up once — books, series, people, tasks — else
  `null`) and stores them on the answer. A new kind = a builder + a `card` field in its tool. Clients map `target` to
  their own pages (`aiTargetPath` in `shared/api-client.ts`; Markdown links use the same web-style paths).
- **Turns** (`chat.go`): a turn runs detached from the request (10-minute cap, two at a time on the server) as one
  agentd query; the conversation is the SDK session (`ai_chat.session_id`, stored as soon as known, resumed every
  turn), so a stopped or failed turn keeps its context. Events are buffered per run and fanned out as SSE; `/stream`
  replays the running turn from its start; stop cancels the request (agentd stops the turn); an answer that never
  came (restart) shows as `interrupted` and `retry` re-asks it. Stream events (`includePartialMessages`) map to the
  clients' events; tool inputs come from assistant messages, results from user messages, usage and cost
  (`total_cost_usd`, else the price table in `ai.go`) from the result. Failures leave a log line (`mod=ai`) and an
  `error` event; the partial answer is stored with it.
- **Prompt** (`prompt.go`): English instructions, answers in Simplified Chinese; stable for every turn and user
  (cacheable). The per-turn part — time, user, `<profile>`, `<recalled>`, recent chat titles, the screen it was opened
  from — goes in front of the question as `<turn_context>`.

## Memory (`memory.go`, table `ai_memory`, per user)

Two layers (after Letta/MemGPT core vs archival, mem0's update-not-duplicate): `profile` (≤ 12 stable taste and rules,
always in the turn context) and archival `fact` / `reading` / `event` / `plan` (searched). Each turn the archival
entries most relevant to the question and chat title are recalled into `<recalled>`; scoring is character-bigram
overlap (no tokenizer, fine for Chinese) + whole-query containment for short queries + tag hits + recency + use.
`memory_save` updates a near-duplicate of the same kind (similarity ≥ 0.72) or `replaces=id`. Cap 400 entries (the
least recalled archival ones go first). The clients' 记忆 pane is `/api/ai/notes` over the same table (the user's own
entries are `profile` unless given a kind).

## Storage (migration `0006_ai.sql`)

`ai_chat` (user, title, session id, source refs, card store), `ai_message` (role, content, steps JSON, cards, error,
model, latency, usage, cost), `ai_memory`. Deleting a user deletes their chats and memory.

## Clients

- Web (`web/src/ai/`): the assistant button in the top bar opens a side panel that stays open across pages.
- App (`app/src/lib/ai.ts`, `app/src/components/ai/`, `app/src/app/ai.tsx`): a floating orb above the tab bar opens the
  assistant sheet; holding it talks (up = cancel, left = new chat), and the composer has a tap-to-talk mic. Speech is
  recognised by iOS (`expo-speech-recognition`, runtime 5; `has("speech")` hides voice on older builds) and sent with
  `voice: true`. A step's boxes scroll inside the chat and open full screen; a ruler of the questions jumps along a long
  chat. Interactions follow mediahub's assistant. Streaming over `expo/fetch`, re-attach on foreground.
- Both: streaming Markdown, collapsible thinking, tool steps, cards, model / effort / web-search menu, history, memory
  pane, stop / retry; the page it was opened from goes along as `screen`.

## Tests and live check

`cd server && go test ./internal/ai/` — a fake agentd (NDJSON like the real one, including `system/status`) calls a
tool through the MCP endpoint behind a chi router, then streams thinking, a tool call, text with a cards block and a
result: event order, labels, cards (registered and looked up), stored answer, cost, resume; stop and retry; memory
(dedupe, recall, cap, per user); status never shows the token.

Live check from a dev machine against the server's agentd: `ssh -fN -L 18795:127.0.0.1:8795 -R 18293:127.0.0.1:8293
<server>` (agentd's CLI runs on the server, so it reaches the dev MCP endpoint through the reverse tunnel), then run the
dev stack on port 8293 with `AGENTD_URL=http://127.0.0.1:18795`, `AGENTD_TOKEN` read into the environment on the fly
(never printed or stored), `AI_MCP_BASE=http://127.0.0.1:18293/internal/mcp/`. Close the tunnel afterwards.
