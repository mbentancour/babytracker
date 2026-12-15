ALTER TABLE webhooks DROP COLUMN IF EXISTS api_token_id;

ALTER TABLE api_tokens DROP CONSTRAINT IF EXISTS api_tokens_permissions_check;
ALTER TABLE api_tokens ALTER COLUMN permissions DROP NOT NULL;
