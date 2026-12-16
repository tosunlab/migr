-- migr:statement 1
ALTER TABLE "users" ADD COLUMN "status" text NOT NULL DEFAULT 'active' CHECK ("status" IN ('active', 'banned'));
