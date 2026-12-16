-- migr:statement 1
CREATE INDEX "idx_users_id_email" ON "users" ("id", (lower(email)));
