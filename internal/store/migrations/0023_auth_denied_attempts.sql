ALTER TABLE account_auth_states ADD COLUMN denied_attempts INTEGER NOT NULL DEFAULT 0;
