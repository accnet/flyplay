CREATE TABLE settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE games (
  id TEXT PRIMARY KEY,
  package_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  author TEXT NOT NULL DEFAULT '',
  genres TEXT NOT NULL DEFAULT '[]',
  tags TEXT NOT NULL DEFAULT '[]',
  search_text TEXT NOT NULL DEFAULT '',
  orientation TEXT NOT NULL DEFAULT 'any',
  cover_file TEXT NOT NULL DEFAULT '',
  current_version_id TEXT NOT NULL DEFAULT '',
  favorite INTEGER NOT NULL DEFAULT 0,
  allow_network INTEGER NOT NULL DEFAULT 0,
  integration TEXT NOT NULL DEFAULT 'basic',
  features TEXT NOT NULL DEFAULT '{}',
  observed TEXT NOT NULL DEFAULT '[]',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX idx_games_package ON games(package_id);
CREATE INDEX idx_games_title ON games(title COLLATE NOCASE);

CREATE TABLE game_versions (
  id TEXT PRIMARY KEY,
  game_id TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  version TEXT NOT NULL DEFAULT '',
  entry TEXT NOT NULL,
  manifest TEXT NOT NULL DEFAULT '',
  content_hash TEXT NOT NULL,
  size_bytes INTEGER NOT NULL,
  file_count INTEGER NOT NULL,
  sdk_version TEXT NOT NULL DEFAULT '',
  save_schema_version INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL
);
CREATE INDEX idx_versions_game ON game_versions(game_id, created_at);
CREATE INDEX idx_versions_hash ON game_versions(content_hash);

CREATE TABLE invitations (
  id TEXT PRIMARY KEY,
  game_id TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  code_hmac TEXT NOT NULL UNIQUE,
  code_hint TEXT NOT NULL,
  label TEXT NOT NULL DEFAULT '',
  max_uses INTEGER NOT NULL,
  uses INTEGER NOT NULL DEFAULT 0,
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER,
  created_at INTEGER NOT NULL
);
CREATE INDEX idx_invitations_game ON invitations(game_id);

CREATE TABLE profiles (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('owner','local','guest')),
  name TEXT NOT NULL,
  color TEXT NOT NULL DEFAULT '',
  invitation_id TEXT REFERENCES invitations(id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX idx_profiles_invitation ON profiles(invitation_id);

CREATE TABLE invitation_redemptions (
  id INTEGER PRIMARY KEY,
  invitation_id TEXT NOT NULL REFERENCES invitations(id) ON DELETE CASCADE,
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  redeemed_at INTEGER NOT NULL
);
CREATE INDEX idx_redemptions_inv ON invitation_redemptions(invitation_id);

-- Browser sessions for the owner and for guests (guest_sessions = role 'guest').
CREATE TABLE auth_sessions (
  token_hash TEXT PRIMARY KEY,
  role TEXT NOT NULL CHECK (role IN ('owner','guest')),
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  invitation_id TEXT REFERENCES invitations(id) ON DELETE CASCADE,
  csrf TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX idx_auth_expiry ON auth_sessions(expires_at);

CREATE TABLE collections (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE collection_games (
  collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
  game_id TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  PRIMARY KEY (collection_id, game_id)
);

CREATE TABLE play_sessions (
  id TEXT PRIMARY KEY,
  game_id TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  game_version_id TEXT NOT NULL,
  game_version TEXT NOT NULL DEFAULT '',
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  started_at INTEGER NOT NULL,
  ended_at INTEGER,
  last_heartbeat_at INTEGER NOT NULL,
  active_seconds INTEGER NOT NULL DEFAULT 0,
  score INTEGER,
  status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','ended','abandoned'))
);
CREATE INDEX idx_sessions_profile ON play_sessions(profile_id, started_at DESC);
CREATE INDEX idx_sessions_game ON play_sessions(game_id, started_at DESC);
CREATE INDEX idx_sessions_status ON play_sessions(status, last_heartbeat_at);

CREATE TABLE saves (
  id INTEGER PRIMARY KEY,
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  game_id TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  slot TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'manual',
  data BLOB NOT NULL,
  size INTEGER NOT NULL,
  schema_version INTEGER NOT NULL DEFAULT 1,
  game_version TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE (profile_id, game_id, slot)
);

CREATE TABLE save_backups (
  id INTEGER PRIMARY KEY,
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  game_id TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  slot TEXT NOT NULL,
  kind TEXT NOT NULL,
  data BLOB NOT NULL,
  schema_version INTEGER NOT NULL,
  game_version TEXT NOT NULL,
  saved_at INTEGER NOT NULL
);
CREATE INDEX idx_save_backups ON save_backups(profile_id, game_id, slot, saved_at DESC);

CREATE TABLE scores (
  id INTEGER PRIMARY KEY,
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  game_id TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL,
  value INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX idx_scores_game ON scores(game_id, profile_id, value DESC);

CREATE TABLE achievements (
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  game_id TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  achievement_id TEXT NOT NULL,
  unlocked_at INTEGER NOT NULL,
  PRIMARY KEY (profile_id, game_id, achievement_id)
);

CREATE TABLE controller_mappings (
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  game_id TEXT NOT NULL DEFAULT '',
  controller_id TEXT NOT NULL,
  mapping TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (profile_id, game_id, controller_id)
);
