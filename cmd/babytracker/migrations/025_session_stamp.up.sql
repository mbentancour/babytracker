-- Changes whenever a user's sessions are ended: a password change, a restore.
-- An access token is good only for the stamp it was issued with.
ALTER TABLE users ADD COLUMN session_stamp TEXT NOT NULL DEFAULT '';
