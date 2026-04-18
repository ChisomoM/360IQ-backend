-- Migration: Create user_calendar_tokens table for OAuth calendar integration
-- Tracks OAuth tokens for Google Calendar, Outlook, Microsoft Calendar

CREATE TABLE IF NOT EXISTS user_calendar_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    tenant_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    provider_id TEXT,
    email TEXT,
    display_name TEXT,
    access_token TEXT,
    refresh_token TEXT,
    token_type TEXT DEFAULT 'Bearer',
    expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
    scope TEXT,
    is_active BOOLEAN DEFAULT true,
    last_used TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    deleted_at TIMESTAMP WITH TIME ZONE
);

-- Add foreign key constraint for user_id (idempotent)
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_user_calendar_tokens_user') THEN
        ALTER TABLE user_calendar_tokens 
            ADD CONSTRAINT fk_user_calendar_tokens_user 
            FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
    END IF;
END $$;

-- Indexes for efficient querying
CREATE INDEX IF NOT EXISTS idx_user_calendar_tokens_user_id ON user_calendar_tokens(user_id);
CREATE INDEX IF NOT EXISTS idx_user_calendar_tokens_tenant_id ON user_calendar_tokens(tenant_id);
CREATE INDEX IF NOT EXISTS idx_user_calendar_tokens_provider ON user_calendar_tokens(provider);
CREATE INDEX IF NOT EXISTS idx_user_calendar_tokens_is_active ON user_calendar_tokens(is_active);

-- Unique constraint: one token per user per provider (soft deletes respected)
CREATE UNIQUE INDEX IF NOT EXISTS idx_user_calendar_tokens_user_provider 
ON user_calendar_tokens(user_id, provider) 
WHERE deleted_at IS NULL;
