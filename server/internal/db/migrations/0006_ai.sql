-- AI assistant (docs/AI.md): each user's chats with the assistant and its memory of them.
-- A chat is one Agent SDK session in agentd (session_id, resumed every turn); refs are the online-source items its
-- searches named (short refs the model passes to download), cards the card data its tools registered (newest 400).

CREATE TABLE ai_chat (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  title       TEXT NOT NULL,
  session_id  TEXT,
  refs        TEXT NOT NULL DEFAULT '{}',
  cards       TEXT NOT NULL DEFAULT '{}',
  created_at  INTEGER NOT NULL,           -- unix ms
  updated_at  INTEGER NOT NULL
);
CREATE INDEX ai_chat_user ON ai_chat(user_id, updated_at DESC);

CREATE TABLE ai_message (
  id          INTEGER PRIMARY KEY,
  chat_id     INTEGER NOT NULL REFERENCES ai_chat(id) ON DELETE CASCADE,
  role        TEXT NOT NULL CHECK (role IN ('user','assistant')),
  content     TEXT NOT NULL,
  steps       TEXT NOT NULL DEFAULT '[]', -- AiStep[] (text / think / tool) as the client draws them
  cards       TEXT,                       -- { ref: AiCard | null } the answer listed
  error       TEXT,
  model       TEXT,
  latency_ms  INTEGER,
  usage       TEXT,                       -- AiUsage
  cost_usd    REAL,
  created_at  INTEGER NOT NULL
);
CREATE INDEX ai_message_chat ON ai_message(chat_id, id);

-- profile = core memory (≤ 12, always in the prompt); the other kinds are archival (recalled by relevance).
CREATE TABLE ai_memory (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL CHECK (kind IN ('profile','fact','reading','event','plan')),
  text        TEXT NOT NULL,
  tags        TEXT NOT NULL DEFAULT '[]',
  by          TEXT NOT NULL CHECK (by IN ('ai','owner')),
  hits        INTEGER NOT NULL DEFAULT 0,
  used_at     INTEGER,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);
CREATE INDEX ai_memory_user ON ai_memory(user_id, kind);
