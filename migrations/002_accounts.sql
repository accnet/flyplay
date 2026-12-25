-- Accounts: every person who signs in has a row here. The owner manages the
-- console; members play the library with their own saves and history.
CREATE TABLE users (
  id TEXT PRIMARY KEY,
  -- Lower-case. NULL only for an owner created before accounts existed; the
  -- first successful owner sign-in stores the address they typed.
  email TEXT UNIQUE,
  password_hash TEXT NOT NULL DEFAULT '',
  google_sub TEXT UNIQUE,
  google_email TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL CHECK (role IN ('owner','member')),
  profile_id TEXT NOT NULL UNIQUE REFERENCES profiles(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL
);

INSERT INTO users(id, email, password_hash, role, profile_id, created_at)
  SELECT lower(hex(randomblob(8))), NULL, s.value, 'owner', p.id, p.created_at
  FROM profiles p JOIN settings s ON s.key='owner_password_hash'
  WHERE p.kind='owner' ORDER BY p.created_at LIMIT 1;
DELETE FROM settings WHERE key='owner_password_hash';

CREATE TABLE auth_sessions_new (
  token_hash TEXT PRIMARY KEY,
  id TEXT NOT NULL UNIQUE,
  role TEXT NOT NULL CHECK (role IN ('owner','member','guest')),
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  invitation_id TEXT REFERENCES invitations(id) ON DELETE CASCADE,
  user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
  method TEXT NOT NULL DEFAULT 'password',
  user_agent TEXT NOT NULL DEFAULT '',
  csrf TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
INSERT INTO auth_sessions_new(token_hash, id, role, profile_id, invitation_id, user_id, method, csrf, created_at, last_seen_at, expires_at)
  SELECT token_hash, lower(hex(randomblob(8))), role, profile_id, invitation_id,
    CASE role WHEN 'owner' THEN (SELECT id FROM users WHERE role='owner') END,
    CASE role WHEN 'guest' THEN 'invite' ELSE 'password' END,
    csrf, created_at, created_at, expires_at
  FROM auth_sessions;
DROP TABLE auth_sessions;
ALTER TABLE auth_sessions_new RENAME TO auth_sessions;
CREATE INDEX idx_auth_expiry ON auth_sessions(expires_at);
CREATE INDEX idx_auth_user ON auth_sessions(user_id);
