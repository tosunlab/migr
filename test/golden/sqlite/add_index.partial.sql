-- migr:statement 1
CREATE INDEX "idx_users_live_email" ON "users" ("email") WHERE created_at IS NOT NULL;
