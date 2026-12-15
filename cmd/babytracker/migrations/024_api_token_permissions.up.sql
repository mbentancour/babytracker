-- An API token's permissions are read, read_write or admin. Any other value
-- used to let the token write; those tokens become read-only.
UPDATE api_tokens SET permissions = 'read'
WHERE permissions IS NULL OR permissions NOT IN ('read', 'read_write', 'admin');

ALTER TABLE api_tokens ALTER COLUMN permissions SET NOT NULL;
ALTER TABLE api_tokens ADD CONSTRAINT api_tokens_permissions_check
    CHECK (permissions IN ('read', 'read_write', 'admin'));

-- The API token a webhook was registered with, when it was not created from a
-- signed-in session. An integration's webhooks go away with its token.
ALTER TABLE webhooks ADD COLUMN api_token_id INTEGER REFERENCES api_tokens(id) ON DELETE CASCADE;
CREATE INDEX idx_webhooks_api_token ON webhooks(api_token_id);
