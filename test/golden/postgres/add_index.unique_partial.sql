-- migr:statement 1
CREATE UNIQUE INDEX "uq_users_live_email" ON "users" ("email") WHERE created_at IS NOT NULL;
